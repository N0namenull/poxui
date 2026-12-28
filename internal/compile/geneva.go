package compile

import "github.com/n0namenull/poxui/internal/model"

// Preserve the relative order of all old rules. A DNS-only match never
// authorizes Geneva on a shared IP, even if a direct exception also matches.
func genevaOrder(c *model.Config, groups []groupSet) []groupSet {
	var tiers [4][]groupSet
	for _, g := range groups {
		tier := 2
		switch g.target {
		case model.TargetVPNOnly:
			tier = 0
			g.target = c.GenevaFallback()
		case model.TargetDirectOnly:
			tier = 1
			g.target = tagDirect
		case model.TargetGeneva:
			tier = 3
			if g.dns || !c.Geneva.Active() {
				g.target = c.GenevaFallback()
			}
			if g.dns {
				tier = 0
			}
		}
		tiers[tier] = append(tiers[tier], g)
	}
	groups = groups[:0]
	for _, tier := range tiers {
		groups = append(groups, tier...)
	}
	return groups
}
