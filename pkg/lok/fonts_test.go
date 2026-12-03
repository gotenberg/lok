package lok

import (
	"slices"
	"testing"
)

func TestMissingFonts(t *testing.T) {
	cases := []struct {
		name     string
		mappings string
		want     []string
	}{
		{"empty", "", nil},
		{"replaced", "Minion Pro\tLiberation Serif/Regular\n", []string{"Minion Pro"}},
		{"drawn by itself", "Liberation Serif\tLiberation Serif/Regular\n", nil},
		{"drawn by itself in another style", "Liberation Serif/Bold\tLiberation Serif/Regular\n", nil},
		{"glyph fallback", "Liberation Serif\tLiberation Serif/Regular\tNoto Sans CJK JP/Regular\n", nil},
		{"fallback for some runs only", "DejaVu Sans\tNoto Sans CJK JP/Regular\nDejaVu Sans\tDejaVu Sans/Book\n", nil},
		{"metric-compatible", "Calibri\tCarlito/Regular\nArial\tLiberation Sans/Regular\n", nil},
		{"metric-compatible in other case", "CALIBRI\tCarlito/Regular\n", nil},
		{"not metric-compatible", "Calibri\tLiberation Sans/Regular\n", []string{"Calibri"}},
		{"family list", "Batang;바탕\t바탕/Regular\nFoo;Bar\tLiberation Sans/Regular\n", []string{"Foo;Bar"}},
		{"no drawn font", "Minion Pro\n", []string{"Minion Pro"}},
		{"sorted without duplicates", "Zapfino\tLiberation Sans/Regular\nMinion Pro\tLiberation Serif/Regular\nZapfino\tLiberation Mono/Regular\n", []string{"Minion Pro", "Zapfino"}},
		{"CRLF and blank lines", "Minion Pro\tLiberation Serif/Regular\r\n\n", []string{"Minion Pro"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := missingFonts(c.mappings)
			if !slices.Equal(got, c.want) {
				t.Errorf("missingFonts(%q) = %q, want %q", c.mappings, got, c.want)
			}
		})
	}
}
