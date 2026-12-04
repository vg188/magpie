package provider

import (
	"slices"
	"testing"
)

func TestCustomRetryExclusiveRuleParseAndValidation(t *testing.T) {
	g := Group{Members: []string{"a/m", "b/m"}}
	for _, word := range []string{"only", "only=on", "only=true", "only=yes"} {
		r, _, _, err := ParseRule(g, []string{"use=a/m", word, "when=tokens >= 0"})
		if err != nil || !r.Only {
			t.Fatalf("exclusive rule %s: %+v %v", word, r, err)
		}
		if _, err := cleanRules([]Rule{r}, g.Members); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := ParseRule(g, []string{"use=a/m", "only=maybe", "when=tokens >= 0"}); err == nil {
		t.Fatal("unknown exclusive setting was silently accepted")
	}
	if _, err := cleanRules([]Rule{{Use: "a/m", Only: true, Pause: true, Agents: []string{"codex"}}}, g.Members); err == nil {
		t.Fatal("a pause accepted a candidate-selection flag")
	}
}

func TestCustomRetryUntilCancellationMinimumDelay(t *testing.T) {
	p := DefaultRetryPolicy()
	p.UntilCanceled = true
	p.Rules[0].DelayMS = 0
	if err := p.Validate(); err == nil {
		t.Fatal("continuing retries accepted a zero-delay loop")
	}
	p.Rules[0].DelayMS = 100
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.Rules[0].DelayMS = 0
	p.UntilCanceled = false
	if err := p.Validate(); err != nil {
		t.Fatalf("legacy bounded retries stopped accepting zero-delay fixtures: %v", err)
	}
}

func TestCustomRetryUntilCancellationKeepsDisabledRules(t *testing.T) {
	p := DefaultRetryPolicy()
	p.UntilCanceled = true
	p.Rules[0].Enabled, p.Rules[0].DelayMS = false, 0
	if err := p.Validate(); err != nil {
		t.Fatalf("dormant zero-delay rule blocked continuous retries: %v", err)
	}
	p.Rules[0].Enabled = true
	if err := p.Validate(); err == nil {
		t.Fatal("enabled continuous rule accepted a zero-delay loop")
	}
}

func TestCustomRetryExclusiveRuleLineRoundTrip(t *testing.T) {
	g := Group{Members: []string{"a/m", "b/m"}}
	for _, only := range []bool{false, true} {
		r := Rule{Use: "a/m", More: []string{"b/m"}, Only: only, Where: []Cond{{Field: "tokens", Op: "gte", Value: "0"}}}
		line := r.Line()
		back, _, _, err := ParseRule(g, RuleWords(line))
		if err != nil || back.Only != only || !slices.Equal(back.Uses(), r.Uses()) || !slices.Equal(back.Where, r.Where) {
			t.Fatalf("exclusive rule changed during text round trip: line %q, rule %+v, error %v", line, back, err)
		}
		if slices.Contains(RuleWords(line), "only") != only {
			t.Fatalf("exclusive flag appeared outside its opted-in rule: %q", line)
		}
	}
}
