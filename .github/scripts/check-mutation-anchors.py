"""Check cloud negative-test anchors without executing Go or writing source."""
import ast
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ("check-routing-rule-guards.py", "check-listener-guards.py")


def load_cases(source, filename):
    # The routing script runs its Go loop at module scope. Never import it:
    # keep only helper definitions and CASES, not its loop, paths or main call.
    tree = ast.parse(source, filename=filename)
    nodes = [node for node in tree.body if isinstance(node, ast.FunctionDef) or
             isinstance(node, ast.Assign) and any(isinstance(target, ast.Name) and
             target.id == "CASES" for target in node.targets)]
    scope = {"re": re, "Path": Path}
    exec(compile(ast.Module(body=nodes, type_ignores=[]), filename, "exec"), scope)
    return scope["CASES"]


def check_anchor(name, relative, text, mutate):
    try:
        changed = mutate(text)
        if not isinstance(changed, str) or changed == text:
            raise AssertionError("mutation leaves the source unchanged")
    except AssertionError as error:
        raise AssertionError(f"{name}: {relative}: {error}") from error


def main():
    count = 0
    for script in SCRIPTS:
        path = ROOT / ".github" / "scripts" / script
        for case in load_cases(path.read_text(encoding="utf-8"), str(path)):
            name = case[0]
            mutations = case[1] if isinstance(case[1], dict) else {case[1]: case[2]}
            for relative, mutate in mutations.items():
                target = ROOT / relative
                original = target.read_bytes()
                check_anchor(name, relative, original.decode("utf-8"), mutate)
                if target.read_bytes() != original:
                    raise AssertionError(f"{name}: source changed during the anchor check")
            count += 1
    print(f"{count} cloud negative-test anchors match; no Go command or source write executed.")


if __name__ == "__main__":
    main()
