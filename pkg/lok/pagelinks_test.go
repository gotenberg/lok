package lok

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// linkedPDF returns the objects of three pages of 10, 20 and 30000 points, the
// last one in units of 2. The first one holds a link for each of links, tagged.
func linkedPDF(links ...string) []string {
	objects := append(make([]string, 0, 6+len(links)),
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[ 3 0 R 4 0 R 5 0 R ]/Count 3>>",
		"",
		"<</Type/Page/MediaBox[0 0 9 20]>>",
		"<</Type/Page/MediaBox[0 0 9 15000]/UserUnit 2>>",
		"",
	)

	var annotations, tags string
	for i, link := range links {
		number := string(rune('7' + i))
		annotations += number + " 0 R "
		tags += number + "\n<</Type/OBJR/Obj " + number + " 0 R >>\n"
		objects = append(objects, "<</Type/Annot/Subtype/Link/Rect[0 0 1 1]"+link+"/StructParent 1>>")
	}

	objects[2] = "<</Type/Page/MediaBox[0 0 9 10]/Annots[ " + annotations + "]>>"
	objects[5] = "<</Type/StructElem/S/Link/Pg 3 0 R/K[" + tags + "]>>"

	return objects
}

// TestSettleLinks pins which links go, with their references, and where the
// others lead.
func TestSettleLinks(t *testing.T) {
	uri := func(s string) string { return "/A<</Type/Action/S/URI/URI(" + s + ")>>" }

	tests := map[string]struct {
		link  string
		opts  Options
		links pageLinks
		want  string // empty for a link that goes
	}{
		"document":                {uri("file:///work/a%20b.odp"), Options{}, pageLinks{}, ""},
		"place in the document":   {uri("file:///work/a%20b.odp#Slide%203"), Options{}, pageLinks{}, ""},
		"other document":          {uri("file:///work/b.odp"), Options{}, pageLinks{}, uri("b.odp")},
		"PDF of the document":     {uri("file:///work/a%20b.pdf"), Options{ConvertOooTargetToPdfTarget: true}, pageLinks{}, ""},
		"other PDF":               {uri("file:///work/a%20b.pdf"), Options{}, pageLinks{}, uri("a%20b.pdf")},
		"relative":                {uri("a%20b.odp#x"), Options{}, pageLinks{}, ""},
		"empty":                   {uri(""), Options{}, pageLinks{}, ""},
		"web":                     {uri("https://example.com/work/a%20b.odp"), Options{}, pageLinks{}, uri("https://example.com/work/a%20b.odp")},
		"bad escape":              {uri("file:///work/%zz"), Options{}, pageLinks{}, uri("%zz")},
		"page as it is":           {"/Dest[4 0 R/XYZ 1 2 0]", Options{}, pageLinks{}, "/Dest[4 0 R/XYZ 1 2 0]"},
		"page that moves":         {"/Dest[4 0 R/FitR 0 0 9 9]", Options{}, pageLinks{pages: []int{0, 1}}, "/Dest[3 0 R/FitR 0 0 9 9]"},
		"page left out":           {"/Dest[3 0 R/FitR 0 0 9 9]", Options{}, pageLinks{pages: []int{0, 1}}, ""},
		"page not counted":        {"/Dest[5 0 R/FitR 0 0 9 9]", Options{}, pageLinks{pages: []int{0, 1}}, ""},
		"no page known":           {"/Dest[3 0 R/FitR 0 0 9 9]", Options{}, pageLinks{pages: []int{}}, ""},
		"page of another height":  {"/Dest[3 0 R/XYZ 4 7 0]", Options{}, pageLinks{pages: []int{2}, scale: 1}, "/Dest[4 0 R/XYZ 8 14 0]"},
		"page of larger units":    {"/Dest[3 0 R/XYZ 4 -90 0]", Options{}, pageLinks{pages: []int{3}, scale: 1}, "/Dest[5 0 R/XYZ 4 14900 0]"},
		"same page, larger units": {"/Dest[5 0 R/XYZ 4 14900 0]", Options{}, pageLinks{pages: []int{1, 2, 3}, scale: 1}, "/Dest[5 0 R/XYZ 4 14900 0]"},
		"scaled page":             {"/Dest[3 0 R/XYZ 4 7 0]", Options{}, pageLinks{pages: []int{1}, scale: 10}, "/Dest[3 0 R/XYZ 80 -50 0]"},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := revisePDF(t, linkedPDF(uri("mailto:a@example.com"), tc.link), func(path string) error {
				return settleLinks(path, "/work/a b.odp", tc.opts, tc.links)
			})

			want := []string{"/Annots[ 7 0 R 8 0 R ]", "/K[7\n<</Type/OBJR/Obj 7 0 R >>\n8\n<</Type/OBJR/Obj 8 0 R >>\n]", tc.want + "/StructParent 1>>"}
			if tc.want == "" {
				want = []string{"/Annots[ 7 0 R  ]", "/K[7\n<</Type/OBJR/Obj 7 0 R >>\n8\n\n]", "mailto:a@example.com", "xref"}
			}

			if missing, ok := inOrder(got, want); !ok {
				t.Errorf("no %q in its place in:\n%s", missing, got)
			}

			if tc.want == "" && strings.Contains(got, "8 0 obj") {
				t.Errorf("the link is still in:\n%s", got)
			}
		})
	}
}

func TestLiteral(t *testing.T) {
	for token, want := range map[string]string{
		"(plain)":     "plain",
		`(a\(b\)c\\)`: `a(b)c\`,
		`(\0501\51)`:  "(1)",
	} {
		if got := literal([]byte(token)); got != want {
			t.Errorf("literal(%s) = %q, want %q", token, got, want)
		}
	}
}

// TestSlidePages pins the ranges that a whole export serves, and those that
// LibreOffice applies: it refuses some, and prints a page twice for others.
func TestSlidePages(t *testing.T) {
	tests := map[string]struct {
		kind DocumentType
		opts Options
		want []int
	}{
		"range":               {PresentationDocument, Options{PageRanges: "2-4"}, []int{3, 4}},
		"hidden slides too":   {PresentationDocument, Options{PageRanges: "2-4", ExportHiddenSlides: true}, []int{2, 3, 4}},
		"order":               {DrawingDocument, Options{PageRanges: "5,1"}, []int{5, 1}},
		"every slide":         {PresentationDocument, Options{}, nil},
		"hidden slide":        {PresentationDocument, Options{PageRanges: "2"}, nil},
		"past the end":        {PresentationDocument, Options{PageRanges: "6"}, nil},
		"repeat":              {PresentationDocument, Options{PageRanges: "1,1-3"}, nil},
		"not a range":         {PresentationDocument, Options{PageRanges: "1,x"}, nil},
		"spreadsheet":         {SpreadsheetDocument, Options{PageRanges: "1"}, nil},
		"text document pages": {TextDocument, Options{PageRanges: "1"}, nil},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if got := slidePages(tc.kind, 5, []int{2}, tc.opts); len(got)+len(tc.want) > 0 && !slices.Equal(got, tc.want) {
				t.Errorf("slidePages() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestWithSlidePages pins the options of a whole export, and that the notes of a
// slide stay with it.
func TestWithSlidePages(t *testing.T) {
	tests := map[string]struct {
		opts Options
		want []int
	}{
		"slides":           {Options{}, []int{4, 2}},
		"slides and notes": {Options{ExportNotesPages: true}, []int{4, 2, 9, 7}},
		"only notes":       {Options{ExportNotesPages: true, ExportOnlyNotesPages: true}, []int{4, 2}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			tc.opts.PageRanges, tc.opts.InitialPage = "4,2", 2

			opts, pages := withSlidePages(PresentationDocument, tc.opts, 5, []int{4, 2})
			if !slices.Equal(pages, tc.want) || opts.PageRanges != "" || !opts.ExportHiddenSlides || opts.InitialPage != 2 {
				t.Errorf("got %v, %+v, want %v", pages, opts, tc.want)
			}
		})
	}

	if got, want := slidesParameter(5, []int{4, 2}), "0,1,0,1,0"; got != want {
		t.Errorf("slidesParameter() = %q, want %q", got, want)
	}
}

// TestExportLinks pins what the links count for each kind of document, and that
// an export that leaves nothing out settles none.
func TestExportLinks(t *testing.T) {
	single := pageSetup{sheetPages: []int{1, 3, 4}, pages: 3}

	tests := map[string]struct {
		kind   DocumentType
		opts   Options
		sheets string
		hidden []int
		setup  pageSetup
		kept   []int
		want   *pageLinks
	}{
		"text document":            {TextDocument, Options{}, "", nil, pageSetup{}, nil, nil},
		"text document, range":     {TextDocument, Options{PageRanges: "1"}, "", nil, pageSetup{}, nil, &pageLinks{}},
		"presentation":             {PresentationDocument, Options{}, "", nil, pageSetup{}, nil, nil},
		"hidden slide":             {PresentationDocument, Options{}, "", []int{2}, pageSetup{}, nil, &pageLinks{pages: []int{1, 0, 2, 3}}},
		"hidden slide exported":    {PresentationDocument, Options{ExportHiddenSlides: true}, "", []int{2}, pageSetup{}, nil, nil},
		"slides of a whole export": {PresentationDocument, Options{PageRanges: "4,1"}, "", nil, pageSetup{}, []int{4, 1, 8, 5}, &pageLinks{pages: []int{1, 0, 0, 4}}},
		"repeated slide":           {PresentationDocument, Options{PageRanges: "3,1,3"}, "", nil, pageSetup{}, nil, &pageLinks{pages: []int{2, 0, 1, 0}}},
		"not a range":              {DrawingDocument, Options{PageRanges: "1,x"}, "", nil, pageSetup{}, nil, &pageLinks{pages: []int{0, 0, 0, 0}}},
		"spreadsheet":              {SpreadsheetDocument, Options{}, "", nil, pageSetup{}, nil, nil},
		"every sheet kept":         {SpreadsheetDocument, Options{}, "1,2", nil, pageSetup{}, nil, nil},
		"sheet left out":           {SpreadsheetDocument, Options{}, "1,0", nil, pageSetup{}, nil, &pageLinks{}},
		"sheet pages":              {SpreadsheetDocument, Options{PageRanges: "2-"}, "", nil, pageSetup{pages: 3}, nil, &pageLinks{pages: []int{0, 1, 2}}},
		"single pages":             {SpreadsheetDocument, Options{SinglePageSheets: true}, "1,0,1,1", nil, single, []int{1, 3, 4}, &pageLinks{pages: []int{1, 3, 4}, scale: 10}},
		"single pages, range":      {SpreadsheetDocument, Options{SinglePageSheets: true, PageRanges: "2"}, "", nil, single, []int{3}, &pageLinks{pages: []int{0, 3, 0}, scale: 10}},
		"sheet on several pages":   {SpreadsheetDocument, Options{SinglePageSheets: true}, "", nil, pageSetup{sheetPages: []int{1}, pages: 2}, []int{1}, &pageLinks{pages: []int{}, scale: 10}},
		"single pages, embedded":   {SpreadsheetDocument, Options{SinglePageSheets: true, AddOriginalDocumentAsStream: true}, "", nil, single, []int{1, 3, 4}, &pageLinks{pages: []int{1, 3, 4}, scale: 1}},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := exportLinks(tc.kind, tc.opts, tc.sheets, 4, tc.hidden, tc.setup, tc.kept)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("exportLinks() = %+v, want %+v", got, tc.want)
			}
		})
	}
}
