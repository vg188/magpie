package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCustomRetryRuleModeGroupCLI(t *testing.T) {
	resolve := func(v string) (string, error) { return "", fmt.Errorf("unexpected resolve: %s", v) }
	for _, word := range []string{"rules", "rule", "rule-mode"} {
		g := provider.Group{Members: []string{"b/summary", "a/main"}}
		if err := applyGroupPairs(&g, []string{"routing=" + word, "unmatched=main"}, resolve, false); err != nil || g.Routing != provider.RuleMode || g.Pick != "a/main" {
			t.Fatalf("rule mode CLI did not preserve the chosen destination: %+v %v", g, err)
		}
		if err := applyGroupPairs(&g, []string{"unmatched=reject"}, resolve, false); err != nil || g.Pick != "" || g.Routing != provider.RuleMode {
			t.Fatalf("rule mode CLI did not set reject-unmatched: %+v %v", g, err)
		}
		if err := applyGroupPairs(&g, []string{"unmatched=not-a-member"}, resolve, false); err == nil {
			t.Fatal("rule mode CLI accepted an unrelated destination")
		}
	}
	if !strings.Contains(groupUsage, "unmatched=<model|reject>") || !strings.Contains(groupUsage, "routing=rules") {
		t.Fatal("group help omits rule mode or its unmatched policy")
	}
}
