import copy
import unittest

from check_resume_plan import compare


def fixture():
	def package(name, deps=()):
		row = dict(cpv="app-misc/" + name + "-1", domain="ROOT", slot="0", repository="gentoo",
		           merge_type="source", use_enabled=["ssl"], action="update")
		if deps:
			row["prerequisites"] = ["ROOT|app-misc/" + d + "-1:0|0||gentoo" for d in deps]
		return row

	before = dict(schema=1, operation="install", options=dict(resume=True, jobs=2), complete=True,
	              resolution=dict(verified=True, verification="verified"), conflicts=[],
	              actions=[package("a"), package("b"), package("c", ["a"]), package("d", ["b", "c"])])
	items = [dict(cpv=a["cpv"], atom=a["cpv"] + ":0", completed=i == 0) for i, a in enumerate(before["actions"])]
	before["targets"] = ["=" + item["atom"] for item in items]
	after = copy.deepcopy(before)
	after["targets"] = before["targets"][1:]
	after["actions"] = [package("c"), package("b"), package("d", ["b", "c"])]
	return before, dict(packages=items, options=dict(jobs=2)), after


class ResumePlanTests(unittest.TestCase):
	def test_independent_reordering_preserves_every_pending_edge(self):
		data = fixture()
		saved = copy.deepcopy(data)
		self.assertEqual(compare(*data), (1, 3, 2))
		self.assertEqual(data, saved)

	def test_rejects_plan_drift(self):
		for case in ("missing", "duplicate", "use", "slot", "repository", "options", "unverified",
		             "remove", "inverted", "lost edge", "extra edge", "wrong order", "unresolved"):
			with self.subTest(case=case):
				before, checkpoint, after = fixture()
				actions = after["actions"]
				if case == "missing":
					actions.pop()
					after["targets"].pop()
				elif case == "duplicate":
					actions.append(actions[-1])
				elif case == "use":
					actions[0]["use_enabled"] = []
				elif case in ("slot", "repository"):
					actions[0][case] = "changed"
				elif case == "options":
					after["options"]["jobs"] = 4
				elif case == "unverified":
					after["resolution"]["verified"] = False
				elif case == "remove":
					after["uninstall"] = [actions[0]]
				elif case == "inverted":
					actions.reverse()
				elif case == "lost edge":
					actions[-1]["prerequisites"].pop()
				elif case == "extra edge":
					actions[1]["prerequisites"] = [actions[-1]["prerequisites"][1]]
				elif case == "wrong order":
					after["targets"].reverse()
				elif case == "unresolved":
					actions[-1]["prerequisites"][0] = "ROOT|app-misc/b-1:0|0||overlay"
				with self.assertRaises(ValueError):
					compare(before, checkpoint, after)

	def test_rejects_checkpoint_option_drift(self):
		before, checkpoint, after = fixture()
		checkpoint["options"]["jobs"] = 3
		with self.assertRaisesRegex(ValueError, "checkpoint changed jobs"):
			compare(before, checkpoint, after)

	def test_completed_package_cannot_depend_on_pending_work(self):
		before, checkpoint, after = fixture()
		checkpoint["packages"][3]["completed"] = True
		with self.assertRaisesRegex(ValueError, "unfinished prerequisite"):
			compare(before, checkpoint, after)

	def test_refuses_ambiguous_checkpoint(self):
		for change in ({"finalizing": True}, {"finalizing": None}, {"completed": "false"},
		               {"atom": "app-misc/b-1:1"}, {"cpv": "app-misc/c-1"}):
			with self.subTest(change=change):
				before, checkpoint, after = fixture()
				checkpoint["packages"][1].update(change)
				with self.assertRaises(ValueError):
					compare(before, checkpoint, after)


if __name__ == "__main__":
	unittest.main()
