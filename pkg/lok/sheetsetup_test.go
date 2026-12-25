package lok

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateSheetSetup(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		// wantName is the option the error names, empty when opts is valid.
		wantName string
	}{
		{"unset", Options{}, ""},
		{"smallest", Options{RepeatRows: new(1)}, ""},
		{"largest", Options{RepeatRows: new(1048576)}, ""},
		{"no row", Options{RepeatRows: new(0)}, "RepeatRows"},
		{"more rows than a sheet", Options{RepeatRows: new(1048577)}, "RepeatRows"},
		{"rows on single pages", Options{RepeatRows: new(1), SinglePageSheets: true}, "RepeatRows"},
		{"grid on single pages", Options{PrintGridlines: new(true), SinglePageSheets: true}, "PrintGridlines"},
		{"headings on single pages", Options{PrintHeadings: new(true), SinglePageSheets: true}, "PrintHeadings"},
		{"no grid on single pages", Options{PrintGridlines: new(false), PrintHeadings: new(false), SinglePageSheets: true}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePageSetup(tt.opts)
			if tt.wantName == "" {
				if err != nil {
					t.Fatalf("validatePageSetup() = %v, want nil", err)
				}

				return
			}

			if !errors.Is(err, ErrInvalidPageSetup) || !strings.Contains(err.Error(), tt.wantName) {
				t.Fatalf("validatePageSetup() = %v, want ErrInvalidPageSetup naming %s", err, tt.wantName)
			}
		})
	}
}

func TestSheetSetupParameter(t *testing.T) {
	tests := []struct {
		want     string
		opts     Options
		formulas recalculation
	}{
		{"", Options{}, recalculateNone},
		{"0,3,,", Options{RepeatRows: new(3)}, recalculateNone},
		{"0,0,1,0", Options{PrintGridlines: new(true), PrintHeadings: new(false)}, recalculateNone},
		{"1,0,,", Options{}, recalculateAll},
		{"2,0,,", Options{}, recalculateAuto},
		{"1,2,0,1", Options{RepeatRows: new(2), PrintGridlines: new(false), PrintHeadings: new(true)}, recalculateAll},
		{"0,10,,1", Options{RepeatRows: new(10), PrintHeadings: new(true)}, recalculateNone},
	}

	for _, tt := range tests {
		if got := sheetSetupParameter(tt.opts, tt.formulas); got != tt.want {
			t.Errorf("sheetSetupParameter(%+v, %d) = %q, want %q", tt.opts, tt.formulas, got, tt.want)
		}
	}
}

// writeWorkbook writes a zip package with a main part and a sheet.
func writeWorkbook(t *testing.T, name, main, sheet string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	w := zip.NewWriter(f)
	for part, content := range map[string]string{"xl/workbook.xml": main, "xl/worksheets/sheet1.xml": sheet} {
		out, err := w.Create(part)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := out.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestRecalculationFor(t *testing.T) {
	const (
		workbook = `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheets/>`
		asks     = workbook + `<calcPr calcId="191029" fullCalcOnLoad="1"/></workbook>`
		stored   = `<worksheet><sheetData><row r="1"><c r="A1"><f>1+1</f><v>2</v></c></row></sheetData></worksheet>`
	)

	tests := []struct {
		name, file, main, sheet string
		opts                    Options
		want                    recalculation
	}{
		{"asked by the file", "a.xlsx", asks, stored, Options{}, recalculateAuto},
		{"spelled out", "a.XLSM", workbook + `<calcPr fullCalcOnLoad="true"></calcPr></workbook>`, stored, Options{}, recalculateAuto},
		{"refused", "a.xlsx", workbook + `<calcPr fullCalcOnLoad="0"/></workbook>`, stored, Options{}, recalculateNone},
		{"not told", "a.xlsx", workbook + `<calcPr calcId="191029"/></workbook>`, stored, Options{}, recalculateNone},
		{"no calculation properties", "a.xlsx", workbook + `</workbook>`, stored, Options{}, recalculateNone},
		{"broken XML", "a.xlsx", workbook + `<calcPr fullCalc`, stored, Options{}, recalculateNone},
		{"other format", "a.ods", asks, stored, Options{}, recalculateNone},
		{"no stored result", "a.xlsx", asks, `<c r="A1"><f>1+1</f><v></v></c><c r="B1"><f>2</f><v/></c><c r="C1"><v>3</v></c>`, Options{}, recalculateNone},
		{"asked by the caller", "a.ods", workbook, "", Options{Recalculate: true}, recalculateAll},
		{"asked by both", "a.xlsx", asks, stored, Options{Recalculate: true}, recalculateAll},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := recalculationFor(tt.opts, writeWorkbook(t, tt.file, tt.main, tt.sheet)); got != tt.want {
				t.Errorf("recalculationFor() = %d, want %d", got, tt.want)
			}
		})
	}

	t.Run("not a package", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "a.xlsx")
		if err := os.WriteFile(path, []byte("fullCalcOnLoad"), 0o600); err != nil {
			t.Fatal(err)
		}

		if got := recalculationFor(Options{}, path); got != recalculateNone {
			t.Errorf("recalculationFor() = %d, want %d", got, recalculateNone)
		}
	})
}

func TestHasStoredResult(t *testing.T) {
	long := strings.Repeat("x", 200<<10)

	for sheet, want := range map[string]bool{
		"":                                false,
		`<c><f>A1</f><v>0</v></c>`:        true,
		`<c><f>A1</f><v></v></c>`:         false,
		`<c><f>A1</f><v /></c>`:           false,
		"<c><f>A1</f>\n<v>\n</v></c>":     false,
		`<c><f>A1</f></c><c><v>1</v></c>`: false,
		`<c><v>1</v></c>`:                 false,
		`<c t="str"><f t="shared" si="0"/><v>a</v></c>`:      true,
		`<x:c r="A1"><x:f>A1</x:f><x:v>1</x:v></x:c>`:        true,
		`<c><f>"` + long + `"</f><v>1</v></c>`:               true,
		`<c><is><t>` + long + `</t></is></c><c><v>1</v></c>`: false,
		"<c><f\nt=\"array\" ref=\"A1\">A1</f><v\n>1</v></c>": true,
	} {
		if got := hasStoredResult(strings.NewReader(sheet)); got != want {
			t.Errorf("hasStoredResult(%.60q) = %t, want %t", sheet, got, want)
		}
	}
}
