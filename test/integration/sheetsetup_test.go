//go:build integration

package integration

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/lok/pkg/lok"
)

// pageStarts reports, for each page, which of the texts it has.
func pageStarts(t *testing.T, path string, texts ...string) []string {
	t.Helper()

	var pages []string
	for page := range pdfPageCount(t, path) {
		var found []string
		for _, element := range pageText(t, path, page+1) {
			if slices.Contains(texts, strings.TrimSpace(element.Text)) {
				found = append(found, strings.TrimSpace(element.Text))
			}
		}

		pages = append(pages, strings.Join(found, " "))
	}

	return pages
}

// twoSheets writes a workbook of two sheets of 60 and 10 rows, 25 rows a page.
func twoSheets(t *testing.T) string {
	t.Helper()

	return spreadsheet(t,
		sheet{name: "A", columns: 2, rows: 60, layout: pageLayout("A", false, 2000, 2000, 2000, 2000, "", "")},
		sheet{name: "B", columns: 2, rows: 10, layout: pageLayout("B", false, 2000, 2000, 2000, 2000, "", "")},
	)
}

// TestSheetSetup_RepeatRows pins that the first rows are on top of every page of
// every sheet, and once on the first page.
func TestSheetSetup_RepeatRows(t *testing.T) {
	input := twoSheets(t)

	opts := lok.DefaultOptions()
	if got, want := pageStarts(t, convertFixture(t, input, opts), "A0x0", "A1x0", "B0x0"), []string{"A0x0 A1x0", "", "", "B0x0"}; !slices.Equal(got, want) {
		t.Fatalf("without repeated rows, the pages have %q, want %q", got, want)
	}

	opts.RepeatRows = new(2)
	if got, want := pageStarts(t, convertFixture(t, input, opts), "A0x0", "A1x0", "B0x0"), []string{"A0x0 A1x0", "A0x0 A1x0", "A0x0 A1x0", "B0x0"}; !slices.Equal(got, want) {
		t.Errorf("with two repeated rows, the pages have %q, want %q", got, want)
	}

	// More rows than the sheets have repeat nothing.
	opts.RepeatRows = new(1000)
	if got := pdfPageCount(t, convertFixture(t, input, opts)); got != 4 {
		t.Errorf("a thousand repeated rows give %d pages, want 4", got)
	}
}

// TestSheetSetup_RepeatRowsTooLarge pins that repeated rows as tall as a page
// fail: LibreOffice drops rows of the sheet without a word.
func TestSheetSetup_RepeatRowsTooLarge(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.RepeatRows = new(30)

	_, err := lok.Convert(sharedOffice, twoSheets(t), filepath.Join(t.TempDir(), "out.pdf"), opts)
	if !errors.Is(err, lok.ErrRepeatRowsTooLarge) || !strings.Contains(err.Error(), `"A"`) {
		t.Fatalf("Convert() = %v, want ErrRepeatRowsTooLarge naming the sheet", err)
	}
}

// TestSheetSetup_GridAndHeadings pins that both options turn the sheet's own
// setting on and off.
func TestSheetSetup_GridAndHeadings(t *testing.T) {
	layout := func(print string) string {
		return pageLayout("A", false, 2000, 2000, 2000, 2000, `style:print="`+print+`"`, "")
	}
	plain := spreadsheet(t, sheet{name: "A", columns: 2, rows: 3, layout: layout("objects charts drawings zero-values")})
	ruled := spreadsheet(t, sheet{name: "A", columns: 2, rows: 3, layout: layout("grid headers objects charts drawings zero-values")})

	hasHeadings := func(path string) bool {
		return pageStarts(t, path, "B")[0] != ""
	}

	opts := lok.DefaultOptions()
	bare := convertFixture(t, plain, opts)
	full := convertFixture(t, ruled, opts)

	if hasHeadings(bare) || !hasHeadings(full) {
		t.Fatal("the fixtures do not have the headings they should")
	}

	opts.PrintGridlines, opts.PrintHeadings = new(true), new(true)
	if on := convertFixture(t, plain, opts); !slices.Equal(pdfRenderFirstPage(t, on), pdfRenderFirstPage(t, full)) {
		t.Error("the grid and the headings differ from those a workbook sets itself")
	}

	opts.PrintGridlines, opts.PrintHeadings = new(false), new(false)
	if off := convertFixture(t, ruled, opts); !slices.Equal(pdfRenderFirstPage(t, off), pdfRenderFirstPage(t, bare)) {
		t.Error("false does not turn the workbook's own grid and headings off")
	}

	opts = lok.DefaultOptions()
	opts.PrintHeadings = new(true)
	if !strings.Contains(convertText(t, "a.csv", "x,y\n1,2\n", opts), "B") {
		t.Error("a CSV file has no headings")
	}
}

// staleRows are formulas whose stored results are those of other values than
// their cells have. Column A holds 2.
const staleRows = `<row r="1"><c r="A1"><v>2</v></c><c r="B1"><f>A1*3</f><v>999</v></c></row>` +
	`<row r="2"><c r="A2"><v>2</v></c><c r="B2"><f>NOSUCHFUNCTION(A2)</f><v>777</v></c></row>` +
	`<row r="3"><c r="A3"><v>2</v></c><c r="B3"><f>B2+A3</f><v>888</v></c></row>` +
	`<row r="4"><c r="A4"><v>2</v></c><c r="B4"><f>1/(A4-2)</f><v>555</v></c></row>` +
	`<row r="5"><c r="B5"><f t="array" ref="B5">B2*10</f><v>444</v></c></row>`

// staleWorkbook writes an XLSX with the given rows. attributes are those of its
// calculation properties.
func staleWorkbook(t *testing.T, attributes, rows string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "stale.xlsx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	const spreadsheetML = `http://schemas.openxmlformats.org/spreadsheetml/2006/main`

	const relationships = `http://schemas.openxmlformats.org/officeDocument/2006/relationships`

	z := zip.NewWriter(f)
	for _, part := range []struct{ name, content string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + relationships + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + relationships + `/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="` + spreadsheetML + `" xmlns:r="` + relationships + `"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets><calcPr calcId="191029"` + attributes + `/></workbook>`},
		{"xl/worksheets/sheet1.xml", `<worksheet xmlns="` + spreadsheetML + `"><sheetData>` + rows + `</sheetData></worksheet>`},
	} {
		w, err := z.Create(part.name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := w.Write([]byte(part.content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := z.Close(); err != nil {
		t.Fatal(err)
	}

	return path
}

// TestSheetSetup_Recalculate pins that the results are the file's without the
// option, computed again with it or when the file asks for it, and that a
// formula LibreOffice cannot compute keeps the file's. When only the file asks,
// no result turns into an error.
func TestSheetSetup_Recalculate(t *testing.T) {
	tests := []struct {
		name        string
		attributes  string
		recalculate bool
		want        []string
	}{
		{"by default", "", false, []string{"999", "777", "888", "555"}},
		{"asked", "", true, []string{"6", "777", "779", "#DIV/0!", "7770"}},
		{"asked by the file", ` fullCalcOnLoad="1"`, false, []string{"6", "777", "779", "555", "7770"}},
		{"asked by both", ` fullCalcOnLoad="1"`, true, []string{"6", "777", "779", "#DIV/0!", "7770"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.Recalculate = tt.recalculate

			fields := strings.Fields(pdfText(t, convertFixture(t, staleWorkbook(t, tt.attributes, staleRows), opts)))
			for _, want := range tt.want {
				if !slices.Contains(fields, want) {
					t.Errorf("the PDF lacks %q: %q", want, fields)
				}
			}
		})
	}
}

// TestSheetSetup_RecalculateTooManyFailures pins that a workbook that asks for
// the calculation keeps all its results when LibreOffice cannot compute more
// than 2000 of its formulas, and that the option still gives them back.
func TestSheetSetup_RecalculateTooManyFailures(t *testing.T) {
	var rows strings.Builder
	rows.WriteString(`<row r="1"><c r="A1"><v>2</v></c><c r="B1"><f>A1*3</f><v>999</v></c></row>`)
	for row := 2; row <= 2002; row++ {
		fmt.Fprintf(&rows, `<row r="%d"><c r="B%d"><f>NOSUCHFUNCTION(A%d)</f><v>777</v></c></row>`, row, row, row)
	}

	input := staleWorkbook(t, ` fullCalcOnLoad="1"`, rows.String())

	for recalculate, want := range map[bool]string{false: "999", true: "6"} {
		opts := lok.DefaultOptions()
		opts.Recalculate = recalculate

		text := pdfText(t, convertFixture(t, input, opts))
		if fields := strings.Fields(text); !slices.Contains(fields, want) || strings.Contains(text, "#NAME?") {
			t.Errorf("Recalculate %t: the PDF lacks %q or has an error", recalculate, want)
		}
	}
}

// TestCLI_LongRunningSheetSetup pins the codes a caller tells its own mistakes
// by, and that a request does not hand its options to the next one.
func TestCLI_LongRunningSheetSetup(t *testing.T) {
	dir := t.TempDir()
	input := twoSheets(t)

	var requests strings.Builder
	for i, fields := range []string{
		`,"repeatRows":2,"printGridlines":true,"printHeadings":true,"recalculate":true`,
		``,
		`,"repeatRows":30`,
		`,"repeatRows":0`,
		`,"printHeadings":true,"singlePageSheets":true`,
		`,"csvSeparators":"\""`,
	} {
		fmt.Fprintf(&requests, `{"inputPath":%q,"outputPath":%q%s}`+"\n", input, filepath.Join(dir, fmt.Sprintf("%d.pdf", i)), fields)
	}

	cmd := exec.Command(cliBinary(t), "--long-running")
	cmd.Stdin = strings.NewReader(requests.String())

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("lok --long-running failed: %v: %s", err, out)
	}

	var codes []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		var resp longRunningResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("response %q is not JSON: %v", line, err)
		}

		codes = append(codes, resp.Code)
	}

	if want := []string{"", "", "repeat_rows_too_large", "invalid_request", "invalid_request", "invalid_request"}; !slices.Equal(codes, want) {
		t.Fatalf("codes = %q, want %q", codes, want)
	}

	for i, want := range [][]string{{"A0x0 B", "A0x0 B", "A0x0 B", "B"}, {"A0x0", "", "", ""}} {
		path := filepath.Join(dir, fmt.Sprintf("%d.pdf", i))

		got := pageStarts(t, path, "A0x0", "B")
		for page := range got {
			fields := strings.Fields(got[page])
			slices.Sort(fields)
			got[page] = strings.Join(fields, " ")
		}

		if !slices.Equal(got, want) {
			t.Errorf("request %d: the pages have %q, want %q", i, got, want)
		}
	}
}

// TestSheetSetup_ChosenSheets pins that the repeated rows follow the sheets that
// print: they need no room on a sheet that is left out or has no print range, and
// they need some on a hidden one that is named.
func TestSheetSetup_ChosenSheets(t *testing.T) {
	input := twoSheets(t)

	opts := lok.DefaultOptions()
	opts.RepeatRows = new(2)
	opts.Sheets = []string{"A"}
	if got, want := pageStarts(t, convertFixture(t, input, opts), "A0x0", "B0x0"), []string{"A0x0", "A0x0", "A0x0"}; !slices.Equal(got, want) {
		t.Errorf("the pages of one sheet have %q, want %q", got, want)
	}

	opts.PageRanges = "2"
	if got, want := pageStarts(t, convertFixture(t, input, opts), "A0x0", "A1x0"), []string{"A0x0 A1x0"}; !slices.Equal(got, want) {
		t.Errorf("the second page has %q, want %q", got, want)
	}

	// The 30 rows leave no room on sheet A only.
	opts.PageRanges = ""
	opts.RepeatRows = new(30)
	opts.Sheets = []string{"B"}
	if got := pdfPageCount(t, convertFixture(t, input, opts)); got != 1 {
		t.Errorf("a sheet with no row to repeat has %d pages, want 1", got)
	}

	// Sheet A prints nothing when its print range is set to none.
	opts.Sheets = nil
	input = spreadsheet(t,
		sheet{name: "A", columns: 2, rows: 60, layout: pageLayout("A", false, 2000, 2000, 2000, 2000, "", ""), attributes: `table:print="false"`},
		sheet{name: "B", columns: 2, rows: 10, layout: pageLayout("B", false, 2000, 2000, 2000, 2000, "", "")},
	)
	if got := pdfPageCount(t, convertFixture(t, input, opts)); got != 1 {
		t.Errorf("without a print range on sheet A, the PDF has %d pages, want 1", got)
	}
}

// TestSheetSetup_RecalculateChosenSheets pins that a sheet that prints reads the
// new results of one that does not, on ordinary and on single pages.
func TestSheetSetup_RecalculateChosenSheets(t *testing.T) {
	for _, single := range []bool{false, true} {
		opts := lok.DefaultOptions()
		opts.Recalculate = true
		opts.SinglePageSheets = single
		opts.Sheets = []string{"Total"}

		if got, want := sheetCells(t, convertFixture(t, workbook(t, ""), opts)), []string{"1042"}; !slices.Equal(got, want) {
			t.Errorf("single %t: cells %v, want %v", single, got, want)
		}
	}
}

// TestText_PageRanges pins that a page of a text read in another encoding
// exports: its links are looked up in the copy LibreOffice opened.
func TestText_PageRanges(t *testing.T) {
	opts := lok.DefaultOptions()
	opts.PageRanges = "2"

	content := strings.Repeat("caf\xe9;1\n", 100)
	if got := convertText(t, "prices.csv", content, opts); !strings.Contains(got, "café") {
		t.Errorf("the second page has %q", got)
	}
}
