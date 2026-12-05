"""Prove the imported listener regressions fail without their fixes in cloud CI.

Every mutation is restored byte-for-byte before the full suite. Do not run this
script locally: its Go invocations compile tests.
"""
from pathlib import Path
import os
import re
import subprocess

ROOT = Path(__file__).resolve().parents[2]
LOGS = Path(os.environ.get("RUNNER_TEMP", ROOT / ".tmp")) / "listener-negative-logs"


def replace(text, before, after):
    actual = text.count(before)
    if actual != 1:
        raise AssertionError(f"mutation expected one occurrence, found {actual}: {before}")
    return text.replace(before, after)


def wait_before_looking(text):
    look = "\t\tfailed = s.moveToSavedAddr(failed)\n"
    text = replace(text, look, "")
    return replace(text, "\t\tcase <-written:\n\t\t}\n", "\t\tcase <-written:\n\t\t}\n" + look)


CASES = [
    ("watch-startup", "internal/filememo/watch.go",
     lambda s: replace(s, "\twake()\n\twatching.Store(true)", "\twatching.Store(true)"),
     "./internal/filememo", "TestWatchWakesTheLoopsAsItBegins",
     "a loop waiting as the watch began wasn't woken"),
    ("listener-startup", "internal/gateway/follow_listen.go", wait_before_looking,
     "./internal/gateway", "TestFollowSavedAddrLooksBeforeItWaits",
     "sharing turned off before the loop started: still listening"),
    ("same-port-move", "internal/gateway/lan.go",
     lambda s: replace(s, "s.listenOnceFreed(to)", "s.listen(to)"),
     "./internal/gateway", "TestRelistenMovesPastACopyOfItsSocket",
     "moved with a copy of the socket held until the first bind"),
    ("same-port-rollback", "internal/gateway/lan.go",
     lambda s: replace(s, "s.listenOnceFreed(was)", "s.listen(was)"),
     "./internal/gateway", "TestRelistenThatCantMoveStaysWhereItWas",
     "a move that couldn't be made left nothing answering at port"),
    ("sharing-off-never-rolls-back", "internal/gateway/lan.go",
     lambda s: replace(s, "stay := !wider(was, to)", "stay := true"),
     "./internal/gateway", "TestSharingOffNeverStaysShared",
     "sharing off, 127.0.0.1 refused:"),
]


def main():
    LOGS.mkdir(parents=True, exist_ok=True)
    for name, relative, mutate, package, test, expected in CASES:
        path = ROOT / relative
        original = path.read_bytes()
        try:
            path.write_text(mutate(original.decode("utf-8")), encoding="utf-8", newline="\n")
            result = subprocess.run(
                ["go", "test", "-p", "2", "-tags", "nogui", "-count=1", "-timeout", "5m",
                 package, "-run", f"^{test}$"],
                cwd=ROOT, text=True, encoding="utf-8", errors="replace",
                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=360,
            )
            (LOGS / f"{name}.log").write_text(result.stdout, encoding="utf-8")
            print(f"--- {name}: expected behavioral failure ---", flush=True)
            print(result.stdout, flush=True)
            if result.returncode == 0 or not re.search(rf"FAIL: {re.escape(test)}", result.stdout) or expected not in result.stdout:
                raise AssertionError(f"{name}: mutation did not produce the required behavioral FAIL")
        finally:
            path.write_bytes(original)
            if path.read_bytes() != original:
                raise AssertionError(f"failed to restore {relative}")
    print("All listener regressions caught their removed behavior.", flush=True)


if __name__ == "__main__":
    main()
