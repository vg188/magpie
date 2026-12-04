package tui

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCustomRetryExclusiveRuleTUI(t *testing.T) {
	home(t)
	g := provider.Group{ID: "only", Name: "Only", Members: []string{"a/m", "b/m"}, Rules: []provider.Rule{{Use: "a/m", Only: true, Agents: []string{"codex"}}}}
	if err := provider.SaveGroup(g); err != nil {
		t.Fatal(err)
	}
	if view := openGroup(t, g.ID, 40).View(); !strings.Contains(view, tr("only these members")) {
		t.Fatalf("TUI hid the exclusive rule: %s", view)
	}
	g.Rules[0].Only = false
	if err := provider.SaveGroup(g); err != nil {
		t.Fatal(err)
	}
	if view := openGroup(t, g.ID, 40).View(); strings.Contains(view, tr("only these members")) {
		t.Fatalf("TUI advertised exclusivity on an ordinary rule: %s", view)
	}
}
