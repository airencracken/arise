#!/usr/bin/env python3
"""Exercise news planning, review stops, and stale exports in a disposable root."""
import argparse
import hashlib
import json
from pathlib import Path
import runpy
import tempfile

helpers = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
write = helpers["write"]


def snapshot(root):
    return {str(p): hashlib.sha256(p.read_bytes()).digest()
            for base in ("var/db/pkg", "var/lib/gentoo/news", "var/lib/portage")
            for p in (root / base).rglob("*") if p.is_file()}


def check(root, binary):
    helpers["prepare"](root)
    run = helpers["isolated_runner"](root, binary)
    repo = root / "var/db/repos/gentoo"
    category, name = helpers["ATOMS"][0].split("/")
    cp = f"{category}/{name}"
    run(["/arise", "index"], 0)
    run(["/arise", "--pretend", "--save-plan", "/setup.json", "install", cp], 0)
    run(["/arise", "--approve-plan", "/setup.json", "install", cp], 0)
    item = "2026-01-01-rebuild"
    article = repo / "metadata/news" / item / (item + ".en.txt")
    text = (f"Title: Migration\nRevision: 2\nNews-Item-Format: 2.0\nDisplay-If-Installed: {cp}\n"
            f"Display-If-Keyword: amd64\nDisplay-If-Profile: local\n\n"
            f"Inspect the configuration. $(touch /unsafe)\n# emerge -av1 '>={cp}-1'\n"
            "emerge --depclean > /unsafe\n")
    write(article, text)
    write(root / "var/lib/gentoo/news/news-gentoo.unread", item + "\n")
    before = snapshot(root)
    args = ["/arise", "--json", "news", "plan"]
    plan = json.loads(run([*args, "--export", "/review.sh"], 0))
    if len(plan["items"]) != 1:
        raise RuntimeError(plan)
    steps = plan["items"][0]["steps"]
    if (plan["blocked"] or [s["kind"] for s in steps] != ["review", "install", "review"]
            or steps[1]["first_line"] != 9 or not steps[1].get("actions")):
        raise RuntimeError(plan)
    if "/unsafe" in (root / "review.sh").read_text():
        raise RuntimeError("Raw news in script")
    review = ["/bin/sh", "-c", 'PATH="/:$PATH" exec /bin/sh /review.sh']
    run(review, 2, answer="stop\n")
    run(review, 0, answer="reviewed\nreviewed\n")
    if before != snapshot(root) or (root / "unsafe").exists():
        raise RuntimeError("Preview or export changed target state")
    print("Verified native package preview, source citation, manual stops, and untouched VDB, world, and news")
    for path, changed in [(article, text.replace("Revision: 2", "Revision: 3")),
                          (root / "var/lib/portage/world", ""),
                          (root / "etc/portage/make.conf", 'ACCEPT_KEYWORDS="~amd64"\n')]:
        old = path.read_bytes()
        path.write_text(changed)
        output = run(review, 1, answer="reviewed\n")
        if "Regenerate" not in output:
            raise RuntimeError(output)
        path.write_bytes(old)
    print("Rejected changed news revisions, world selections, and package policy")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="arise-news-") as temp:
        check(Path(temp) / "root", args.binary.resolve(strict=True))
