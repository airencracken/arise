"""Compare two verified source resume previews across a partial run."""

import argparse
import json
from pathlib import Path


def atom(action):
	return action["cpv"] + ":" + action["slot"] + ("/" + action["subslot"] if action.get("subslot") else "")


def identity(action):
	return "|".join((action["domain"], atom(action), action["slot"], action.get("subslot", ""), action["repository"]))


def actions(plan):
	if (type(plan["schema"]) is not int or plan["schema"] != 1 or plan["operation"] != "install"
			or plan["options"]["resume"] is not True or plan["complete"] is not True
			or plan["resolution"]["verified"] is not True or plan["resolution"]["verification"] != "verified"
			or plan["conflicts"] != [] or plan.get("uninstall", []) != [] or "deferred_updates" in plan
			or plan.get("error") or not isinstance(plan["actions"], list) or not isinstance(plan["targets"], list)):
		raise ValueError("expected a complete, verified resume preview without removals or conflicts")
	seen = set()
	result = {}
	for action in plan["actions"]:
		cpv = action["cpv"]
		if not isinstance(cpv, str) or not cpv or cpv in result or action["domain"] != "ROOT" or action["merge_type"] != "source":
			raise ValueError(f"expected unique ROOT source packages, got {cpv!r}")
		deps = action.get("prerequisites", [])
		if not isinstance(deps, list) or len(set(deps)) != len(deps) or not seen.issuperset(deps):
			raise ValueError(f"invalid or out-of-order prerequisite for {cpv}")
		seen.add(identity(action))
		result[cpv] = action
	if not result or sorted(plan["targets"]) != sorted("=" + atom(a) for a in result.values()):
		raise ValueError("resume targets differ from the exact package selection")
	return result


def compare(before, checkpoint, after):
	original = actions(before)
	pending = actions(after)
	if before["options"] != after["options"]:
		raise ValueError("resume options changed")
	for key in ("jobs", "compiler_jobs", "load_average"):
		if key in checkpoint.get("options", {}) and checkpoint["options"][key] != before["options"].get(key):
			raise ValueError(f"checkpoint changed {key}")
	queue = checkpoint["packages"]
	if not isinstance(queue, list) or [p["cpv"] for p in queue] != list(original):
		raise ValueError("checkpoint differs from original action order")
	done = set()
	todo = []
	for item in queue:
		action = original[item["cpv"]]
		if item["atom"] != atom(action) or type(item["completed"]) is not bool or item.get("finalizing", False) is not False:
			raise ValueError(f"ambiguous checkpoint for {item['cpv']}")
		if item["completed"]:
			if not done.issuperset(action.get("prerequisites", [])):
				raise ValueError(f"unfinished prerequisite for completed {item['cpv']}")
			done.add(identity(action))
		else:
			todo.append("=" + item["atom"])
	if after["targets"] != todo:
		raise ValueError("resume targets differ from the unfinished queue")
	edges = 0
	for cpv, current in pending.items():
		expected = original[cpv].copy()
		deps = [dep for dep in expected.pop("prerequisites", []) if dep not in done]
		if deps:
			expected["prerequisites"] = deps
		if current != expected:
			fields = sorted(k for k in current.keys() | expected.keys() if k not in current or k not in expected or current[k] != expected[k])
			raise ValueError(f"changed action for {cpv}: {', '.join(fields)}")
		edges += len(deps)
	return len(done), len(todo), edges


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	for name in ("before", "checkpoint", "after"):
		parser.add_argument(name, type=Path)
	args = parser.parse_args()
	try:
		done, todo, edges = compare(*(json.loads(p.read_text()) for p in (args.before, args.checkpoint, args.after)))
	except (KeyError, TypeError, ValueError, OSError) as error:
		parser.error(str(error))
	print(f"Resume checked ({done} complete, {todo} pending, {edges} remaining prerequisites)")


if __name__ == "__main__":
	main()
