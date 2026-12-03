package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCustomRetryPolicyCLIModes(t *testing.T) {
	p := provider.Provider{ID: "retry-relay", Name: "Relay", Chat: "https://example.invalid/v1"}
	if err := applyPairs(&p, []string{"errors=custom"}); err != nil || !p.CustomErrors() || p.RetryPolicy == nil {
		t.Fatalf("custom CLI mode: %+v %v", p, err)
	}
	p.RetryPolicy.MaxRetries = 4
	for _, mode := range []string{"pass", "magpie", "custom"} {
		if err := applyPairs(&p, []string{"errors=" + mode}); err != nil || p.RetryPolicy.MaxRetries != 4 {
			t.Fatalf("mode %s discarded rules: %+v %v", mode, p, err)
		}
		if p.CustomErrors() != (mode == "custom") || p.PassesErrors() != (mode == "pass") {
			t.Fatalf("mode %s selected incoherent state: %+v", mode, p)
		}
	}
}
