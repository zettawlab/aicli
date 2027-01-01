package auth

import (
	"slices"
	"testing"
)

func priced(id string, price float64) Model {
	m := Model{ID: id}
	m.Pricing.InputPrice = &price
	return m
}

func TestDefaultModel(t *testing.T) {
	ms := []Model{priced("free", 0), priced("mid", 2), priced("top", 9)}
	pkg := []PackageUsage{{AllowedModels: []string{"mid"}}}
	for name, c := range map[string]struct {
		models []Model
		usage  *Usage
		want   string
	}{
		"usage unknown":               {ms, nil, "top"},
		"package before credit":       {ms, &Usage{Packages: pkg, Credit: &CreditUsage{}}, "mid"},
		"credit only":                 {ms, &Usage{}, "top"},
		"free when nothing else pays": {ms, &Usage{Packages: []PackageUsage{{}}}, "free"},
		"nothing pays":                {ms[1:], &Usage{Packages: []PackageUsage{{}}}, ""},
		"no catalog":                  {nil, nil, ""},
	} {
		if got := DefaultModel(c.models, c.usage); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestMatchModels(t *testing.T) {
	ms := []Model{{ID: "claude-opus-5-6"}, {ID: "glm-5-3-flash"}, {ID: "glm-5-3"}}
	for name, want := range map[string][]string{
		"opus-5-6": {"claude-opus-5-6"},
		"OPUS":     {"claude-opus-5-6"},
		"glm-5-3":  {"glm-5-3"}, // an exact id is not ambiguous
		"glm":      {"glm-5-3-flash", "glm-5-3"},
		"gpt":      nil,
	} {
		var got []string
		for _, m := range MatchModels(ms, name) {
			got = append(got, m.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
