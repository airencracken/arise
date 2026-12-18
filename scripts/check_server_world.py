"""Classify a complete server @world preview without changing the plan or host."""

import argparse
import json
from pathlib import Path
import re

# Route a whole workload to the long run. Never filter the solver's actions.
LARGE_BUILDS = {
	"sys-devel/gcc", "llvm-core/llvm", "llvm-core/clang", "llvm-core/lld",
	"sys-devel/llvm", "sys-devel/clang", "dev-lang/rust", "dev-build/cmake",
	"www-client/firefox", "www-client/chromium", "www-client/ungoogled-chromium",
	"dev-qt/qtwebengine", "net-libs/webkit-gtk", "app-office/libreoffice",
}


def check(plan, *, after=False):
	if (not isinstance(plan, dict) or type(plan.get("schema")) is not int or plan["schema"] != 1
			or plan.get("operation") != "update" or plan.get("targets") != ["@world"]):
		raise ValueError("expected a schema 1 @world update")
	options = plan.get("options")
	if (not isinstance(options, dict)
			or not all(options.get(k) is True for k in ("update", "deep", "newuse", "complete_graph"))
			or not all(options.get(k) is False for k in ("no_deps", "only_deps", "empty_tree"))):
		raise ValueError("expected a complete deep newuse update")
	resolution = plan.get("resolution")
	if (plan.get("complete") is not True or not isinstance(resolution, dict)
			or resolution.get("verified") is not True or resolution.get("verification") != "verified"):
		raise ValueError("world plan did not verify")
	if (plan.get("conflicts") != [] or plan.get("uninstall", []) != []
			or plan.get("deferred_updates", []) != [] or plan.get("error")):
		raise ValueError("review conflicts, removals, or deferred updates separately")
	actions = plan.get("actions")
	if not isinstance(actions, list):
		raise ValueError("missing action list")
	if after:
		if actions:
			raise ValueError(f"world still has {len(actions)} actions")
		return
	service = False
	for action in actions:
		if not isinstance(action, dict) or action.get("merge_type") != "source" or not isinstance(action.get("cpv"), str):
			raise ValueError("expected versioned source actions")
		match = re.fullmatch(r"([\w+.-]+/[\w+.-]+)-[0-9][\w.]*([_-]r[0-9]+)?", action["cpv"])
		if not match:
			raise ValueError(f"invalid package version {action['cpv']!r}")
		cp = match[1]
		if cp in LARGE_BUILDS:
			raise ValueError(f"route the entire plan to the long run because it builds {cp}")
		service |= cp == "www-servers/lighttpd"
	if not service:
		raise ValueError("expected a Lighttpd build in the initial world update")


def compare(plan, reference):
	check(plan)
	check(reference)
	if any(plan[k] != reference[k] for k in ("options", "actions")):
		raise ValueError("world options or actions differ from the reference")


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("plan", type=Path)
	mode = parser.add_mutually_exclusive_group()
	mode.add_argument("--after", action="store_true", help="require an empty post-reboot plan")
	mode.add_argument("--reference", type=Path, help="compare options and ordered actions with a previous preview")
	args = parser.parse_args()
	try:
		plan = json.loads(args.plan.read_text())
		if args.reference:
			compare(plan, json.loads(args.reference.read_text()))
		else:
			check(plan, after=args.after)
	except (ValueError, OSError) as error:
		parser.error(str(error))
	print(f"Server world check passed ({len(plan['actions'])} actions)")


if __name__ == "__main__":
	main()
