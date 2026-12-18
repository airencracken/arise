import unittest

from check_server_world import check, compare


def plan(*packages):
	return {
		"schema": 1, "targets": ["@world"], "operation": "update", "complete": True,
		"resolution": {"verified": True, "verification": "verified"}, "conflicts": [],
		"options": dict(update=True, deep=True, newuse=True, complete_graph=True,
			no_deps=False, only_deps=False, empty_tree=False),
		"actions": [{"cpv": p, "merge_type": "source"} for p in packages],
	}


class ServerWorld(unittest.TestCase):
	service = "www-servers/lighttpd-1.4.85-r1"

	def test_full_plan_or_empty_recheck(self):
		check(plan("llvm-core/clang-common-23", self.service))
		check(plan(), after=True)
		with self.assertRaises(ValueError):
			check(plan(self.service), after=True)
		with self.assertRaises(ValueError):
			check(plan())

	def test_route_large_plans_intact(self):
		for cpv in ("www-client/firefox-153.9.0", "sys-devel/gcc-15.3.0-r1", "llvm-core/clang-23.1.6", "llvm-core/llvm-23.1.6"):
			p = plan(self.service, cpv)
			with self.subTest(cpv=cpv), self.assertRaisesRegex(ValueError, "long run"):
				check(p)
			self.assertEqual(p, plan(self.service, cpv))

	def test_reference_compares_order_and_build_options(self):
		ref = plan("app-crypt/libb2-1", self.service)
		compare(ref | {"state_sha256": "local"}, ref)
		with self.assertRaisesRegex(ValueError, "differ"):
			compare(ref | {"actions": ref["actions"][::-1]}, ref)
		with self.assertRaisesRegex(ValueError, "differ"):
			compare(ref | {"options": ref["options"] | {"jobs": 4}}, ref)
		with self.assertRaisesRegex(ValueError, "verify"):
			compare(ref, ref | {"complete": False})

	def test_no_partial_or_unverified_results(self):
		for change in (dict(complete=False), dict(resolution={}), dict(actions=None),
				dict(schema=True), dict(uninstall=False), dict(deferred_updates=""),
				dict(uninstall=[{}]), dict(deferred_updates={"packages": ["cat/a"]}),
				dict(options={"update": True}), dict(conflicts=["blocked"]), dict(targets=["cat/a"])):
			with self.subTest(change=change), self.assertRaises(ValueError):
				check(plan(self.service) | change)


if __name__ == "__main__":
	unittest.main()
