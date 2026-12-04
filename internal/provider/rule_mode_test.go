package provider

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCustomRetryRuleModeGroupValidation(t *testing.T) {
	deepseekHome(t, "deepseek-v4-pro", "deepseek-v4-flash")
	members := []string{"deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-pro"}
	for _, pick := range []string{"", members[1]} {
		g, err := CheckGroup(Group{ID: "g", Name: "G", Members: members, Routing: RuleMode, Pick: pick})
		if err != nil || g.Routing != RuleMode || g.Pick != pick || !g.Ruled() || pools(g.Routing) {
			t.Fatalf("rule mode validation lost its mode or unmatched destination: %+v %v", g, err)
		}
		if err := SaveGroup(g); err != nil {
			t.Fatal(err)
		}
		shared, err := ShareGroup("g")
		if err != nil {
			t.Fatal(err)
		}
		var s SharedGroup
		if err := json.Unmarshal([]byte(shared), &s); err != nil {
			t.Fatal(err)
		}
		if s.Group.Routing != RuleMode || s.Group.Pick != pick || !slices.Equal(s.Group.Members, members) {
			t.Fatalf("rule mode share lost its explicit unmatched destination: %+v", s.Group)
		}
		back, _, err := planShared(s, nil, false)
		if err != nil || back.Routing != RuleMode || back.Pick != pick {
			t.Fatalf("rule mode import lost its explicit unmatched destination: %+v %v", back, err)
		}
	}
	if _, err := CheckGroup(Group{ID: "bad", Members: members[:1], Routing: RuleMode, Pick: members[1]}); err == nil || !strings.Contains(err.Error(), "unmatched destination") {
		t.Fatalf("rule mode accepted an unmatched destination outside its members: %v", err)
	}
	manual, err := CheckGroup(Group{ID: "manual", Members: members, Routing: Manual})
	if err != nil || manual.Pick != members[0] {
		t.Fatalf("the existing manual default changed: %+v %v", manual, err)
	}
	if (Group{Routing: Ordered}).Ruled() || !GroupRouting(RuleMode) {
		t.Fatal("the new mode changed an existing mode's rule behavior")
	}
}
