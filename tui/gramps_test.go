package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/efi/goged/gedcom"
)

// The person view shows the same for family.gramps as for family.ged,
// apart from the dates the records were last changed, which only Gramps
// gives.
func TestGrampsPersonPages(t *testing.T) {
	gr, err := gedcom.ParseFile(filepath.Join("..", "testdata", "family.gramps"))
	if err != nil {
		t.Fatal(err)
	}
	ged := loadSample(t)
	a, b := New(ged, Options{}), New(gr, Options{})
	page := func(m Model, ind *gedcom.Individual) string {
		var out []string
		for _, l := range m.personLines(ind, 100) {
			if p := l.plain(); !strings.HasPrefix(p, "Record last changed") {
				out = append(out, p)
			}
		}
		return strings.TrimRight(strings.Join(out, "\n"), "\n")
	}
	for _, ind := range ged.Individuals {
		other := gr.Individual(ind.ID)
		if other == nil {
			t.Errorf("%s is missing", ind.ID)
			continue
		}
		if want, got := page(a, ind), page(b, other); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", ind.ID, got, want)
		}
	}

	g := &app{t: t, m: b}
	g.resize(100, 30)
	g.press("alt+7")
	g.contains("Format", "Gramps XML 1.8.0", "Created by", "Gramps 5.2.4")
}
