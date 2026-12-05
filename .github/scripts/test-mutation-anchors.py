"""No-backend regressions for the read-only cloud mutation preflight."""
import importlib.util
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True

spec = importlib.util.spec_from_file_location("anchors", Path(__file__).with_name("check-mutation-anchors.py"))
anchors = importlib.util.module_from_spec(spec)
spec.loader.exec_module(anchors)


class AnchorChecks(unittest.TestCase):
    def test_module_loop_and_main_are_never_run(self):
        source = """
def replace(s):
    return s.replace('before', 'after')
CASES = [('case', {'file': replace}, 'test', 'failure')]
ROOT = 1 / 0
for case in CASES:
    raise AssertionError('would run Go')
def main():
    raise AssertionError('would run Go')
main()
"""
        cases = anchors.load_cases(source, "guard.py")
        self.assertEqual(len(cases), 1)
        anchors.check_anchor("case", "file", "before", cases[0][1]["file"])

    def test_missing_anchor_names_the_guard_and_file(self):
        def mutate(_):
            raise AssertionError("expected one occurrence, found 0")
        with self.assertRaisesRegex(AssertionError, "rollback: lan.go: expected one occurrence, found 0"):
            anchors.check_anchor("rollback", "lan.go", "", mutate)

    def test_noop_is_not_an_anchor(self):
        with self.assertRaisesRegex(AssertionError, "source unchanged"):
            anchors.check_anchor("noop", "file", "same", lambda s: s)

    def test_same_port_guard_does_not_depend_on_indentation(self):
        path = Path(__file__).with_name("check-listener-guards.py")
        cases = anchors.load_cases(path.read_text(encoding="utf-8"), str(path))
        rollback = next(case[2] for case in cases if case[0] == "same-port-rollback")
        for tabs in ("\t", "\t\t"):
            text = tabs + "if ln, _ = s.listenOnceFreed(was); ln == nil {"
            anchors.check_anchor("rollback", "lan.go", text, rollback)


if __name__ == "__main__":
    unittest.main()
