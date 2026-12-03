package provider

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestCustomRetryPolicyValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		bad  func(*RetryPolicy)
	}{
		{"unmatched", func(p *RetryPolicy) { p.Unmatched = "loop" }},
		{"total retries", func(p *RetryPolicy) { p.MaxRetries = 21 }},
		{"time budget", func(p *RetryPolicy) { p.MaxElapsedMS = 0 }},
		{"status", func(p *RetryPolicy) { p.Rules[0].Statuses = []int{200} }},
		{"empty code", func(p *RetryPolicy) { p.Rules[0].Codes = []string{" "} }},
		{"bad regex", func(p *RetryPolicy) { p.Rules[0].ContentMatch, p.Rules[0].Content = "regex", "(" }},
		{"RE2 only", func(p *RetryPolicy) { p.Rules[0].ContentMatch, p.Rules[0].Content = "regex", "(?=busy)" }},
		{"content match", func(p *RetryPolicy) { p.Rules[0].ContentMatch = "script" }},
		{"action", func(p *RetryPolicy) { p.Rules[0].Action = "execute" }},
		{"exhaustion", func(p *RetryPolicy) { p.Rules[0].Exhausted = "retry" }},
		{"retry count", func(p *RetryPolicy) { p.Rules[0].Retries = -1 }},
		{"delay cap", func(p *RetryPolicy) { p.Rules[0].MaxDelayMS = 1 }},
		{"backoff", func(p *RetryPolicy) { p.Rules[0].Backoff = "forever" }},
		{"factor", func(p *RetryPolicy) { p.Rules[0].Multiplier = math.Inf(1) }},
		{"jitter", func(p *RetryPolicy) { p.Rules[0].Jitter = math.NaN() }},
		{"forward status", func(p *RetryPolicy) { p.Rules[0].Response = &RetryResponse{Status: 200} }},
		{"message length", func(p *RetryPolicy) { p.Rules[0].Response = &RetryResponse{Message: strings.Repeat("x", 8193)} }},
		{"rule count", func(p *RetryPolicy) { p.Rules = make([]RetryRule, 33) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultRetryPolicy()
			tc.bad(p)
			if err := p.Validate(); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
	if err := DefaultRetryPolicy().Validate(); err != nil {
		t.Fatal(err)
	}
	var missing *RetryPolicy
	if _, err := NewRetryMatcher(missing); err == nil {
		t.Fatal("missing policy accepted")
	}
}

func TestCustomRetryPolicyFirstMatch(t *testing.T) {
	p := DefaultRetryPolicy()
	first := p.Rules[0]
	first.Statuses, first.Codes, first.Content = []int{429, 503}, []string{"1302", "rate_limit"}, "BUSY"
	first.ContentMatch = "contains"
	second := first
	second.Statuses, second.Codes, second.Content = nil, nil, ""
	p.Rules = []RetryRule{first, second}
	matcher, err := NewRetryMatcher(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status int
		codes  []string
		text   string
		want   int
	}{
		{429, []string{"1302"}, "server is busy", 0},
		{503, []string{"rate_limit"}, "busy", 0},
		{401, []string{"1302"}, "busy", 1},
		{429, []string{"other"}, "busy", 1},
		{429, []string{"1302"}, "not now", 1},
	} {
		if got := matcher.Match(tc.status, tc.codes, tc.text, "{}"); got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
	p.Rules[0].Enabled = false
	if got := matcher.Match(429, []string{"1302"}, "busy", "{}"); got != 1 {
		t.Fatalf("disabled rule matched: %d", got)
	}
	for _, how := range []string{"exact", "regex"} {
		p.Rules[0] = first
		p.Rules[0].ContentMatch = how
		p.Rules[0].Content = "busy"
		if how == "regex" {
			p.Rules[0].Content = "^busy$"
		}
		m, err := NewRetryMatcher(p)
		if err != nil {
			t.Fatal(err)
		}
		if m.Match(429, []string{"1302"}, "BUSY", "{}") != 0 || m.Match(429, []string{"1302"}, "busy now", "{}") != 1 {
			t.Fatalf("%s match did not honor exactness/case folding", how)
		}
		p.Rules[0].CaseSensitive = true
		m, _ = NewRetryMatcher(p)
		if m.Match(429, []string{"1302"}, "BUSY", "{}") != 1 {
			t.Fatalf("%s ignored case sensitivity", how)
		}
	}
}

func TestCustomRetryPolicyDelays(t *testing.T) {
	r := DefaultRetryPolicy().Rules[0]
	r.DelayMS, r.MaxDelayMS, r.Multiplier = 100, 500, 2
	for _, tc := range []struct {
		strategy string
		want     []time.Duration
	}{
		{"fixed", []time.Duration{100, 100, 100, 100}},
		{"linear", []time.Duration{100, 200, 300, 400}},
		{"exponential", []time.Duration{100, 200, 400, 500}},
	} {
		r.Backoff = tc.strategy
		for n, want := range tc.want {
			if got := r.Delay(n); got != want*time.Millisecond {
				t.Errorf("%s retry %d: %v, want %vms", tc.strategy, n, got, want)
			}
		}
	}
	if got := r.Delay(20); got != 500*time.Millisecond {
		t.Fatalf("large exponent was not capped: %v", got)
	}
}

func TestCustomRetryPolicyCloneAndOptIn(t *testing.T) {
	p := Provider{ID: "retry-relay", Chat: "https://example.invalid/v1", RetryPolicy: DefaultRetryPolicy()}
	p.RetryPolicy.Rules[0].Codes = []string{"1302"}
	p.RetryPolicy.Rules[0].Response = &RetryResponse{Message: "original"}
	if p.ControlsErrors() {
		t.Fatal("a dormant policy enabled itself")
	}
	copy := p.clone()
	copy.RetryPolicy.Rules[0].Statuses[0] = 503
	copy.RetryPolicy.Rules[0].Codes[0] = "other"
	copy.RetryPolicy.Rules[0].Response.Message = "changed"
	if p.RetryPolicy.Rules[0].Statuses[0] != 429 || p.RetryPolicy.Rules[0].Codes[0] != "1302" || p.RetryPolicy.Rules[0].Response.Message != "original" {
		t.Fatal("policy data shared across provider clones")
	}
	p.ErrorMode, p.PassErrors = "custom", true
	if p.PassesErrors() || !p.ControlsErrors() {
		t.Fatal("custom mode must own errors without being legacy pass-through")
	}
	p.Account = &Account{}
	if p.CustomErrors() || p.ControlsErrors() {
		t.Fatal("subscription adopted API-key error policy")
	}
}

func TestCustomRetryPolicyPersistence(t *testing.T) {
	isolate(t)
	p := Provider{ID: "retry-relay", Name: "Retry relay", Key: "k", Chat: "https://example.invalid/v1", Models: []string{"m"}, ErrorMode: "custom", RetryPolicy: DefaultRetryPolicy()}
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	got, err := Find(p.ID)
	if err != nil || !got.CustomErrors() || got.RetryPolicy.MaxRetries != 6 {
		t.Fatalf("saved policy: %+v %v", got, err)
	}
	got.RetryPolicy.Rules[0].Name = "edited copy"
	again, _ := Find(p.ID)
	if again.RetryPolicy.Rules[0].Name == "edited copy" {
		t.Fatal("Find exposed the stored policy's mutable data")
	}
	again.ErrorMode = "pass"
	if err := Save(*again); err != nil {
		t.Fatal(err)
	}
	got, _ = Find(p.ID)
	if !got.PassesErrors() || got.CustomErrors() || got.RetryPolicy == nil {
		t.Fatalf("switching modes discarded rules: %+v", got)
	}
}

func TestCustomRetryPolicySettingsStayHere(t *testing.T) {
	local := Provider{ErrorMode: "custom", RetryPolicy: DefaultRetryPolicy()}
	local.RetryPolicy.MaxRetries = 4
	remote := Provider{ID: "relay", Key: "remote-key", ErrorMode: "pass", RetryPolicy: DefaultRetryPolicy()}
	got := WithSettingsOf(remote, local)
	if got.Key != "remote-key" || got.ErrorMode != "custom" || got.RetryPolicy.MaxRetries != 4 {
		t.Fatalf("list/key-only sync replaced local retry settings: %+v", got)
	}
	got.RetryPolicy.Rules[0].Name = "changed copy"
	if local.RetryPolicy.Rules[0].Name == "changed copy" {
		t.Fatal("WithSettingsOf shared mutable retry rules")
	}
	stripped := WithoutSettings(got)
	if stripped.ErrorMode != "" || stripped.RetryPolicy != nil || stripped.Key != "remote-key" {
		t.Fatalf("retry settings leaked into a list/key-only comparison: %+v", stripped)
	}
}
