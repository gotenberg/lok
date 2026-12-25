package lok

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testPDF renders objects, numbered from 1, in the given order of the file, as
// LibreOffice writes them.
func testPDF(objects []string, order ...int) string {
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")

	offsets := make([]int, len(objects))
	for _, n := range order {
		offsets[n-1] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n\n", n, objects[n-1])
	}

	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)

	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}

	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)

	return b.String()
}

// TestGrowPages pins that the margins grow the box of every page and move
// nothing else, whatever the place of the objects and the unit of the page.
func TestGrowPages(t *testing.T) {
	const stream = "<</Length 34>>\nstream\n<</Type/Page/MediaBox[0 0 10 20]>>\nendstream"

	before := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages\n/Kids[ 3 0 R 5 0 R 6 0 R ]\n/Count 3>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 64.0346456692913 12.5]/Tabs/S\n/Contents 4 0 R>>",
		stream,
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 200]/UserUnit 2/Tabs/S\n/Contents 4 0 R>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 14399]/Tabs/S\n/Contents 4 0 R>>",
	}
	after := []string{
		before[0],
		before[1],
		"<</Type/Page/Parent 2 0 R/MediaBox[-4 -3 66.03465 13.5]/Tabs/S\n/Contents 4 0 R>>",
		stream,
		"<</Type/Page/Parent 2 0 R/MediaBox[-2 -1.5 101 200.5]/UserUnit 2/Tabs/S\n/Contents 4 0 R>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[-4 -0.75 102 14399.25]/Tabs/S\n/Contents 4 0 R>>",
	}
	order := []int{5, 4, 3, 1, 6, 2}

	path := filepath.Join(t.TempDir(), "sheets.pdf")
	if err := os.WriteFile(path, []byte(testPDF(before, order...)), 0o640); err != nil { //nolint:gosec // the mode the test expects back.
		t.Fatal(err)
	}

	if err := growPages(path, pageMargins{top: 1, right: 2, bottom: 3, left: 4}); err != nil {
		t.Fatalf("growPages() = %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if want := testPDF(after, order...); string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if mode := info.Mode().Perm(); mode != 0o640 {
		t.Errorf("mode %o, want 640", mode)
	}
}

// TestGrowPages_Unexpected pins that a file of another structure fails, stays as
// it is, and leaves nothing beside it.
func TestGrowPages_Unexpected(t *testing.T) {
	page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 10 20]>>"
	valid := testPDF([]string{page}, 1)

	tests := map[string]string{
		"empty":                  "",
		"no startxref":           "%PDF-1.7\n",
		"startxref past end":     "%PDF-1.7\nstartxref\n99\n%%EOF\n",
		"huge startxref":         "%PDF-1.7\nstartxref\n99999999999999999999\n%%EOF\n",
		"cross-reference stream": "%PDF-1.7\n1 0 obj\n<</Type/XRef>>\nendobj\nstartxref\n9\n%%EOF\n",
		"too many entries":       strings.Replace(valid, "0 2\n", "0 9999999\n", 1),
		"offset past the table":  strings.Replace(valid, "0000000009 00000 n", "0000009999 00000 n", 1),
		"no page":                testPDF([]string{"<</Type/Catalog>>"}, 1),
		"page without a box":     testPDF([]string{"<</Type/Page/Parent 2 0 R>>"}, 1),
		"malformed box":          testPDF([]string{"<</Type/Page/MediaBox[0 0 1.2.3 4]>>"}, 1),
	}

	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "sheets.pdf")

			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			if err := growPages(path, pageMargins{top: 1}); !errors.Is(err, errUnexpectedPDF) {
				t.Errorf("growPages() = %v, want errUnexpectedPDF", err)
			}

			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(got, []byte(content)) {
				t.Error("the file changed")
			}

			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}

			if len(entries) != 1 {
				t.Errorf("%d files in the directory, want 1", len(entries))
			}
		})
	}
}
