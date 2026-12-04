package tui

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCustomRetryRuleModeTUIUnmatchedChoice(t *testing.T) {
	home(t)
	if err := provider.SaveGroup(provider.Group{ID: "rules", Name: "Rules", Members: []string{"a/m", "b/gpt-5.5"}, Routing: provider.RuleMode,
		Pick: "b/gpt-5.5", Rules: []provider.Rule{{Use: "b/gpt-5.5", Compact: true}}}); err != nil {
		t.Fatal(err)
	}
	m := openGroup(t, "rules", 40)
	if v := m.View(); !strings.Contains(v, "rule mode") || !strings.Contains(v, "unmatched requests") || !strings.Contains(v, "only these members") || !strings.Contains(v, "U") {
		t.Fatalf("TUI did not expose rule mode and its unmatched destination:\n%s", v)
	}
	m.gsel = 0
	m = press(t, m, "U")
	if g := group(t, "rules"); g.Pick != "a/m" || g.Routing != provider.RuleMode {
		t.Fatalf("U did not select the unmatched destination: %+v", g)
	}
	m = press(t, m, "U")
	if g := group(t, "rules"); g.Pick != "" {
		t.Fatalf("U did not reject unmatched requests: %+v", g)
	}
	if v := m.View(); !strings.Contains(v, "reject request") {
		t.Fatalf("reject-unmatched is not visible:\n%s", v)
	}
	m.gsel = 2
	m = press(t, m, "U")
	if g := group(t, "rules"); g.Pick != "" {
		t.Fatal("U on a rule changed the unmatched destination")
	}
	m = press(t, m, "o")
	if g := group(t, "rules"); g.Routing != "" {
		t.Fatalf("the routing rotation did not leave rule mode: %+v", g)
	}
}
