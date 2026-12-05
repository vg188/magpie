package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// The official last-candidate reconnect must not run beside a provider's
// custom policy: it classifies that first-token timeout before any built-in
// retry. The selected member stays the only destination, even when a policy
// ends with fallback and another group member could answer immediately.
func TestCustomRetryRuleModeFirstTokenPolicy(t *testing.T) {
	tests := []struct {
		name                    string
		retries, stalls, status int
		action                  string
		continuous              bool
	}{
		{"pass", 0, 1, 529, "pass", false},
		{"fallback", 0, 1, 529, "fallback", false},
		{"bounded exhaustion", 2, 3, 529, "pass", false},
		{"bounded recovery", 2, 2, http.StatusOK, "pass", false},
		{"continuous recovery", 0, 2, http.StatusOK, "pass", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fresh(t)
			a := newStallVendor(t, true, func(n int) time.Duration {
				if n < tt.stalls {
					return 20 * time.Second
				}
				return 0
			})
			stalledOn(t, "a", 1, a)
			b := &ruleModeVendor{}
			ruleModeProvider(t, "b", provider.Chat, b)
			ruleModeGroup(t, "a/m", []provider.Rule{{Use: "b/m", Compact: true}})
			policy := testCustomPolicy(http.StatusGatewayTimeout, tt.retries, tt.action)
			policy.Rules[0].Response = &provider.RetryResponse{Status: 529, Type: "first_token_policy", Message: "provider owns the first-token timeout"}
			if tt.continuous {
				policy.UntilCanceled, policy.MaxRetries, policy.MaxElapsedMS = true, 0, 1
				policy.Rules[0].DelayMS, policy.Rules[0].MaxDelayMS = 100, 100
			}
			customPolicyOn(t, "a", policy)
			s := New()
			gw := httptest.NewServer(s.Handler())
			t.Cleanup(gw.Close)
			code, out := ruleModePost(t, gw, "/v1/chat/completions", `{"model":"group/g",`+streamHi)
			conns, _ := a.asked()
			want := tt.retries + 1
			if tt.status == http.StatusOK {
				want = tt.stalls + 1
			}
			if code != tt.status || len(conns) != want || len(b.requests()) != 0 {
				t.Fatalf("first-token timeout bypassed the provider policy: status=%d body=%s a=%d b=%+v", code, out, len(conns), b.requests())
			}
			if tt.status == http.StatusOK {
				if !strings.Contains(out, "answer 2") || strings.Contains(out, "try0") || strings.Contains(out, "try1") {
					t.Fatalf("first-token timeout bypassed the provider policy: released a stalled try: %s", out)
				}
			} else if !strings.Contains(out, `"type":"first_token_policy"`) || strings.Contains(out, "answer") {
				t.Fatalf("first-token timeout bypassed the provider policy: lost its terminal error: %s", out)
			}
			if restedAny("a") {
				t.Fatal("first-token timeout bypassed the provider policy: automatic rest")
			}
			tries := lastRoute(s).Tries
			if len(tries) != want {
				t.Fatalf("first-token timeout bypassed the provider policy: trace %+v", tries)
			}
			for i, tr := range tries {
				if tr.Rest != nil {
					t.Fatalf("first-token timeout bypassed the provider policy: try %d rested: %+v", i, tr)
				}
				if i == len(tries)-1 && tt.status == http.StatusOK {
					continue
				}
				action := "retry"
				if i == len(tries)-1 {
					action = tt.action
				}
				if tr.PolicyRule != "test rule" || tr.PolicyAction != action {
					t.Fatalf("first-token timeout bypassed the provider policy: try %d %+v", i, tr)
				}
			}
		})
	}
}
