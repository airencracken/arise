#!/usr/bin/env python3
"""Measure operator and agent work against disposable Gentoo fixtures."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile


def write(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)


class Fixture:
    def __init__(self, root):
        self.root = root
        self.repo = root / "var/db/repos/gentoo"
        self.config = root / "etc/portage"
        self.vdb = root / "var/db/pkg"
        self.vdb.mkdir(parents=True)
        self.world = root / "var/lib/portage/world"
        write(self.repo / "metadata/layout.conf", "masters =\nthin-manifests = true\n")
        write(self.repo / "profiles/repo_name", "gentoo\n")
        write(self.repo / "profiles/arch.list", "amd64\n")
        write(self.repo / "profiles/categories", "app-misc\nsci-ml\nllvm-runtimes\n")
        write(self.repo / "profiles/eapi", "8\n")
        write(self.repo / "profiles/local/eapi", "8\n")
        write(self.repo / "profiles/local/make.defaults", 'ARCH="amd64"\nCHOST="x86_64-pc-linux-gnu"\n')
        write(self.repo / "profiles/local/packages", "*app-misc/anchor\n")
        write(self.repo / "licenses/MIT", "MIT\n")
        write(self.config / "repos.conf", f"[gentoo]\nlocation = {self.repo}\n")
        write(self.config / "make.conf", 'ACCEPT_KEYWORDS="amd64"\nACCEPT_LICENSE="*"\nCONFIG_PROTECT="/etc"\n')
        (self.config / "make.profile").symlink_to(self.repo / "profiles/local")
        write(self.world, "app-misc/anchor\n")
        self.package("app-misc/anchor", "1", installed=True)

    def package(self, cp, version, *, installed=False, retired=False, **fields):
        cpv = f"{cp}-{version}"
        metadata = dict(EAPI="8", SLOT="0", KEYWORDS="amd64", LICENSE="MIT",
                        DESCRIPTION="Effort fixture", HOMEPAGE="https://example.org")
        metadata.update(fields)
        if not retired:
            write(self.repo / cp / (Path(cpv).name + ".ebuild"),
                  "".join(f'{key}="{value}"\n' for key, value in metadata.items()))
        if installed:
            metadata.update(repository="gentoo", CONTENTS="", USE="", BUILD_TIME="1")
            for name, value in metadata.items():
                write(self.vdb / cpv / name, value + "\n")

    def run(self, *command):
        env = dict(PATH=os.environ["PATH"], ROOT=str(self.root), PORTAGE_CONFIGROOT=str(self.root),
                   PORTDIR=str(self.repo), PORTAGE_TMPDIR=str(self.root / "tmp"),
                   HOME=str(self.root), LC_ALL="C", NOCOLOR="true",
                   XDG_CACHE_HOME=str(self.root / "cache"))
        return subprocess.run(command, env=env, cwd=self.root, capture_output=True,
                              stdin=subprocess.DEVNULL, timeout=60)

    def cycle(self):
        for v in ("1", "2"):
            self.package("app-misc/demo", v, installed=v == "1", SLOT="0/" + v)
            self.package("app-misc/client", v, installed=v == "1", RDEPEND="~app-misc/demo-" + v)
        for cp in ("app-misc/demo", "app-misc/client"):
            name = Path(cp).name + "-1.ebuild"
            write(self.vdb / (cp + "-1") / name, (self.repo / cp / name).read_text())
        write(self.world, "app-misc/client\n")

    def openmp(self):
        self.package("llvm-runtimes/openmp", "22", SLOT="0/22.1", installed=True)
        self.package("llvm-runtimes/openmp", "23", SLOT="0/23.1")
        self.package("llvm-runtimes/clang-runtime", "23", RDEPEND=">=llvm-runtimes/openmp-23")
        self.package("sci-ml/llama-cpp", "0.7.0", retired=True, KEYWORDS="~amd64", installed=True,
                     RDEPEND="llvm-runtimes/openmp:0/22.1=")
        self.package("sci-ml/llama-cpp", "1.1.1", KEYWORDS="~amd64")
        write(self.repo / "profiles/updates/4Q-2026", "move sci-misc/llama-cpp sci-ml/llama-cpp\n")
        write(self.config / "package.accept_keywords/llama", "# local policy\nsci-misc/llama-cpp ~amd64\n")
        write(self.world, "llvm-runtimes/clang-runtime\nsci-ml/llama-cpp\n")


def require(condition, message):
    if not condition:
        raise ValueError(message)


class Trial:
    """Count actual subprocesses, diagnostic file reads, and fixture edits."""

    def __init__(self, fixture, tool, mode, binary, scenario):
        self.f = fixture
        self.mode = mode
        self.row = dict(tool=tool, mode=mode, scenario=scenario, commands=0, output_bytes=0,
                        lookups=0, lookup_bytes=0, policy_edits=0, decisions=[], exits=[])
        if tool == "portage":
            self.cmd = ["emerge", "--color=n", "--autounmask=n", "--usepkg=n", "--package-moves=n"]
        elif tool == "pkgcore":
            self.cmd = ["pmerge", "--config", fixture.config, "--color", "false"]
        else:
            self.cmd = [binary, "--db", fixture.root / "db", "--journal-dir", fixture.root / "journal"]
            if scenario not in ("journal", "vdb", "config", "health"):
                result = fixture.run(*self.cmd, "index")
                require(result.returncode == 0, f"fixture indexing failed: {result.stderr[:400]}")
            if mode == "json":
                self.cmd.append("--json")

    def call(self, status, *args):
        result = self.f.run(*self.cmd, *args)
        self.row["commands"] += 1
        self.row["exits"].append(result.returncode)
        self.row["output_bytes"] += len(result.stdout) + len(result.stderr)
        require(result.returncode == status,
                f"{args}: expected exit {status}, got {result.returncode}: {result.stderr[:400]}")
        if self.mode == "json":
            return json.loads(result.stdout)
        return (result.stdout + result.stderr).decode()

    def lookup(self, path):
        data = path.read_bytes()
        self.row["lookups"] += 1
        self.row["lookup_bytes"] += len(data)
        return data.decode()

    def edit(self, path, old, new):
        # Only fixture constants reach this method. Never execute a command
        # or write to a location supplied by a diagnostic.
        require(path.resolve().is_relative_to(self.f.config), "edit outside fixture")
        require((path.read_text() if path.exists() else "") == old, "policy changed")
        self.row["decisions"].append("review " + path.relative_to(self.f.config).parts[0])
        write(path, new)
        self.row["policy_edits"] += 1

    def finish(self, args, expected):
        result = self.call(0, *args)
        if self.mode == "json":
            require(result["complete"] and result["resolution"]["verified"] and not result["conflicts"]
                    and not result.get("uninstall") and not result.get("deferred_updates"),
                    "incomplete or destructive final plan")
            actions = [a["cpv"] for a in result["actions"]]
        else:
            actions = re.findall(r"^\s*\[ebuild[^\]]*\]\s+([^:\s]+)", result, re.M)
            require(not re.search(r"^\s*\[(?:uninstall|blocks)", result, re.M), "unexpected removal or blocker")
        require(sorted(actions) == sorted(expected), f"expected {expected}, got {actions}")
        self.row["outcome"] = "verified final preview"


def suggestion(plan, kind, installs):
    require(plan["complete"] is False and plan["conflicts"] and not plan.get("plan_sha256"), "expected blocked original request")
    item, = plan["repair_suggestions"]
    require(item["kind"] == kind and item["requires_approval"] is True, "incorrect advice")
    verified = installs is not None
    require(item["verified"] is verified and item["status"] == ("verified" if verified else "unverified"),
            "incorrect verification status")
    if verified:
        impact = item["impact"]
        require(impact["installs"] == installs and impact["removals"] == 0 and not impact.get("downgrades")
                and not impact.get("deferred_updates"), "incorrect impact")
    else:
        require("impact" not in item, "unverified impact")
    return item


def moved_rule(t, blocked):
    args = ["-puDN", "@world"]
    path = t.f.config / "package.accept_keywords/llama"
    old, new = "sci-misc/llama-cpp ~amd64", "sci-ml/llama-cpp ~amd64"
    result = t.call(1, *args)
    if t.mode == "json":
        require(any(d["kind"] == "slot-conflict" and d["package"] == "llvm-runtimes/openmp"
                    for d in result["conflict_details"]), "missing OpenMP conflict")
        if t.row["tool"] == "baseline" and not result.get("repair_suggestions"):
            updates = t.lookup(t.f.repo / "profiles/updates/4Q-2026")
            require("move sci-misc/llama-cpp sci-ml/llama-cpp" in updates, "missing move")
            require(old in t.lookup(path).splitlines(), "missing keyword")
        else:
            item = suggestion(result, "stale-keyword-rule", None if blocked else 3)
            if blocked:
                require("phase order" in item["remaining_conflict"], "missing remaining blocker")
            require(item["source"] == dict(path=str(path), line=2)
                    and item["proposed_change"] == dict(family="package.accept_keywords", before=old, after=new),
                    "wrong source location or replacement")
    else:
        require("slot conflict" in result and "llvm-runtimes/openmp" in result, "wrong failure")
        if t.row["tool"] == "baseline" and str(path) not in result:
            require("moved sci-misc/llama-cpp to sci-ml/llama-cpp" in result
                    and old in t.lookup(path).splitlines(), "missing move or keyword")
        else:
            require(all(s in result for s in (f"{path}:2", old, new, "Verified preview", "0 removals")),
                    "missing human repair evidence")
    if blocked:
        require(path.read_text() == "# local policy\n" + old + "\n", "changed policy")
        t.row["outcome"] = "stopped before unverified edit"
        return
    t.edit(path, "# local policy\n" + old + "\n", "# local policy\n" + new + "\n")
    t.finish(args, ["sci-ml/llama-cpp-1.1.1", "llvm-runtimes/openmp-23", "llvm-runtimes/clang-runtime-23"])


def policy(t, case):
    demo = "app-misc/demo-2"
    args = ["-p", "app-misc/client" if case == "use" else "app-misc/demo"]
    plan = t.call(2 if t.row["tool"] == "pkgcore" else 1, *args)
    if case == "use":
        alt, = plan["conflict_details"][0]["alternatives"]
        require(not plan["complete"] and alt["kind"] == "package-use" and alt["validated"]
                and alt["requires_approval"] and alt["package"] == "app-misc/demo"
                and alt["use_changes"] == ["ssl"] and alt["action_count"] == 2, "incorrect USE trial")
        t.edit(t.f.config / "package.use/local", "", "app-misc/demo ssl\n")
        t.finish(args, [demo, "app-misc/client-1"])
        return
    family, line = ("package.unmask", "=" + demo + "::gentoo") if case == "mask" else (
        "package.accept_keywords", "=" + demo + "::gentoo ~amd64")
    if t.mode == "json":
        item = suggestion(plan, case + "-exception", 1)
        require(item["proposed_change"] == dict(family=family, after=line), "incorrect exception")
    elif t.row["tool"] == "pkgcore":
        require("no matching ebuilds" in plan and "app-misc/demo" in plan, "unexpected failure")
        recipe = t.lookup(t.f.repo / "app-misc/demo/demo-2.ebuild")
        require('KEYWORDS="~amd64"' in recipe, "wrong keyword")
    else:
        require(demo in plan and "~amd64" in plan, "missing keyword evidence")
    t.edit(t.f.config / family / "local", "", line + "\n")
    t.finish(args, [demo])


def recovery(t, case):
    root = t.f.root
    if case == "health":
        write(root / "journal/operation-123/state.json",
              json.dumps(dict(version=2, status="active", root=str(root))))
        write(t.f.vdb / "app-misc/anchor-1/RDEPEND", "${DEPEND}\n")
        write(root / "etc/._cfg0000_example", "x=1\n")
        report = t.call(1, "doctor", "health")
        require(report["status"] == "attention" and not report["dependencies_checked"]
                and report["next_check"] == "arise recover status"
                and [f["area"] for f in report["findings"]] == ["journal", "vdb", "config"],
                "missing or misordered health checks")
        t.row["outcome"] = "prioritized journal before damaged metadata and configuration"
    elif case == "journal":
        record = root / "journal/operation-123/state.json"
        state = json.dumps(dict(version=2, status="active", root=str(root),
                                entries=[dict(path="etc/example", kind="absent")]))
        write(record, state)
        op, = t.call(0, "recover", "status")
        require(op["id"] == "operation-123" and op["status"] == "active" and op["root"] == str(root),
                "wrong recovery journal")
        t.row["decisions"].append("confirm interrupted operation")
        row, = t.call(0, "--pretend", "recover", "rollback", "operation-123")["results"]
        require(row["preview"] and row["id"] == op["id"] and row["entries"] == 1
                and record.read_text() == state, "invalid rollback preview")
        t.row["outcome"] = "previewed rollback"
    elif case == "config":
        write(root / "etc/dispatch-conf.conf",
              "archive-dir=/archive\ndiff=diff -u %s %s\nreplace-cvs=no\nreplace-wscomments=no\n")
        old, new = root / "etc/example", root / "etc/._cfg0000_example"
        write(old, "x=2\n")
        write(new, "x=1\n")
        row, = t.call(0, "--pretend", "dispatch-conf")["results"]
        require(row["current"] == str(old) and row["new"] == str(new) and old.read_text() == "x=2\n"
                and new.read_text() == "x=1\n", "protected update missing or changed")
        t.row["outcome"] = "located protected update"
    else:
        bad = t.f.vdb / "app-misc/anchor-1/RDEPEND"
        write(bad, "${DEPEND}\n")
        report = t.call(1, "doctor", "rescue")
        finding, = report["findings"]
        require(not report["dependencies_checked"] and finding["area"] == "vdb"
                and finding["subject"] == str(bad) and finding["next_check"] == "arise doctor vdb",
                "missing database diagnosis")
        t.row["outcome"] = "located invalid dependency"


def measure(binary, tool, mode, case):
    with tempfile.TemporaryDirectory(prefix="arise-effort-") as tmp:
        f = Fixture(Path(tmp))
        if case in ("openmp", "blocked", "replacement"):
            f.openmp()
            if case in ("blocked", "replacement"):
                f.package("sci-ml/llama-cpp", "1.1.1", KEYWORDS="~amd64", RDEPEND="llvm-runtimes/openmp:=")
        elif case == "cycle":
            f.cycle()
        elif case == "ladder":
            f.package("app-misc/demo", "1", installed=True)
            f.package("app-misc/demo", "2")
            f.package("app-misc/demo", "3", DEPEND=">=app-misc/demo-2")
        elif case in ("clean", "keyword", "mask", "use"):
            f.package("app-misc/demo", "2", KEYWORDS="~amd64" if case == "keyword" else "amd64", IUSE="ssl")
            if case == "mask":
                write(f.config / "package.mask", "# broken build\napp-misc/demo\n")
            if case == "use":
                f.package("app-misc/client", "1", RDEPEND="app-misc/demo[ssl]")
        t = Trial(f, tool, mode, binary, case)
        # These fixtures require the old provider through removal hooks.
        # Exercise both the default replacement exception and strict refusal.
        if case in ("blocked", "cycle"):
            t.cmd.append("--strictness=pms")
            t.row["strictness"] = "pms"
        if case in ("openmp", "blocked", "replacement"):
            moved_rule(t, case == "blocked")
        elif case in ("keyword", "mask", "use"):
            policy(t, case)
        elif case == "cycle":
            plan = t.call(1, "-puDN", "@world")
            require(not plan["complete"] and plan["next_check_args"] == ["rescue", "cycles"]
                    and not plan.get("plan_sha256"), "missing read-only cycle check")
            cycle = t.call(0, "rescue", "cycles")
            require(cycle["temporary_removals"] == ["app-misc/client-1"]
                    and cycle["restore_targets"] == ["=app-misc/client-2:0::gentoo"]
                    and [a["cpv"] for a in cycle["projected_actions"]] == ["app-misc/demo-2", "app-misc/client-2"]
                    and (f.vdb / "app-misc/client-1/CONTENTS").is_file(), "incorrect cycle rehearsal")
            t.row["outcome"] = "rehearsed temporary removal and restoration"
        elif case == "ladder":
            plan = t.call(1, "-p", "=app-misc/demo-3")
            item = suggestion(plan, "intermediate-upgrade", 2)
            require(item["stage_targets"] == [["=app-misc/demo-2::gentoo"], ["=app-misc/demo-3"]],
                    "incorrect stages")
            t.row["outcome"] = "identified verified stages"
        elif case == "clean":
            t.finish(["-p", "app-misc/demo"], ["app-misc/demo-2"])
        elif case in ("config", "vdb", "journal", "health"):
            recovery(t, case)
        else:
            raise ValueError(f"unknown task {case}")
        return t.row


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arise", type=Path)
    parser.add_argument("--baseline", type=Path, help="also replay the moved keyword with another Arise binary")
    parser.add_argument("--references", action="store_true", help="include emerge and pmerge on shared tasks")
    parser.add_argument("--json", action="store_true")
    args = parser.parse_args()
    rows = [measure(args.arise.resolve(), "arise", "json", case) for case in
            ("clean", "openmp", "replacement", "blocked", "keyword", "mask", "use", "ladder", "cycle", "vdb", "journal", "config", "health")]
    rows.append(measure(args.arise.resolve(), "arise", "text", "openmp"))
    if args.baseline:
        for mode in ("text", "json"):
            rows.append(measure(args.baseline.resolve(), "baseline", mode, "openmp"))
    if args.references:
        for case in ("clean", "keyword"):
            for tool in ("arise", "portage", "pkgcore"):
                rows.append(measure(args.arise.resolve(), tool, "text", case))
    if args.json:
        print(json.dumps(dict(schema=1, results=rows)))
        return
    print("Tool      Mode  Scenario  Commands  Lookups  Edits  Decisions  Output bytes  Outcome")
    for r in rows:
        print(f"{r['tool']:9} {r['mode']:5} {r['scenario']:9} {r['commands']:8} {r['lookups']:8}"
              f" {r['policy_edits']:6} {len(r['decisions']):10} {r['output_bytes']:13}  {r['outcome']}")


if __name__ == "__main__":
    main()
