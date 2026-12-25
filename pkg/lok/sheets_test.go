package lok

import (
	"errors"
	"slices"
	"testing"
)

// TestSheetsParameter pins the sheets a workbook prints: the visible ones, all of
// them, or those the options select, hidden or not.
func TestSheetsParameter(t *testing.T) {
	book := []sheet{{name: "Budget"}, {name: "Secret", hidden: true}, {name: "2026"}}

	tests := map[string]struct {
		sheets []sheet
		opts   Options
		want   string
	}{
		"no spreadsheet":         {nil, Options{Sheets: []string{"Budget"}}, ""},
		"no hidden sheet":        {book[:1], Options{}, ""},
		"hidden sheet":           {book, Options{}, "1,0,1"},
		"export hidden sheets":   {book, Options{ExportHiddenSheets: true}, "1,2,1"},
		"single pages":           {book[:1], Options{SinglePageSheets: true}, "1"},
		"names":                  {book, Options{Sheets: []string{"2026", "Budget", "2026"}}, "2,0,2"},
		"hidden name":            {book, Options{Sheets: []string{"Secret"}}, "0,2,0"},
		"numbers":                {book, Options{SheetNumbers: []int{3}}, "0,0,2"},
		"name and number":        {book, Options{Sheets: []string{"Budget"}, SheetNumbers: []int{2}}, "2,2,0"},
		"selection wins":         {book, Options{Sheets: []string{"Budget"}, ExportHiddenSheets: true}, "2,0,0"},
		"every sheet, no hidden": {book[2:], Options{ExportHiddenSheets: true}, ""},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := sheetsParameter(tc.sheets, tc.opts)
			if err != nil || got != tc.want {
				t.Errorf("sheetsParameter() = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestSheetsParameter_Unknown(t *testing.T) {
	book := []sheet{{name: "Budget"}, {name: "2026"}}

	tests := map[string]struct {
		opts Options
		want string
	}{
		"name":        {Options{Sheets: []string{"budget"}}, `unknown sheet: the workbook has no sheet named "budget"`},
		"number":      {Options{SheetNumbers: []int{3}}, "unknown sheet: the workbook has no sheet 3: it has 2"},
		"zero":        {Options{SheetNumbers: []int{0}}, "unknown sheet: the workbook has no sheet 0: it has 2"},
		"digit names": {Options{Sheets: []string{"1"}}, `unknown sheet: the workbook has no sheet named "1"`},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := sheetsParameter(book, tc.opts)
			if !errors.Is(err, ErrUnknownSheet) || err.Error() != tc.want {
				t.Errorf("sheetsParameter() = %v, want %s", err, tc.want)
			}
		})
	}
}

// TestWithSheetPages pins the sheets a page range keeps, that the page a viewer
// opens is one of the PDF the caller gets, and that a workbook without content
// prints as an ordinary one.
func TestWithSheetPages(t *testing.T) {
	tests := map[string]struct {
		ranges      string
		initialPage int
		pages       []int
		want        []int
		wantInitial int
	}{
		"every sheet":          {"", 2, []int{2, 5, 6}, []int{2, 5, 6}, 5},
		"range":                {"2-", 2, []int{2, 5, 6}, []int{5, 6}, 6},
		"order":                {"3,1", 1, []int{2, 5, 6}, []int{6, 2}, 6},
		"range past the end":   {"2-9", 0, []int{2, 5, 6}, []int{5, 6}, 0},
		"viewer past the end":  {"", 2, []int{2}, []int{2}, 2},
		"no sheet with a cell": {"2", 1, nil, nil, 1},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			opts, pages, err := withSheetPages(Options{SinglePageSheets: true, PageRanges: tc.ranges, InitialPage: tc.initialPage}, tc.pages)
			if err != nil || !slices.Equal(pages, tc.want) || opts.InitialPage != tc.wantInitial {
				t.Errorf("got %v, page %d, %v, want %v, page %d", pages, opts.InitialPage, err, tc.want, tc.wantInitial)
			}

			if single := tc.pages != nil; opts.SinglePageSheets != single || (opts.PageRanges == "") != (single || tc.ranges == "") {
				t.Errorf("got single pages %t with the range %q", opts.SinglePageSheets, opts.PageRanges)
			}
		})
	}

	for _, ranges := range []string{"4", "0", "1,x", "2,1-3"} {
		if _, _, err := withSheetPages(Options{PageRanges: ranges}, []int{2, 5, 6}); !errors.Is(err, ErrSaveFailed) {
			t.Errorf("range %q: got %v, want ErrSaveFailed", ranges, err)
		}
	}
}
