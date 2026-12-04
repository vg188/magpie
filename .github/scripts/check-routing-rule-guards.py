"""Prove each opt-in routing/retry guard with a real behavioral FAIL in cloud CI.

Every mutation is restored byte-for-byte before the next test or full suite.
This script is intentionally not run locally: its Go invocations compile tests.
"""
from pathlib import Path
import os
import re
import subprocess

ROOT = Path(__file__).resolve().parents[2]
LOGS = Path(os.environ.get("RUNNER_TEMP", ROOT / ".tmp")) / "routing-negative-logs"
LOGS.mkdir(parents=True, exist_ok=True)


def replace(text, before, after, count=1):
    actual = text.count(before)
    if actual != count:
        raise AssertionError(f"mutation expected {count} occurrences, found {actual}: {before}")
    return text.replace(before, after)


def no_candidate_limit(text):
    return replace(text, "if hit != nil && hit.Only {", "if false {")


def no_rule_limit(text):
    text = no_candidate_limit(text)
    return replace(text, "if hit.Only {", "if false {", 2)


PACKAGES = {"rule-line-roundtrip": "./internal/provider", "rule-mode-registry": "./internal/provider"}

CASES = [
    ("non-stream-read-error", {
        "internal/gateway/gateway.go": lambda s: replace(s,
            'if !sse && p.CustomErrors() && res.StatusCode < 400 && rerr != nil && rerr != io.EOF && r.Context().Err() == nil {',
            'if false && !sse && p.CustomErrors() && res.StatusCode < 400 && rerr != nil && rerr != io.EOF && r.Context().Err() == nil {'),
    }, "^TestCustomRetryRuleModeNonStreamHTTP200Disconnect$", "rule mode did not retry a disconnected non-stream 200 in place"),
    ("non-stream-transport-before-settle", {
        "internal/gateway/gateway.go": lambda s: replace(s,
            'if custom && hw.whole && !hw.passing && !hw.ended && hw.failure == 0 && hw.status < 400 && call.Error != "" && r.Context().Err() == nil {',
            'if false && custom && hw.whole && !hw.passing && !hw.ended && hw.failure == 0 && hw.status < 400 && call.Error != "" && r.Context().Err() == nil {'),
    }, "^TestCustomRetryRuleModeNonStreamHTTP200Disconnect$", "rule mode did not retry a disconnected non-stream 200 in place"),
    ("rule-mode-registry", {
        "internal/provider/routing.go": lambda s: replace(s, "SmallFirst, Manual, RuleMode:", "SmallFirst, Manual:"),
    }, "^TestCustomRetryRuleModeGroupValidation$", "rule mode validation lost its mode or unmatched destination"),
    ("rule-mode-selection", {
        "internal/gateway/rules.go": lambda s: replace(s,
            "hit.Only, hit.Mode = true, provider.RuleMode", "hit.Only, hit.Mode = false, provider.RuleMode"),
    }, "^TestCustomRetryRuleModeNeverFallsBack$", "rule mode escaped its selected destination"),
    ("rule-mode-unmatched", {
        "internal/gateway/rules.go": lambda s: replace(s,
            "hit.Use, hit.Default = g.Pick, true", "hit.Default = true"),
    }, "^TestCustomRetryRuleModeUnmatchedProtocols$", "rule mode lost its explicit unmatched destination"),
    ("rule-mode-empty", {
        "internal/provider/group.go": lambda s: replace(s,
            "return g.Routing == RuleMode || slices.ContainsFunc", "return slices.ContainsFunc"),
    }, "^TestCustomRetryRuleModeRejectsUnmatched$", "rule mode did not reject an unmatched request"),
    ("rule-mode-tool-round", {
        "internal/gateway/rules.go": lambda s: replace(s,
            "had, within = false, false", "had = false"),
    }, "^TestCustomRetryRuleModeRematchesToolRound$", "rule mode reused a within-turn decision"),
    ("rule-mode-provider-budgets", {
        "internal/gateway/gateway.go": lambda s: replace(s,
            "if patienceSpared(r) || ruleMode {", "if patienceSpared(r) || ruleMode && false {"),
    }, "^TestCustomRetryRuleModeDoesNotRestartProviderPolicy$", "rule mode restarted the exhausted provider policy"),
    ("rule-mode-key-routing", {
        "internal/gateway/key_routing.go": lambda s: replace(s,
            " || g.Routing == provider.RuleMode:", ":"),
    }, "^TestCustomRetryRuleModeKeepsGatewayKeyRoutingOut$", "gateway key routing overrode rule mode"),
    ("rule-mode-unary-compaction", {
        "internal/gateway/gateway.go": lambda s: replace(s,
            "req.compact = unaryCompact(r) || compactionTriggerIn(body)", "req.compact = false"),
    }, "^TestCustomRetryRuleModeUnaryCompaction$", "rule mode did not match unary compaction"),
    ("rule-line-roundtrip", {
        "internal/provider/ruleparse.go": lambda s: replace(s, "if r.Only {", "if false {"),
    }, "^TestCustomRetryExclusiveRuleLineRoundTrip$", "exclusive rule changed during text round trip"),
    ("exclusive-candidates", {
        "internal/gateway/gateway.go": no_candidate_limit,
        "internal/gateway/rules.go": no_rule_limit,
    }, "^TestCustomRetryExclusiveRuleNeverFallsBack$", "exclusive rule escaped to another member"),
    ("exclusive-optimizations", {
        "internal/gateway/rule_only.go": lambda s: replace(s,
            "return g.Routing == provider.RuleMode || n > 0 && n <= len(g.Rules) && g.Rules[n-1].Only", "return false"),
    }, "^TestCustomRetryExclusive(CompactionRejectsCacheSubstitution|EasyTurnRejectsCacheSubstitution|OutgrownAndAutomaticSteps)$",
        "cache optimization escaped exclusive compaction"),
    ("continuous-budgets", {
        "internal/gateway/retry_policy.go": lambda s: replace(s,
            "p.RetryPolicy.UntilCanceled", "false", 2),
    }, "^TestCustomRetryUntilCancellationIgnoresBudgets$", "continuing retry exhausted a dormant budget"),
    ("http200-disconnect", {
        # The held writer can already translate a severed 200 stream into a
        # 502. Remove its policy path using the original HTTP status, not only
        # the call.Error condition, which is redundant for that stream shape.
        "internal/gateway/gateway.go": lambda s: replace(s,
            "if custom && !hw.passing && !hw.ended && (",
            'if custom && !(hw.status == http.StatusOK && call.Error != "") && !hw.passing && !hw.ended && ('),
    }, "^TestCustomRetryHTTP200ConnectionLossBeforeContent$", "HTTP 200 transport failure did not retry in place"),
    ("late-stream-rest", {
        "internal/gateway/gateway.go": lambda s: replace(s,
            "} else if !(custom && c.p.RetryPolicy != nil && c.p.RetryPolicy.UntilCanceled) && lateRests(call.Error) {",
            "} else if lateRests(call.Error) {"),
    }, "^TestCustomRetryExclusiveLateStreamReturnsToSameMember$", "custom late failure created an automatic rest"),
    ("independent-rule-and-retry-modes", {
        "internal/gateway/gateway.go": lambda s: replace(s,
            "} else if !(custom && c.p.RetryPolicy != nil && c.p.RetryPolicy.UntilCanceled) && lateRests(call.Error) {",
            "} else if !(custom && (ruleOnly || c.p.RetryPolicy != nil && c.p.RetryPolicy.UntilCanceled)) && lateRests(call.Error) {"),
    }, "^TestCustomRetryExclusiveFiniteLateFailureKeepsAllowedFallbacks$", "exclusive allow-list changed the finite retry policy's rest"),
    ("quiet-timeout", {
        "internal/gateway/gateway.go": lambda s: replace(s,
            'if hw.stuck != "" && (!custom || hw.passing || hw.ended) {', 'if hw.stuck != "" {'),
    }, "^TestCustomRetryUntilCancellationRetriesQuietTimeoutBeforeContent$", "quiet timeout bypassed the user's retry rule"),
    ("quiet-timeout-forwarding", {
        "internal/gateway/retry_policy.go": lambda s: replace(s,
            'if h.slow || h.stuck != "" {', 'if h.slow {'),
    }, "^TestCustomRetryQuietTimeoutForwarding$", "quiet timeout released an unfinished successful stream"),
    ("bounded-trace", {
        "internal/gateway/retry_policy.go": lambda s: replace(s,
            "if untilCanceled && len(r.Tries) >= customRetryTraceLimit {", "if false {"),
    }, "^TestCustomRetryUntilCancellationBoundsHistory$", "continuing retry history is unbounded or lost usage"),
]

for name, mutations, pattern, expected in CASES:
    originals = {relative: (ROOT / relative).read_bytes() for relative in mutations}
    try:
        for relative, mutate in mutations.items():
            (ROOT / relative).write_text(mutate(originals[relative].decode("utf-8")), encoding="utf-8")
        result = subprocess.run(
            ["go", "test", "-p", "2", "-tags", "nogui", "-count=1", "-timeout", "5m",
             PACKAGES.get(name, "./internal/gateway"), "-run", pattern],
            cwd=ROOT, text=True, encoding="utf-8", errors="replace",
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=360,
        )
        (LOGS / f"{name}.log").write_text(result.stdout, encoding="utf-8")
        print(f"--- {name}: expected behavioral failure ---", flush=True)
        print(result.stdout, flush=True)
        if result.returncode == 0 or not re.search(r"FAIL: TestCustomRetry", result.stdout) or expected not in result.stdout:
            raise AssertionError(f"{name}: mutation did not produce the required behavioral FAIL")
    finally:
        for relative, content in originals.items():
            (ROOT / relative).write_bytes(content)
            if (ROOT / relative).read_bytes() != content:
                raise AssertionError(f"failed to restore {relative}")

print("All configurable routing/retry regressions caught their removed behavior.", flush=True)
