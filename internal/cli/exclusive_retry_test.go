package cli

import (
	"strings"
	"testing"
)

func TestCustomRetryExclusiveRuleCLI(t *testing.T) {
	groupsHome(t)
	if _, err := addGroup("Exclusive", []string{"models=a/claude-opus-5-5,b/gpt-5.5"}); err != nil {
		t.Fatal(err)
	}
	if err := ruleCmd([]string{"add", "exclusive", "use=a/claude-opus-5-5,b/gpt-5.5", "only", "when=tokens >= 0"}); err != nil {
		t.Fatal(err)
	}
	g, err := findGroup("exclusive")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Rules) != 1 || !g.Rules[0].Only || len(g.Rules[0].More) != 1 || !strings.Contains(ruleLine(g.Rules[0]), "only these members") {
		t.Fatalf("CLI did not preserve or disclose exclusivity: %+v", g.Rules)
	}
	g.Rules[0].Only = false
	if strings.Contains(ruleLine(g.Rules[0]), "only these members") {
		t.Fatal("legacy rule advertised exclusivity")
	}
}
