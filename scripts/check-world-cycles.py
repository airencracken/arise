#!/usr/bin/env python3
"""Exercise old and new phase dependencies in an isolated Gentoo root."""
from pathlib import Path
import runpy
import sys
import tempfile

helpers = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
write = helpers["write"]


def prepare(root):
    helpers["prepare"](root)
    repo = root / "var/db/repos/gentoo"
    write(repo / "profiles/local/packages", "*app-misc/anchor\n")
    # Two exact pairs, a pair of ABI rebuilds, and a transitive plugin.
    for name, provider in {
        "anchor": "", "editor-core": "", "editor": "editor-core", "plugin": "editor",
        "language": "", "browser": "language", "library": "", "client": "library",
        "graphics": "", "tool": "graphics", "player": "graphics", "theme": "tool",
        "icons": "theme", "style": "theme",
    }.items():
        for v in (1, 2):
            if v == 2 and name in ("anchor", "plugin", "player", "client"):
                continue
            abi = provider in ("graphics", "library") and name != "tool"
            dep = ""
            if provider:
                dep = "app-misc/" + provider
                if abi:
                    dep += ":="
                elif name not in ("plugin", "theme", "icons", "style"):
                    dep = "~" + dep + "-" + str(v)
            recipe = f'''EAPI=8
DESCRIPTION="Replacement cycle fixture"
HOMEPAGE="https://example.org"
LICENSE="MIT"
KEYWORDS="amd64"
SLOT="0/{v}"
S="${{WORKDIR}}"
RDEPEND="{dep}"
DEPEND="{dep}"
src_install() {{
    echo "${{PV}}" > "${{PN}}" || die
    insinto /opt/cycles
    doins "${{PN}}"
}}
'''
            if provider:
                recipe += f'''
check_provider() {{
    has_version "app-misc/{provider}" || die "missing {provider}"
    local version
    read -r version < /opt/cycles/{provider} || die
    echo "${{EBUILD_PHASE}} ${{PN}} {provider} $version" >> /var/log/witness || die
}}
pkg_preinst() {{ check_provider; }}
pkg_prerm() {{ check_provider; }}
pkg_postrm() {{ check_provider; }}
'''
            base = repo / "app-misc" if v == 1 else root / "incoming"
            write(base / name / f"{name}-{v}.ebuild", recipe)
    write(root / "trial", TRIAL)
    write(root / "default-trial", DEFAULT_TRIAL)


# The default follows emerge: one transaction updates every cycle, with a
# warning for each old package whose provider is replaced first.
DEFAULT_TRIAL = r'''export PATH=/usr/bin:/usr/sbin:/bin:/sbin NOCOLOR=true LOGNAME=root
cd /root || exit 1
arise() { /arise --jobs=1 --jobs-tmpdir-require-free-gb=0 "$@"; }
arise index && arise install app-misc/{anchor,plugin,browser,client,player,icons,style} || exit 1
cp -r /incoming/* /var/db/repos/gentoo/app-misc/ && arise index || exit 1
arise -uDN @world > /world.log 2>&1 || { cat /world.log; exit 1; }
grep -q 'deferred' /world.log && { cat /world.log; exit 1; }
for name in editor browser client tool player; do
    grep -q "removal hooks of app-misc/$name-1 may need" /world.log || { echo "no warning for $name"; cat /world.log; exit 1; }
done
for name in editor-core editor language browser library graphics tool theme icons style; do
    [[ -d /var/db/pkg/app-misc/$name-2 && ! -e /var/db/pkg/app-misc/$name-1 ]] || { echo "not updated: $name"; exit 1; }
done
for binding in client:library player:graphics; do
    grep -q "app-misc/${binding#*:}:0/2=" /var/db/pkg/app-misc/${binding%:*}-1/RDEPEND || { echo "stale binding: $binding"; exit 1; }
done
arise --json -puDN @world > /remaining || exit 1
python3 - <<'CHECK' || exit 1
import json
r=json.load(open("/remaining"))
if not r["complete"] or r["actions"] or r.get("uninstall") or r.get("deferred_updates"):
    raise RuntimeError(r)
CHECK
echo "The default updated every cycle in one transaction"
'''

TRIAL = r'''export PATH=/usr/bin:/usr/sbin:/bin:/sbin NOCOLOR=true LOGNAME=root
cd /root || exit 1
arise() { /arise --jobs=1 --jobs-tmpdir-require-free-gb=0 "$@"; }
arise index && arise install app-misc/{anchor,plugin,browser,client,player,icons,style} || exit 1
cp /var/lib/portage/world /world.before && cp -r /incoming/* /var/db/repos/gentoo/app-misc/ && arise index || exit 1
: > /var/log/witness || exit 1
arise --json rescue cycles > /projection || exit 1
python3 - <<'CHECK' || exit 1
import json
p=json.load(open("/projection"))
expected={"editor","plugin","browser","client","tool","player","theme","icons","style"}
assert {x.split("/")[1][:-2] for x in p["temporary_removals"] or []} == expected,p["temporary_removals"]
assert len(p["restore_targets"])==len(expected)
assert len(p["projected_actions"])==13
assert p["pre_existing_violations"]==0
for key,prefix in [("temporary_removals","="),("restore_targets","")]:
    with open("/"+key,"w") as f:
        for item in p[key]:
            print(prefix+item,file=f)
CHECK
test ! -s /var/log/witness && cmp /world.before /var/lib/portage/world || exit 1
mapfile -t old < /temporary_removals && mapfile -t next < /restore_targets || exit 1
# Simulate the last installed package losing its saved hook bodies.
# A preview must stay read-only. Approval must discover the broken
# eclass before even the first consumer's removal hook can run.
last=/var/db/pkg/${old[-1]#=}
cp -a "$last" /original-record || exit 1
python3 - "$last" <<'CHECK' || exit 1
from pathlib import Path
import bz2, sys
record = Path(sys.argv[1])
next(record.glob("*.ebuild")).write_text("EAPI=8\nSLOT=0/1\ninherit historical\n")
(record / "environment.bz2").write_bytes(bz2.compress(b"export EAPI=8\n"))
helper = Path("/var/db/repos/gentoo/eclass/historical.eclass")
helper.parent.mkdir(exist_ok=True)
helper.write_text('echo checked >> /var/log/discovery || die\ndie "incompatible historical eclass"\n')
CHECK
arise --db /missing-index --pretend --save-plan /legacy.json uninstall "${old[@]}" &&
test ! -e /var/log/discovery || exit 1
arise --db /missing-index --approve-plan /legacy.json uninstall "${old[@]}" > /legacy.log 2>&1
rc=$?
cat /legacy.log
[[ $rc == 1 ]] && grep -q 'no packages removed: .*incompatible historical eclass' /legacy.log &&
test -s /var/log/discovery && test ! -s /var/log/witness && cmp /world.before /var/lib/portage/world || exit 1
for atom in "${old[@]}"; do
    test -f "/var/db/pkg/${atom#=}/CONTENTS" || exit 1
done
mv "$last" /legacy-record && mv /original-record "$last" || exit 1
arise --pretend --save-plan /remove.json uninstall "${old[@]}" &&
arise --approve-plan /remove.json uninstall "${old[@]}" || exit 1
opts=(--oneshot --update --deep --newuse @world "${next[@]}")
arise --pretend --save-plan /install.json "${opts[@]}" &&
arise --approve-plan /install.json "${opts[@]}" || exit 1
cmp /world.before /var/lib/portage/world && arise doctor vdb && arise doctor deps || exit 1
cat /var/log/witness && test "$(wc -l < /var/log/witness)" = 27 || exit 1
for name in editor plugin browser client tool player theme icons style; do
    for phase in prerm postrm preinst; do
        version=1
        if [[ "$phase" == preinst ]]; then version=2; fi
        grep -Exq "$phase $name [a-z-]+ $version" /var/log/witness || exit 1
    done
done
arise --json -puDN @world > /remaining && arise rescue cycles || exit 1
python3 - <<'CHECK' || exit 1
import json
r=json.load(open("/remaining"))
assert r["complete"] and not r["actions"] and not r.get("deferred_updates")
CHECK
'''


if __name__ == "__main__":
    for mode in ("default", "pms"):
        with tempfile.TemporaryDirectory() as path:
            root = Path(path)
            prepare(root)
            run = helpers["isolated_runner"](root, Path(sys.argv[1]).resolve())
            # The isolated runner clears the host environment.
            args = ["/bin/bash", "/default-trial"]
            if mode == "pms":
                args = ["/usr/bin/env", "ARISE_STRICTNESS=pms", "/bin/bash", "/trial"]
            print(f"Ordering policy: {mode}")
            print(run(args, 0))
