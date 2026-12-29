"""Compare an in-memory USE edit with two fresh pretend runs in a disposable root."""

import json
from pathlib import Path
import runpy
import tempfile


def main():
    lab = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
    app, extra = lab["ATOMS"][:2]
    write = lab["write"]
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        lab["prepare"](root)
        run = lab["isolated_runner"](root, Path("arise-tui").resolve())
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
        run(["/arise", "explore", app], 1)  # redirected, no terminal
        run(["/arise", "--json", "explore", app, "--use", "unknown"], 1)
        for view in [["tui"], ["depclean", "--tui"], ["news", "--tui"],
                     ["use", "--tui", "extra"], ["alternatives", "--tui"]]:
            run(["/arise", *view], 2)  # refuse redirected input
        for invalid in [["--json", "tui"], ["clean", "--tui", "--apply"],
                        ["--pretend", "depclean", "--graph", "dot", "--tui"]]:
            run(["/arise", *invalid], 2)
        for fmt, header in [("dot", "digraph plan"), ("mermaid", "flowchart LR")]:
            graph = run(["/arise", "explore", app, "--use", "extra", "--graph", fmt], 0)
            assert graph.startswith(header) and graph.count("->") == 1, graph
            assert app + "-1" in graph and extra + "-1" in graph, graph
        assert before == snapshot(), "exploration changed state"
        assert preview["package_use"] == [f"{app}:0 extra"]
        assert preview["baseline"]["actions"] == original["actions"]
        assert len(original["actions"]) == 1

        write(root / "etc/portage/package.use/preview", preview["package_use"][0] + "\n")
        edited = json.loads(run(args, 0))
        assert len(edited["actions"]) == 2
        assert preview["preview"]["actions"] == edited["actions"]
        print("Original and edited actions match fresh previews in the isolated root.")


if __name__ == "__main__":
    main()
