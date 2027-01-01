"""Verify USE previews and terminal review actions in a disposable Gentoo root."""

import json
import os
from pathlib import Path
import pty
import runpy
import select
import subprocess
import tempfile
import termios
import time


def interact(command, steps, width=130):
    """Wait for each prompt before sending input. No sleeps or live-root fallback."""
    transcript = bytearray()
    master, slave = pty.openpty()
    with os.fdopen(master, "r+b", buffering=0) as terminal, os.fdopen(slave, "r+b", buffering=0) as screen:
        termios.tcsetwinsize(screen, (30, width))
        with subprocess.Popen(command, stdin=screen, stdout=screen, stderr=screen) as child:
            screen.close()
            try:
                for prompt, keys in steps:
                    output = bytearray()
                    deadline = time.monotonic() + 15
                    while prompt not in output:
                        delay = deadline - time.monotonic()
                        if delay <= 0 or not select.select([terminal], [], [], delay)[0]:
                            raise RuntimeError(f"waiting for {prompt!r}, last output {output[-1900:]!r}")
                        try:
                            chunk = terminal.read(65536)
                        except OSError as exc:
                            raise RuntimeError(f"terminal read failed before {prompt!r}, last output {output[-1900:]!r}") from exc
                        if not chunk:
                            raise RuntimeError(f"terminal closed before {prompt!r}")
                        output.extend(chunk)
                        transcript.extend(chunk)
                    terminal.write(keys() if callable(keys) else keys)
                if child.wait(timeout=10) != 0:
                    raise RuntimeError(f"terminal exited with {child.returncode}")
                return transcript
            finally:
                if child.poll() is None:
                    child.kill()


def check_dashboard(lab, root, binary):
    write = lab["write"]
    base = lab["isolated_command"](root, binary) + ["--setenv", "TERM", "xterm-256color", "/arise"]
    interact(base + ["--pretend", "tui"], [
        (b"s Sort", b"s"), (b"Sort by", b"jl"), (b"S Reverse", b"J"),
        (b"USE flags", b"g"), (b"Commands", b"q")], width=42)
    interact(base + ["--pretend", "rescue", "--tui"], [
        (b"Python cleaner", b"\x10"), (b"Find a tool", b"scheme"),
        (b"Color schemes", b"\r"), (b"Color disabled by terminal settings", b"\x1b"), (b"inspect", b"q")])
    # No Enter keystroke before either preview. Check the narrow stacked
    # package pane and an inherited USE change in the wide profile pane.
    interact(base + ["search", "--tui", "alpha"], [(b"Parallel checkpoint fixture", b"i"),
             (b"No installed matches", b"i"), (b"Parallel checkpoint fixture", b"q")], width=80)
    interact(base + ["search", "--tui", "alpha"], [
        (b"Theme: mono", b"s"), (b"Sort by", b"\x1b[F\r"),
        (b"unknown", b"S"), ("↓".encode(), b"q")], width=80)
    write(root / "root/.cache/eselect-repo/repositories.xml",
          "<repositories><repo><name>fixture-overlay</name></repo></repositories>")
    interact(base + ["overlays", "--tui"], [(b"fixture-overlay", b"\r"),
             (b"Parallel checkpoint fixture", b"p"), (b"verified", b"q")])
    profiles = root / "var/db/repos/gentoo/profiles"
    write(profiles / "profiles.desc", "amd64 local stable\namd64 other stable\n")
    write(profiles / "other/parent", "../local\n")
    write(profiles / "other/eapi", "8\n")
    write(profiles / "other/make.defaults", 'USE="fixture-change"\n')
    interact(base + ["profile", "--tui"], [(b"active", b"j"), (b"fixture-change", b"q")])
    item = "2026-12-01-test"
    article = root / "var/db/repos/gentoo/metadata/news" / item / (item + ".en.txt")
    write(article, "Title: Local migration\nNews-Item-Format: 2.0\nRevision: 1\n\n$(touch /bad)\n")
    marker = root / "var/lib/gentoo/news/news-gentoo.unread"
    write(marker, item + "\n")
    archived = "2026-01-01-archive"
    write(article.parent.parent / archived / (archived + ".en.txt"),
          "Title: Past migration\nNews-Item-Format: 2.0\nRevision: 1\nDisplay-If-Installed: cat/absent\n\nHistory\n")
    news = base + ["news", "--tui"]
    interact(news, [(b"i all", b"i"), (b"Past migration", b"i"), (b"CURRENT / NEWS", b"q")])
    assert marker.read_text() == item + "\n"
    interact(news, [(b"Local migration", b"a"), (b"as read?", b"n"), (b"mark read", b"q")])
    assert marker.read_text() == item + "\n"
    interact(news, [(b"Local migration", b"a"), (b"as read?", b"y"), (b"impact Tab details", b"q")])
    assert marker.read_text() == "" and not (root / "bad").exists()

    config = root / "etc/portage/make.conf"
    write(config, config.read_text() + 'CONFIG_PROTECT="/etc"\n')
    write(root / "etc/dispatch-conf.conf",
          "archive-dir=/etc/config-archive\ndiff=diff -u %s %s\nreplace-cvs=no\nreplace-wscomments=no\n")
    local = root / "etc/service.conf"
    original = "port=9\n# keep this\n"
    update = "port=10\nskip=1\nextra=2\n"
    incoming = root / "etc/._cfg0000_service.conf"
    write(local, original)
    write(incoming, update)
    review = [(b"service.conf", b"\r"), (b"Proposed file", b"\x1b[F"), (b"New option", b" "),
              (b"1 addition", b"u")]
    interact(base + ["--pretend", "dispatch-conf", "--tui"], review + [(b"Review only", b"q")])
    assert local.read_text() == original and incoming.read_text() == update
    interact(base + ["dispatch-conf", "--tui"],
             review + [(b"apply", b"u"), (b"save with backup", b"y"), (b"No entries", b"q")])
    assert local.read_text() == original + "extra=2\n" and not incoming.exists()
    assert (root / "etc/config-archive/etc/service.conf").read_text() == original
    assert (root / "etc/config-archive/etc/service.conf.dist").read_text() == update
    print("Package filters, overlays, profile previews, news, drafts, and archives passed in the isolated terminal.")
    packages = ["search", "--tui", "alpha"]
    stage = [(b"Parallel checkpoint fixture", b"+P"), (b"Review install", b"A")]
    interact(base + ["--pretend", *packages], stage + [
        (b"Review only", b"q"), (b"Discard pending", b"y")])
    installed = root / "var/db/pkg/app-misc/alpha-1"
    assert not installed.exists()
    use_stage = [(b"Parallel checkpoint fixture", b"p"), (b"stage   D DOT", b" P"),
                 (b"Review package.use", b"A")]

    # Persist only requests. The CLI and dashboard can read each other's
    # drafts, and changes to local policy must be visible on the next solve.
    cli = lab["isolated_runner"](root, Path("arise").resolve())
    interact(base + packages, use_stage[:-1] + [
        (b"Review package.use", b"w"), (b"Save requests", b"minimal\r"),
        (b"draft minimal. Press o", b"q"), (b"Discard pending", b"y")])
    saved = json.loads(cli(["/arise", "--json", "draft", "show", "minimal"], 0))
    assert saved == {"schema": 1, "requests": [{"target": "app-misc/alpha", "use": ["app-misc/alpha:0 -extra"]}]}
    preview_cmd = ["/arise", "--json", "draft", "preview"]
    reviewed = json.loads(cli(preview_cmd + ["minimal"], 0))
    assert reviewed["stage"] == "package.use" and len(reviewed["actions"]) == 1
    # A previously editable flag is no longer available after a profile change.
    mask = profiles / "local/use.mask"
    write(mask, "extra\n")
    assert "unavailable or locked" in cli(preview_cmd + ["minimal"], 1)
    write(mask, "")
    cli(["/arise", "draft", "save", "pair", "app-misc/alpha", "app-misc/bravo"], 0)
    log = "/tmp/forecast.log"
    write(root / log[1:], "".join(
        f"{start}: >>> emerge (1 of 1) app-misc/{name}-1::gentoo to /\n"
        f"{start+duration}: ::: completed emerge (1 of 1) app-misc/{name}-1::gentoo to /\n"
        for start, duration, name in [(1700000000, 60, "alpha"), (1700000100, 120, "bravo")]))
    timed = ["/arise", "--emerge-log", log, "--jobs", "2", "--json"]
    fast, slow = json.loads(cli([*timed, "solve", "app-misc/alpha", "--minimize-build-time"], 0))["solutions"]
    assert fast["forecast"]["elapsed_seconds"] == 60 and slow["forecast"]["elapsed_seconds"] == 180, (fast, slow)
    compared = json.loads(cli([*timed, "draft", "compare", "minimal", "pair"], 0))
    assert len(compared["left"]["unique_builds"]) == 1 and len(compared["right"]["unique_builds"]) == 2, compared
    assert compared["left"]["requests"] == saved["requests"]
    assert compared["right"]["forecast"]["elapsed_seconds"] == 180, compared["right"]["forecast"]
    interact(base + ["--pretend", "draft", "--tui", "minimal", "pair"], [(b"Side by side", b"q")])
    goals = ["solve", "app-misc/alpha", "--avoid", "app-misc/bravo", "--minimize-build-time"]
    solution, = json.loads(cli(["/arise", "--json", *goals], 0))["solutions"]
    assert solution["plan"]["policy_changes"] == ["app-misc/alpha:0 -extra"] and solution["source_builds"] == 1, solution
    blocked = json.loads(cli(["/arise", "--json", *goals, "--keep-use", "app-misc/alpha:extra"], 1))
    assert not blocked["solutions"] and blocked["rejected"]
    interact(base + ["solve", "--tui", *goals[1:]], [(b"Change conditional", b"q")])
    pair = preview_cmd + ["pair", "--without", "app-misc/alpha"]
    diff = json.loads(cli(pair, 0))
    assert [b["action"]["cpv"] for b in diff["dropped"]] == ["app-misc/alpha-1"] and not diff["added"]
    assert json.loads(cli(preview_cmd + ["pair", "--without", "app-misc/bravo"], 0))["dropped"] == []
    policy = root / "etc/portage/package.use/preview"
    prior = policy.read_text()
    write(policy, "app-misc/alpha:0 -extra\n")
    delta = json.loads(cli(preview_cmd + ["pair", "--without", "app-misc/bravo"], 0))
    assert [b["action"]["cpv"] for b in delta["dropped"]] == ["app-misc/bravo-1"]
    write(policy, prior)
    interact(base + ["--pretend", *packages], [
        (b"Parallel checkpoint fixture", b"P"), (b"Nothing staged", b"o"),
        (b"Open draft", b"pair\r"), (b"Review install", b"D"), (b"Compare with", b"minimal\r"),
        (b"Side by side", b"P"), (b"Review install", b"gd"),
        (b"Build comparison", b"P"), (b"Review install", b"q"), (b"Discard pending", b"y")])
    assert not installed.exists() and not list((root / "etc/portage/package.use").glob("zzzz-arise-*"))
    print("Shared CLI and dashboard drafts, policy changes, and per-request costs passed.")

    def change_policy():
        write(config, config.read_text() + "# edit after review\n")
        return b"y"

    interact(base + packages, use_stage + [
        (b"Apply package.use", change_policy), (b"state changed", b"q"), (b"Discard pending", b"y")])
    assert not installed.exists() and not list((root / "etc/portage/package.use").glob("zzzz-arise-*"))
    interact(base + packages, use_stage[:-1] + [
        (b"Review package.use", b"e"), (b"1 USE edit", b"P"),
        (b"Review package.use", b"A"), (b"Apply package.use", b"y"),
        (b"Review install", b"A"), (b"Apply install", b"y"), (b"Completed install", b"q")])
    fragments = list((root / "etc/portage/package.use").glob("zzzz-arise-*"))
    assert len(fragments) == 1 and fragments[0].read_text() == "app-misc/alpha:0 -extra\n"
    assert installed.exists() and not (root / "var/db/pkg/app-misc/bravo-1").exists()
    world = root / "var/lib/portage/world"
    assert "app-misc/alpha" in world.read_text().splitlines()
    interact(base + packages, [
        (b"Parallel checkpoint fixture", b"-P"), (b"Review uninstall", b"A"),
        (b"Apply uninstall", b"y"), (b"Completed uninstall", b"q")])
    assert not installed.exists() and "app-misc/alpha" in world.read_text().splitlines()
    # Standalone uninstall keeps the selection. @world should propose
    # reinstalling it, and staging the result must stay read-only.
    interact(base + ["--pretend", "tui"], [
        (b"s Sort", b"\x10"), (b"Find a tool", b"world plan\r"), (b"verified", b"P"),
        (b"Review install", b"q"), (b"Discard pending", b"y")])
    assert not installed.exists()
    print("Pending USE edits, installs, removals, and world previews passed in the isolated terminal.")


def check_overlay_plan(lab, root):
    lab["prepare"](root)
    write = lab["write"]
    cli = lab["isolated_runner"](root, Path("arise").resolve())
    repo = root / "var/db/repos/extra"
    write(repo / "metadata/layout.conf", "masters = gentoo\nthin-manifests = true\n")
    write(repo / "profiles/repo_name", "extra\n")
    write(repo / "profiles/categories", "app-misc\n")
    config = root / "etc/portage/repos.conf"
    write(config, config.read_text() + "[extra]\nlocation = /var/db/repos/extra\n")
    app = lab["ATOMS"][0]
    write(repo / app / "alpha-2.ebuild", lab["EBUILD"])
    write(repo / "app-misc/lost/lost-1.ebuild", lab["EBUILD"])
    world = root / "var/lib/portage/world"
    write(world, app + "\n")
    for pkg in ("alpha-0", "lost-1", "bravo-1"):
        for key, value in {"EAPI": "8", "SLOT": "0", "repository": "extra", "CONTENTS": ""}.items():
            write(root / "var/db/pkg/app-misc" / pkg / key, value + "\n")
    # Same installed version, with only the install-time dependency removed.
    write(root / "var/db/pkg/app-misc/lost-1/IDEPEND", "app-misc/bravo\n")
    cli(["/arise", "index"], 0)
    args = ["/arise", "--json", "overlays", "--without", "extra"]
    def snapshot():
        return {str(p): p.read_bytes() for base in ("etc/portage", "var/db/pkg", "var/lib/portage", "var/db/repos")
                for p in (root / base).rglob("*") if p.is_file()}
    write(root / "etc/portage/sets/core", app + "\n")
    write(root / "etc/portage/sets/laptop", "@core\n" + app + "\n")
    write(root / "etc/portage/sets/saved", "app-misc/bravo:0\napp-misc/charlie\n")
    profile = root / "var/db/repos/gentoo/profiles/local/packages"
    write(profile, "*app-misc/alpha\n")
    write(world.with_name("world_sets"), "@saved\n")
    selected = json.loads(cli(["/arise", "search", "--world", "--installed", "--json"], 0))
    assert {r["Package"] for r in selected} == {"alpha", "bravo"}, selected
    preview = json.loads(cli(["/arise", "--json", "-puDN", "@world"], 0))
    assert "app-misc/charlie-1" in {a["cpv"] for a in preview["actions"]}, preview
    simulation = json.loads(cli(["/arise", "--json", "simulate", "@world"], 0))
    assert simulation["verified"] and "app-misc/charlie-1" in {a["cpv"] for a in simulation["actions"]}, simulation
    cli(["/arise", "solve", "@world"], 0)
    cli(["/arise", "explore", "@world", "--plain"], 0)
    write(profile, "")
    write(world.with_name("world_sets"), "")
    before = snapshot()
    members = json.loads(cli(["/arise", "--json", "sets", "@laptop"], 0))
    assert members["items"][0]["data"]["members"] == [app], members
    report = json.loads(cli(args, 0))
    assert report["schema"] == "arise.overlay-plan.v1" and report["excluded_recipes"] == 2, report
    assert report["before"]["actions"][0]["cpv"] == app + "-2", report
    assert report["after"]["actions"][0]["cpv"] == app + "-1", report
    by_id = {row["cpv"]: row for row in report["installed"]}
    assert by_id[app + "-0"]["selected_replacement"] == app + "-1::gentoo", by_id
    assert by_id["app-misc/lost-1"]["status"] == "no recipe", by_id
    assert by_id["app-misc/bravo-1"]["status"] == "indexed", by_id
    assert by_id["app-misc/bravo-1"]["rebuild_candidate"] == "app-misc/bravo-1::gentoo", by_id
    assert report["after"]["removals"] == 0 and report["diff"]["changes"], report
    for name in ("@laptop", "@system"):
        update = json.loads(cli([*args, "--set", name], 0))
        assert update["set"] == name and update["after"]["verified"], update
        if name == "@laptop":
            assert update["before"]["actions"][0]["cpv"] == app + "-2", update
    cli([*args, "--set", "@absent"], 1)
    cli(["/arise", "overlays", "--set", "@system"], 1)
    cli(["/arise", "explore", "@laptop", "--plain"], 0)
    cli(["/arise", "-puDN", "@laptop"], 0)
    cli(["/arise", "solve", "@laptop"], 0)
    simulation = json.loads(cli(["/arise", "--json", "simulate", "@laptop"], 0))
    assert simulation["set"] == "@laptop" and simulation["verified"], simulation
    cli([*args[:-1], "unknown"], 1)
    cli([*args, "--fetch"], 1)
    assert "master" in cli(["/arise", "overlays", "--without", "gentoo"], 1)
    base = lab["isolated_command"](root, Path("arise-tui").resolve()) + ["--setenv", "TERM", "xterm-256color", "/arise"]
    changed = ["sets", "@changed-deps"]
    assert "=app-misc/lost-1" in cli(["/arise", *changed], 0)
    result = json.loads(cli(["/arise", "--json", *changed], 0))
    assert result["items"][0]["data"]["members"] == ["=app-misc/lost-1"], result
    interact(base + ["sets", "--tui", "@changed-deps"], [(b"@changed-deps", b"m"), (b"lost-1", b"q")])
    interact(base + ["overlays", "--tui", "extra"], [(b"configured", b"p"), (b"Impact summary", b"q")])
    interact(base + ["sets", "--tui", "@laptop"], [
        (b"@laptop", b"m"), (b"app-misc/alpha", b"v"), (b"alpha-0", b"d"),
        (b"RETIREMENT", b"q")], width=48)
    interact(base + ["sets", "--tui", "@laptop"], [(b"@laptop", b"b"), (b"Update comparison", b"q")])
    interact(base + ["sets", "--tui", "@system"], [(b"@system", b"o"), (b"configured", b"q")])
    interact(base + ["slots", "--tui"], [(b"app-misc/alpha", b"\r"), (b"same slot", b"q")])
    interact(base + ["audit", "plan", "--tui"], [(b"Update comparison", b"q")])
    interact(base + ["search", "--tui", "alpha"], [(b"installed", b"b"), (b"No readable", b"q")])
    assert snapshot() == before
    write(root / "etc/portage/sets/pinned", app + "::extra\n")
    problem = cli(["/arise", "overlays", "--without", "extra", "--set", "@pinned"], 1)
    assert "Review repository pin in @pinned" in problem, problem
    write(world, app + "::extra\n")
    blocked = cli(["/arise", "overlays", "--without", "extra"], 1)
    assert "Review repository pin" in blocked and "world still names" in blocked, blocked
    write(world, "=" + app + "-2::extra\n")
    blocked = cli(["/arise", "overlays", "--without", "extra"], 1)
    assert "Comparison withheld" in blocked, blocked
    print("Overlay exclusions, same-slot fallback, pinned world, and binary dashboard entry points passed.")


def check_profile_plan(lab, root):
    lab["prepare"](root)
    app, extra, system = lab["ATOMS"][:3]
    write = lab["write"]
    repo = root / "var/db/repos/gentoo"
    profiles = repo / "profiles"
    write(profiles / "profiles.desc", "amd64 local stable\namd64 other stable\n")
    write(profiles / "other/parent", "../local\n")
    write(profiles / "other/eapi", "8\n")
    write(profiles / "other/make.defaults", 'USE="extra"\n')
    write(profiles / "other/packages", f"*{system}\n")
    write(repo / app / "alpha-1.ebuild",
          lab["EBUILD"] + f'\nIUSE="extra"\nRDEPEND="extra? ( {extra} )"\n')
    world = root / "var/lib/portage/world"
    write(world, app + "\n")
    config = root / "etc/portage"
    link = config / "make.profile"
    selected = os.readlink(link)
    cli = lab["isolated_runner"](root, Path("arise").resolve())
    cli(["/arise", "index"], 0)
    args = ["/arise", "--json", "profile", "plan", "gentoo:other"]
    trace = json.loads(cli(["/arise", "--json", "profile", "why", "USE", "gentoo:other"], 0))
    assert trace["schema"] == "arise.profile-why.v1" and trace["effective"] == "extra", trace
    assert trace["steps"][-1]["source"]["path"].endswith("/other/make.defaults"), trace
    cli(["/arise", "profile", "why"], 2)
    report = json.loads(cli(args, 0))
    assert report["schema"] == "arise.profile-plan.v1" and report["delta"]["builds"] == 2, report
    assert report["before"]["builds"] == 1 and report["after"]["builds"] == 3, report
    assert report["delta"]["estimated_serial_merge_seconds"] is None, report
    assert report["before"]["actions_sha256"] != report["after"]["actions_sha256"]
    text = cli(["/arise", "profile", "plan", "gentoo:other"], 0)
    assert "+extra" in text and extra in text and system in text and f"dependency of {app}" in text, text
    same = json.loads(cli([*args[:-1], "gentoo:local"], 0))
    assert not same["diff"]["changes"] and same["after"]["actions_sha256"] == report["before"]["actions_sha256"]
    cli(args[:-1], 2)
    cli([*args[:-1], "gentoo:unknown"], 1)
    base = lab["isolated_command"](root, Path("arise-tui").resolve()) + ["--setenv", "TERM", "xterm-256color", "/arise"]
    interact(base + ["profile", "--tui"], [(b"active", b"j"), (b"extra", b"p"), (b"+2 builds", b"q")])
    interact(base + ["profile", "--tui"], [(b"active", b"j"), (b"extra", b"\r"),
             (b"Profile inputs only", b"j"), (b"trace setting", b"w"), (b"Global value", b"q")])
    write(config / "package.use/preview", f"{app} -extra\n")
    overridden = json.loads(cli(args, 0))
    assert overridden["delta"]["builds"] == 1 and overridden["before"]["builds"] == 1, overridden
    write(profiles / "other/package.mask", system + "\n")
    blocked = json.loads(cli(args, 1))
    assert blocked["before"]["verified"] and not blocked["after"]["verified"], blocked
    assert blocked["after"]["problem"] and blocked["delta"] is None and blocked["diff"] is None, blocked
    assert os.readlink(link) == selected and world.read_text() == app + "\n"
    assert (config / "package.use/preview").read_text() == f"{app} -extra\n"
    assert not list((root / "var/db/pkg").glob("*/*"))
    print("Profile @world plans, user overrides, blocked results, and dashboard preview passed.")


def check_binary_flags(lab, root):
    lab["prepare"](root)
    config = root / "etc/portage/make.conf"
    original = config.read_text()
    app = lab["ATOMS"][0]
    cli = lab["isolated_runner"](root, Path("arise").resolve())
    lab["write"](config, original + 'CFLAGS="-O3"\n')
    cli(["/arise", "index"], 0)
    cli(["/arise", "install", app], 0)
    lab["write"](config, original + 'CFLAGS="-O2"\n')
    cli(["/arise", "--buildpkgonly", "install", app], 0)
    assert (root / "var/db/pkg" / (app + "-1") / "CFLAGS").read_text().strip() == "-O3"
    args = ["audit", "binary", app]
    text = cli(["/arise", *args], 0)
    assert 'CFLAGS (installed) "-O3" -> "-O2"' in text, text
    data = json.loads(cli(["/arise", "--json", *args], 0))
    candidate, = data["rows"][0]["binaries"]
    flags, = [s for s in candidate["settings"] if s["name"] == "CFLAGS"]
    assert (flags["local_basis"], flags["local"], flags["binary"]) == ("installed", "-O3", "-O2"), flags
    base = lab["isolated_command"](root, Path("arise-tui").resolve())
    interact(base + ["--setenv", "TERM", "xterm-256color", "/arise", "audit", "binary", "--tui", app],
             [(b'CFLAGS (installed)', b'q')])
    print("Installed and cached compiler settings matched in text, JSON, and the dashboard.")


def check_versions(lab, root, binary):
    # Distinct slots and files. Exercise the older recipe with a newer one available.
    repo = root / "var/db/repos/gentoo"
    second = lab["EBUILD"].replace('SLOT="0"', 'SLOT="2"').replace("${PN}.o", "${PF}.o")
    lab["write"](repo / "app-misc/alpha/alpha-2.ebuild", second)
    run = lab["isolated_runner"](root, binary)
    run(["/arise", "index"], 0)
    target = "=app-misc/alpha-1::gentoo"
    for program in (binary, Path("arise").resolve()):
        cli = lab["isolated_runner"](root, program)
        preview = json.loads(cli(["/arise", "--json", "explore", target, "--use", "extra"], 0))
        assert preview["package_use"] == ["app-misc/alpha:0 extra"]
        assert [a["cpv"] for a in preview["baseline"]["actions"]] == ["app-misc/alpha-1"]
    run(["/arise", "install", "=app-misc/alpha-2"], 0)
    base = lab["isolated_command"](root, binary) + ["--setenv", "TERM", "xterm-256color",
                                                  "/arise", "search", "--tui", "alpha"]
    interact(base, [(b"Parallel checkpoint fixture", b"\r"), (b"Indexed recipes", b"G+P"),
                    (b"Review install", b"A"), (b"Apply install", b"y"), (b"Completed install", b"q")])
    vdb = root / "var/db/pkg/app-misc"
    assert (vdb / "alpha-1").is_dir() and (vdb / "alpha-2").is_dir()
    interact(base, [(b"Parallel checkpoint fixture", b"-"), (b"Several versions", b"\r"),
                    (b"Indexed recipes", b"iG-P"), (b"Review uninstall", b"A"),
                    (b"Apply uninstall", b"y"), (b"Completed uninstall", b"q")])
    assert not (vdb / "alpha-1").exists() and (vdb / "alpha-2").is_dir()
    assert not (root / "opt/arise-test/alpha.o").exists() and (root / "opt/arise-test/alpha-2.o").is_file()
    print("Exact previews and two-slot install and removal passed in the isolated terminal.")


def check_alternatives(lab, root):
    lab["prepare"](root)
    app, lib, other, extra = lab["ATOMS"][:4]
    write, recipe = lab["write"], lab["EBUILD"]
    repo = root / "var/db/repos/gentoo"
    write(repo / app / "alpha-1.ebuild", recipe + f'\nIUSE="+video"\nRDEPEND="video? ( {lib}[fast] )"\n')
    write(repo / lib / "bravo-1.ebuild", recipe + '\nIUSE="fast"\n')
    write(repo / other / "charlie-2.ebuild",
          recipe.replace('KEYWORDS="amd64"', 'KEYWORDS="~amd64"') + f'\nRDEPEND="{extra}"\n')
    stream, audio = lab["ATOMS"][4:]
    write(repo / stream / "echo-1.ebuild", recipe + f'\nIUSE="+sound"\nRDEPEND="sound? ( {audio}[opus] )"\n')
    write(repo / audio / "foxtrot-1.ebuild", recipe + '\nIUSE="opus"\n')
    chain = ["app-misc/" + name for name in ("rakudo", "nqp", "moarvm")]
    rules = [f"={cp}-1::gentoo ~amd64" for cp in chain]
    testing = recipe.replace('KEYWORDS="amd64"', 'KEYWORDS="~amd64"') + 'IUSE="+moar clang"\n'
    for cp, dep in zip(chain, ["~app-misc/nqp-1:0=[moar?,-clang]", "moar? ( ~app-misc/moarvm-1[clang=] )", extra]):
        write(repo / cp / (Path(cp).name + "-1.ebuild"), testing + f'RDEPEND="{dep}"\n')
    binary = Path("arise-tui").resolve()
    lab["isolated_runner"](root, binary)(["/arise", "index"], 0)

    def snapshot():
        return {str(p): p.read_bytes()
                for base in ["etc/portage", "var/lib/portage", "var/db/pkg"]
                for p in (root / base).rglob("*") if p.is_file()}

    before = snapshot()
    args = ["/arise", "--json", "explore"]
    exact = f"={other}-2::gentoo"
    lab["isolated_runner"](root, binary)(["/arise", "draft", "save", "pair", app, stream], 0)
    for path in [binary, Path("arise").resolve()]:
        run = lab["isolated_runner"](root, path)
        blocked = run(["/arise", "--pretend", chain[0]], 1)
        assert blocked.count("no installable version") == 1 and blocked.count("printf") == 1, blocked
        assert all(blocked.count(rule) == 1 for rule in rules), blocked
        trial = json.loads(run([*args, chain[0], "--fixes"], 0))["keyword_repair"]
        assert trial["verified"] and trial["requires_approval"] and trial["impact"]["installs"] == 4, trial
        assert [edit["after"] for edit in trial["proposed_changes"]] == rules, trial
        pair = json.loads(run(["/arise", "--json", "draft", "preview", "pair", "--fixes"], 0))
        assert [f["builds"] for f in pair["fixes"]] == [4, 2] and len(pair["blocked"]) == 4, pair
        fixes = json.loads(run([*args, app, "--fixes"], 0))
        assert [f["builds"] for f in fixes["fixes"]] == [2, 1], fixes
        for f in fixes["fixes"]:
            preview = json.loads(run([*args, app, *f["use_args"]], 0))["preview"]
            assert preview["verified"] and preview["builds"] == f["builds"], preview
        rows = json.loads(run([*args, other, "--keywords"], 0))["recipes"]
        assert rows[0]["recipe"] == exact and rows[0]["added"] == ["~amd64"], rows
        trial = json.loads(run([*args, other, "--keyword", exact], 0))
        assert trial["baseline"]["actions"][0]["cpv"] == other + "-1", trial
        assert [a["cpv"] for a in trial["preview"]["actions"]] == [extra + "-1", other + "-2"], trial
        assert "Trial package.accept_keywords" in run(["/arise", "explore", other, "--keyword", exact], 0)
        for invalid in ["", "**", other, f"={other}-2::foreign", f"={other}-1::gentoo"]:
            run([*args, other, "--keyword", invalid], 1)
        run([*args, other, "--fixes", "--keywords"], 1)
    base = lab["isolated_command"](root, binary) + ["--setenv", "TERM", "xterm-256color",
                                                  "/arise", "--pretend", "explore"]
    interact(base[:-1] + ["search", "--tui", "alpha"], [
        (b"Parallel checkpoint fixture", b"Po"), (b"Open draft", b"pair\r"),
        (b"Cannot proceed", b"f"), (b"2 verified options", b"\r"),
        (b"Review package.use", b"U"), (b"Cannot proceed", b"Y"),
        (b"Review package.use", b"q"), (b"Discard pending", b"y")])
    interact(base[:-1] + ["search", "--tui", "charlie"], [(b"Added ~amd64", b"q")])
    interact(base[:-1] + ["search", "--tui", "alpha"], [
        (b"Parallel checkpoint fixture", b"+P"), (b"Cannot proceed", b"ge"),
        (b"EXPLORE  app-misc/alpha", b"f"), (b"Option 1/2", b"\r"),
        (b"app-misc/bravo:0 fast", b"P"), (b"Review package.use", b"q"),
        (b"Discard pending", b"y")])
    interact(base + [app], [(b"compare USE fixes", b"f"), (b"Option 1/2", b"\r"),
                           (b"package.use", b"u"), (b"compare USE fixes", b"q")])
    interact(base + [other], [(b"keywords", b"v"), (b"Space tries", b" "),
                             (b"app-misc/delta-1", b"\x1b"), (b"keywords", b"q")])
    interact(base + [chain[0]], [(b"compare USE fixes", b"f"), (b"moarvm-1::gentoo", b"\x1b"),
                                 (b"compare USE fixes", b"q")])
    assert before == snapshot(), "an explorer trial modified the root"
    # Force a mixed fix. Disabling video breaks REQUIRED_USE and enabling
    # Opus introduces an unsatisfied dependency.
    player = repo / app / "alpha-1.ebuild"
    provider = repo / audio / "foxtrot-1.ebuild"
    write(player, player.read_text() + 'REQUIRED_USE="video"\n')
    write(provider, provider.read_text() + 'RDEPEND="opus? ( app-misc/unavailable )"\n')
    run(["/arise", "index"], 0)
    mixed = json.loads(run(["/arise", "--json", "draft", "preview", "pair", "--fixes"], 0))
    fix, = mixed["fixes"]
    assert fix["changes"] == [lib + ":0 fast", stream + ":0 -sound"], mixed
    assert fix["builds"] == 3 and mixed["checked"] <= 6, mixed
    assert before == snapshot(), "mixed trial modified the root"
    write(root / "etc/portage/package.use/mixed", "\n".join(fix["changes"]) + "\n")
    fresh = json.loads(run(["/arise", "--json", "--pretend", "--newuse", "--complete-graph", app, stream], 0))
    assert sorted(a["cpv"] for a in fresh["actions"]) == sorted(cp + "-1" for cp in (app, lib, stream)), fresh
    write(root / "etc/portage/package.accept_keywords/rakudo", "\n".join(rules) + "\n")
    replay = json.loads(run(["/arise", "--json", "--pretend", chain[0]], 0))
    assert replay["complete"] and [a["cpv"] for a in replay["actions"]] == [
        cp + "-1" for cp in [extra, *reversed(chain)]], replay
    print("Verified flag alternatives, a mixed fix against a fresh plan, and exact keyword trials.")


def check_retention(lab, root):
    lab["prepare"](root)
    app, lib, other, core = lab["ATOMS"][:4]
    repo = root / "var/db/repos/gentoo"
    lab["write"](repo / "profiles/local/packages", "*" + core + "\n")
    for cp in [app, other]:
        lab["write"](repo / cp / (Path(cp).name + "-1.ebuild"), lab["EBUILD"] + f'\nIUSE="+shared"\nRDEPEND="shared? ( {lib} )"\n')
    binary = Path("arise-tui").resolve()
    cli = lab["isolated_runner"](root, Path("arise").resolve())
    cli(["/arise", "index"], 0)
    cli(["/arise", "install", app, other], 0)
    why = ["/arise", "--json", "why", "--trace"]
    routes = json.loads(cli([*why, lib], 0))["results"][0]["trace"]["routes"]
    assert {route[0]["to"] for route in routes} == {app + "-1", other + "-1"}, routes
    trial, = json.loads(cli(["/arise", "--json", "why", "--suggest", lib], 0))["suggestions"]
    assert trial["verified"] and trial["builds"] == 2 and trial["package_use"] == [
        app + ":0 -shared", other + ":0 -shared"], trial
    needs = json.loads(cli([*why, app], 0))["results"][0]["trace"]["needs"]
    assert needs[0]["to"] == lib + "-1"
    terminal = lab["isolated_command"](root, binary) + ["--setenv", "TERM", "xterm-256color", "/arise"]
    interact(terminal + ["history", "insights", "--tui", app], [(b"BUILD INSIGHTS", b"p"), (b"Requested goals", b"q")])
    interact(terminal + ["why", "--tui", lib], [(b"DEPENDENCY PATHS", b"a"), (b"CONSUMER REBUILDS", b"q")])
    for cp in [app, other]:
        cli(["/arise", "deselect", cp], 0)
    world = root / "var/lib/portage/world"
    before = world.read_bytes()
    keep = ["--keep", "=" + app + "-1"]
    cmd = ["/arise", "--json", "--pretend", "depclean"]
    plan = json.loads(cli([*cmd, *keep], 0))
    assert plan["targets"] == ["=" + other + "-1"] and plan["complete"], plan
    base = lab["isolated_command"](root, binary) + ["--setenv", "TERM", "xterm-256color",
                                                  "/arise", "--pretend", "depclean", "--tui"]
    interact(base, [(b"3 proposed", b"/alpha\r "), (b"--keep =app-misc/alpha-1", b"u"),
                    (b"uninstall", b"q")])
    assert world.read_bytes() == before
    digest = plan["plan_sha256"]
    approved = ["/arise", "--approve-plan-sha256", digest, "depclean"]
    cli(approved, 1)
    cli([*approved, *keep], 0)
    db = root / "var/db/pkg"
    assert world.read_bytes() == before and not (db / (other + "-1")).exists()
    assert all((db / (cp + "-1")).exists() for cp in [app, lib])
    print("Retention matched a fresh reviewed cleanup. The shared dependency and world file survived.")


def main():
    lab = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
    with tempfile.TemporaryDirectory() as tmp:
        check_binary_flags(lab, Path(tmp))
    with tempfile.TemporaryDirectory() as tmp:
        check_alternatives(lab, Path(tmp))
    with tempfile.TemporaryDirectory() as tmp:
        check_retention(lab, Path(tmp))
    with tempfile.TemporaryDirectory() as tmp:
        check_profile_plan(lab, Path(tmp))
    with tempfile.TemporaryDirectory() as tmp:
        check_overlay_plan(lab, Path(tmp))
    app, extra = lab["ATOMS"][:2]
    write = lab["write"]
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        lab["prepare"](root)
        binary = Path("arise-tui").resolve()
        run = lab["isolated_runner"](root, binary)
        repo = root / "var/db/repos/gentoo"
        write(repo / app / "alpha-1.ebuild",
              lab["EBUILD"] + f'\nIUSE="extra"\nRDEPEND="extra? ( {extra} )"\n')
        run(["/arise", "index"], 0)
        args = ["/arise", "--json", "--pretend", "--newuse", app]

        def snapshot():
            return {str(p): p.read_bytes()
                    for base in ["etc/portage", "var/lib/portage", "var/db/pkg"]
                    for p in (root / base).rglob("*") if p.is_file()}

        original = json.loads(run(args, 0))
        before = snapshot()
        preview = json.loads(run(["/arise", "--json", "explore", app, "--use", "extra"], 0))
        cli = lab["isolated_runner"](root, Path("arise").resolve())
        for runner, status in [(cli, "Dashboard disabled"), (run, "Dashboard enabled")]:
            comparison = json.loads(runner(["/arise", "--json", "explore", app, "--cost", "extra"], 0))
            trial, = comparison["trials"]
            assert trial["delta"]["builds"] == 1 and trial["delta"]["removals"] == 0, trial
            assert trial["preview"]["actions"] == preview["preview"]["actions"], trial
            replay = json.loads(runner(["/arise", "--json", "explore", app, *trial["use_args"]], 0))
            assert replay["preview"]["actions"] == trial["preview"]["actions"], trial
            assert "-1 build" in runner(["/arise", "explore", app, "--use", "extra", "--cost", "extra"], 0)
            for help_args in [["--help"], ["tui", "--help"], ["help", "search"], ["help", "history"],
                              ["explore", "--help"]]:
                help_text = runner(["/arise", *help_args], 0)
                assert status in help_text, (help_args, status, help_text[:500])
                assert ("USE=tui" in help_text) == (runner is cli)
        compare = json.loads(cli(["/arise", "--json", "explore", app, "--use", "extra"], 0))
        assert compare["preview"]["actions"] == preview["preview"]["actions"]
        assert "Preview 2 builds" in cli(["/arise", "explore", app, "--use", "extra", "--plain"], 0)
        for cmd in ["commands", "libraries", "overlays", "alternatives", "use"]:
            assert json.loads(cli(["/arise", "--json", cmd], 0)) == json.loads(run(["/arise", "--json", cmd], 0))
        run(["/arise", "explore", app], 1)  # redirected, no terminal
        run(["/arise", "--json", "explore", app, "--use", "unknown"], 1)
        for view in [["tui"], ["depclean", "--tui"], ["news", "--tui"],
                     ["use", "--tui", "extra"], ["alternatives", "--tui"], ["overlays", "--tui"]]:
            run(["/arise", *view], 2)  # refuse redirected input
        for invalid in [["--json", "tui"], ["clean", "--tui", "--apply"],
                        ["--pretend", "depclean", "--graph", "dot", "--tui"]]:
            run(["/arise", *invalid], 2)
        for fmt, header in [("dot", "digraph plan"), ("mermaid", "flowchart LR")]:
            graph = run(["/arise", "explore", app, "--use", "extra", "--graph", fmt], 0)
            assert graph == cli(["/arise", "explore", app, "--use", "extra", "--graph", fmt], 0)
            assert graph.startswith(header) and graph.count("->") == 1, graph
            assert app + "-1" in graph and extra + "-1" in graph, graph
        explorer = lab["isolated_command"](root, binary) + [
            "--setenv", "TERM", "xterm-256color", "/arise", "--pretend", "explore", app]
        interact(explorer, [(b"EXPLORE  app-misc/alpha", b"b"), (b"+1 build", b" "),
                            (b"-1 build", b"q")])
        assert before == snapshot(), "exploration changed state"
        assert preview["package_use"] == [f"{app}:0 extra"]
        assert preview["baseline"]["actions"] == original["actions"]
        assert len(original["actions"]) == 1

        write(root / "etc/portage/package.use/preview", preview["package_use"][0] + "\n")
        edited = json.loads(run(args, 0))
        assert len(edited["actions"]) == 2
        assert preview["preview"]["actions"] == edited["actions"]
        print("Original and edited actions match fresh previews in the isolated root.")
        check_dashboard(lab, root, binary)
        check_versions(lab, root, binary)


if __name__ == "__main__":
    main()
