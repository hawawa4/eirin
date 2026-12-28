package stackqueue

import (
	"sort"

	"github.com/hawawa4/eirin/internal/coverage"
)

// NearbyFraction is how close (as a fraction of the field's short side) two
// names' subs must be centred to count as the same target: at that distance
// their frames still share at least two thirds of the field. It scales with
// the scope, so a wide-field S30 tolerates more offset than an S50.
const NearbyFraction = 1.0 / 3

// fallbackFieldDeg stands in for the short side of a field whose size is
// unknown (about a Seestar S50's).
const fallbackFieldDeg = 0.7

// nameGroup is one object name's subs within a telescope × filter, while the
// queue is built.
type nameGroup struct {
	group  Group
	key    string
	nights map[string]*Night
	paths  map[string][]string
	subs   int
	pos    coverage.Centroid
	field  float64 // widest field short side among its subs (degrees), 0 = unknown
}

func (g *nameGroup) add(sub Sub, night string) {
	n := g.nights[night]
	if n == nil {
		n = &Night{Night: night}
		g.nights[night] = n
	}
	n.Subs++
	n.Exposure += sub.ExpTime
	g.paths[night] = append(g.paths[night], sub.Path)
	g.subs++
	if sub.HasPos {
		g.pos.Add(sub.RA, sub.Dec)
	}
	g.field = max(g.field, sub.FieldDeg)
}

func (g *nameGroup) fieldDeg() float64 {
	if g.field > 0 {
		return g.field
	}
	return fallbackFieldDeg
}

// mergeNearby gathers name groups of the same telescope and filter whose
// subs are centred within NearbyFraction of a field of each other, so one
// target captured under several names ("NGC 7293" one night, "C 63" the
// next) is one entry. Each cluster is anchored on its name with the most
// subs, and the others are compared with that anchor only, so a chain of
// slightly offset framings never drifts across the sky. Groups without a
// position stay on their own. Within a cluster, groups come anchor first,
// then by subs.
func mergeNearby(groups []*nameGroup) [][]*nameGroup {
	sorted := append([]*nameGroup(nil), groups...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].subs != sorted[j].subs {
			return sorted[i].subs > sorted[j].subs
		}
		return sorted[i].key < sorted[j].key
	})
	var clusters [][]*nameGroup
	for _, g := range sorted {
		ra, dec, ok := g.pos.Position()
		best, bestD := -1, 0.0
		if ok {
			for i, c := range clusters {
				anchor := c[0]
				if anchor.group.Telescope != g.group.Telescope || anchor.group.Filter != g.group.Filter {
					continue
				}
				ara, adec, aok := anchor.pos.Position()
				if !aok {
					continue
				}
				d := coverage.Separation(ara, adec, ra, dec)
				if d <= NearbyFraction*min(anchor.fieldDeg(), g.fieldDeg()) && (best < 0 || d < bestD) {
					best, bestD = i, d
				}
			}
		}
		if best < 0 {
			clusters = append(clusters, []*nameGroup{g})
			continue
		}
		clusters[best] = append(clusters[best], g)
	}
	return clusters
}

// entryOf combines a cluster of name groups into a queue entry named after
// its first group.
func entryOf(cluster []*nameGroup) Entry {
	anchor := cluster[0]
	e := Entry{Group: anchor.group, Key: anchor.key}
	nights := map[string]*Night{}
	paths := map[string][]string{}
	for _, g := range cluster {
		e.Members = append(e.Members, Member{Group: g.group, Key: g.key, Subs: g.subs})
		for night, n := range g.nights {
			acc := nights[night]
			if acc == nil {
				acc = &Night{Night: night}
				nights[night] = acc
			}
			acc.Subs += n.Subs
			acc.Exposure += n.Exposure
			paths[night] = append(paths[night], g.paths[night]...)
		}
	}
	for _, n := range nights {
		e.Nights = append(e.Nights, *n)
	}
	sort.Slice(e.Nights, func(i, j int) bool { return e.Nights[i].Night < e.Nights[j].Night })
	for _, n := range e.Nights {
		e.Subs += n.Subs
		e.Exposure += n.Exposure
		p := paths[n.Night]
		sort.Strings(p)
		e.Paths = append(e.Paths, p...)
	}
	return e
}
