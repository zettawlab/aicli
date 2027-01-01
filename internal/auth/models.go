// models.go picks a model from the catalog: the default one, and the one a
// name typed on the command line stands for.
package auth

import (
	"slices"
	"strings"
)

// SortModels returns a copy of ms ordered priciest (input+output) first.
func SortModels(ms []Model) []Model {
	sorted := slices.Clone(ms)
	slices.SortStableFunc(sorted, func(a, b Model) int {
		switch pa, pb := a.TokenPrice(), b.TokenPrice(); {
		case pa > pb:
			return -1
		case pa < pb:
			return 1
		}
		return 0
	})
	return sorted
}

// DefaultModel is the id of the model to use when the user chose none: the
// priciest model a package includes, else the priciest that credit pays for,
// so that credit is not spent by default while a package could pay, else a
// free one. It is the priciest of all while u is nil (usage not known), and ""
// when nothing pays for any model.
func DefaultModel(ms []Model, u *Usage) string {
	sorted := SortModels(ms)
	if u == nil {
		if len(sorted) == 0 {
			return ""
		}
		return sorted[0].ID
	}
	for _, want := range []Payer{PayerPackage, PayerCredit, PayerFree} {
		for _, m := range sorted {
			if u.PayerFor(m) == want {
				return m.ID
			}
		}
	}
	return ""
}

// MatchModels returns the models that name stands for, ignoring case: the one
// with that id, else every model whose id contains it.
func MatchModels(ms []Model, name string) []Model {
	name = strings.ToLower(name)
	var partial []Model
	for _, m := range ms {
		id := strings.ToLower(m.ID)
		if id == name {
			return []Model{m}
		}
		if strings.Contains(id, name) {
			partial = append(partial, m)
		}
	}
	return partial
}
