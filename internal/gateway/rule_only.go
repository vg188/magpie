package gateway

import (
	"slices"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// ruleIsExclusive reads the matched rule before ruleFor finishes annotating
// its hit. Cost and context optimizations cannot replace an exclusive rule.
func ruleIsExclusive(g provider.Group, n int) bool {
	return g.Routing == provider.RuleMode || n > 0 && n <= len(g.Rules) && g.Rules[n-1].Only
}

// inRuleMember also keeps account selectors and nested account holds. Two
// members can name the same model on different accounts.
func inRuleMember(c candidate, m provider.Member) bool {
	if !ofMember(c, m) || m.Account != "" && !(access.Identity{Accounts: []string{m.Account}}).AllowsAccount(c.p.ID, c.p.AccountID()) {
		return false
	}
	return !slices.ContainsFunc(m.Via, func(g provider.Group) bool {
		return len(g.Accounts) > 0 && !(access.Identity{Accounts: g.Accounts}).AllowsAccount(c.p.ID, c.p.AccountID())
	})
}

// candidatesInMembers never chooses a replacement when the selected members
// have no usable account. An exclusive rule is an allow-list, not a priority.
func candidatesInMembers(cs []candidate, ms []provider.Member) []candidate {
	return slices.DeleteFunc(slices.Clone(cs), func(c candidate) bool {
		return !slices.ContainsFunc(ms, func(m provider.Member) bool { return inRuleMember(c, m) })
	})
}

func onlyRuleCandidates(hit *RuleHit, ms []provider.Member, cs []candidate, pl planned) ([]candidate, planned) {
	return restrictRuleCandidates(ruleMembers(hit, ms), cs, pl)
}

func restrictRuleCandidates(selected []provider.Member, cs []candidate, pl planned) ([]candidate, planned) {
	keep := func(c candidate) bool {
		return slices.ContainsFunc(selected, func(m provider.Member) bool { return inRuleMember(c, m) })
	}
	var out []candidate
	var order []Weighed
	for i, c := range cs {
		if keep(c) {
			out = append(out, c)
			order = append(order, pl.order[i])
		}
	}
	pl.order = order
	pl.held = candidatesInMembers(pl.held, selected)
	pl.capped = candidatesInMembers(pl.capped, selected)
	var unlisted []candidate
	var unlistedW []Weighed
	for i, c := range pl.unlisted {
		if keep(c) {
			unlisted = append(unlisted, c)
			unlistedW = append(unlistedW, pl.unlistedW[i])
		}
	}
	pl.unlisted, pl.unlistedW = unlisted, unlistedW
	pl.left = slices.DeleteFunc(slices.Clone(pl.left), func(w Weighed) bool {
		return !slices.ContainsFunc(selected, func(m provider.Member) bool {
			return w.Provider == m.Provider.ID && w.Model == m.Model && w.Fixed == m.Effort
		})
	})
	return out, pl
}
