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

// The official import preview may map a missing member to a nearby model.
// Rule mode must map its unmatched destination with it, while an explicit
// rejection or a member the user leaves out stays a rejection.
func TestCustomRetryRuleModeNearImportKeepsUnmatchedPick(t *testing.T) {
	const original = "gone/gpt-6.2-sol"
	const compact = "gone/deepseek-v4.1-flash"
	for _, tc := range []struct {
		name string
		pick string
		use  map[string]string
		want string
	}{
		{name: "nearest", pick: original, want: "oai/gpt-6.1-sol"},
		{name: "user pick", pick: original, use: map[string]string{original: "oai/gpt-6.2-astra"}, want: "oai/gpt-6.2-astra"},
		{name: "reject"},
		{name: "default left out", pick: original, use: map[string]string{original: ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shareHome(t,
				Provider{ID: "oai", Name: "OpenAI", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"gpt-6.1-sol", "gpt-6.2-astra"}},
				Provider{ID: "ds", Name: "DeepSeek", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"deepseek-v4-flash"}},
			)
			s := SharedGroup{Magpie: ShareMark, Version: ShareVersion, Group: Group{
				ID: "g", Name: "G", Routing: RuleMode, Pick: tc.pick,
				Members: []string{original, compact},
				Rules:   []Rule{{Use: compact, Compact: true}},
			}}
			use := WithNear(s, tc.use)
			plan := PlanImport(s, use, false)
			if plan.Dropped != 0 {
				t.Fatalf("near import dropped the compaction rule: %+v", plan)
			}
			res, err := ImportShared(s, use, false)
			if err != nil {
				t.Fatal(err)
			}
			g := sharedAt(t, res.ID)
			if g.Routing != RuleMode || g.Pick != tc.want || !g.Ruled() || pools(g.Routing) {
				t.Fatalf("near import lost rule mode or its unmatched destination: %+v, want %q", g, tc.want)
			}
			if len(g.Rules) != 1 || !g.Rules[0].Compact || g.Rules[0].Use != "ds/deepseek-v4-flash" || len(g.Rules[0].More) != 0 {
				t.Fatalf("near import changed the compaction rule or added a fallback: %+v", g.Rules)
			}
		})
	}
}
