//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/lok/pkg/lok"
)

// TestCSV_ColumnsAreSeparateCells pins that a .csv input loads with its
// separators applied. Without import filter options, LibreOfficeKit puts each
// line in one cell and the commas stay in the text.
func TestCSV_ColumnsAreSeparateCells(t *testing.T) {
	input := testdataPath(t, "contacts.csv")

	text := pdfText(t, convertFixture(t, input, lok.DefaultOptions()))

	for _, want := range []string{"Name", "City", "Qty", "Paris, France", "Café"} {
		if !strings.Contains(text, want) {
			t.Errorf("the PDF text lacks %q:\n%s", want, text)
		}
	}

	for _, unwanted := range []string{"Name,City", "City,Qty", "Alice,", `"`} {
		if strings.Contains(text, unwanted) {
			t.Errorf("the PDF text still carries %q, so the CSV was not split:\n%s", unwanted, text)
		}
	}
}

// TestCSV_UppercaseExtension pins that the extension match ignores the case.
func TestCSV_UppercaseExtension(t *testing.T) {
	data, err := os.ReadFile(testdataPath(t, "contacts.csv"))
	if err != nil {
		t.Fatal(err)
	}

	input := filepath.Join(t.TempDir(), "CONTACTS.CSV")
	if err := os.WriteFile(input, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if text := pdfText(t, convertFixture(t, input, lok.DefaultOptions())); strings.Contains(text, "Name,City") {
		t.Fatalf("the CSV was not split:\n%s", text)
	}
}

// TestCSV_PlainTextIsUnaffected pins that a .txt input never receives the CSV
// token: the Writer text filter reads it as an encoding name.
func TestCSV_PlainTextIsUnaffected(t *testing.T) {
	input := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(input, []byte("Name,City,Qty\nAlice,Paris,3\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if text := pdfText(t, convertFixture(t, input, lok.DefaultOptions())); !strings.Contains(text, "Name,City,Qty") {
		t.Fatalf("the text file was altered:\n%s", text)
	}
}

// TestCSV_FilterOptionsOverride pins that explicit FilterOptions replace the
// default CSV token, here with a semicolon-only separator.
func TestCSV_FilterOptionsOverride(t *testing.T) {
	input := filepath.Join(t.TempDir(), "semi.csv")
	if err := os.WriteFile(input, []byte("a,b;c\n1,2;3\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := lok.DefaultOptions()
	opts.FilterOptions = "59,34,76,1,,0,false,true,true,false"

	if text := pdfText(t, convertFixture(t, input, opts)); !strings.Contains(text, "a,b") {
		t.Fatalf("the comma was treated as a separator despite the override:\n%s", text)
	}
}

// TestCSV_StatedSeparator pins that a first line that names the separator of the
// file does not print, whatever the encoding, and that its separator applies
// unless the options give others.
func TestCSV_StatedSeparator(t *testing.T) {
	tests := []struct {
		name, file, text, separators string
		want                         []string
	}{
		{"semicolon", "text.csv", "sep=;\r\nab;c,d\r\n", "", []string{"ab", "c,d"}},
		{"carriage return", "text.csv", "sep=#\rab#c,d\r", "", []string{"ab", "c,d"}},
		{"quotes", "text.csv", "\"sep=#\"\nab#c,d\n", "", []string{"ab", "c,d"}},
		{"tab-separated", "text.tsv", "sep=;\nab;c\n", "", []string{"ab", "c"}},
		{"other separators", "text.csv", "sep=;\nab;c,d\n", ",", []string{"ab;c", "d"}},
		{"UTF-8 with a mark", "text.csv", "\xef\xbb\xbfsep=#\nab#c,d\n", "", []string{"ab", "c,d"}},
		{"UTF-16", "text.csv", "\xff\xfes\x00e\x00p\x00=\x00#\x00\n\x00a\x00b\x00#\x00c\x00,\x00d\x00", "", []string{"ab", "c,d"}},
		{"Windows-1252", "text.csv", "sep=\xa7\nD\xe9j\xe0\xa7c,d\n", "", []string{"Déjà", "c,d"}},
		{"a value", "text.csv", "sep=1\nab,c\n", "", []string{"sep=1", "ab", "c"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.CSVSeparators = tt.separators
			opts.DisableCalcHeader = true

			// The footer comes first.
			want := append([]string{"Page", "1"}, tt.want...)
			if got := strings.Fields(convertText(t, tt.file, tt.text, opts)); !slices.Equal(got, want) {
				t.Errorf("the PDF text is %q, want %q", got, want)
			}
		})
	}
}

// convertText writes a file of this name and content, converts it, and returns
// the text of the PDF.
func convertText(t *testing.T, name, content string, opts lok.Options) string {
	t.Helper()

	return pdfText(t, convertFixture(t, writeFixture(t, name, content), opts))
}

// TestText_Encodings pins that the letters of a text file print as they are,
// whatever its encoding, with the locale that tells its language when one is
// needed.
func TestText_Encodings(t *testing.T) {
	tests := []struct {
		name, text, locale, want string
	}{
		{"UTF-8", "Pr\xc3\xa9nom,\xc3\x82ge", "", "Prénom|Âge"},
		{"UTF-8 with a mark", "\xef\xbb\xbfPr\xc3\xa9nom,\xc3\x82ge", "", "Prénom|Âge"},
		{"UTF-8 accent far from the start", strings.Repeat("abc,def\n", 9000) + "No\xc3\xabl,\xc3\xa9t\xc3\xa9", "", "Noël|été"},
		{"UTF-16, little endian", "\xff\xfeP\x00r\x00\xe9\x00n\x00o\x00m\x00,\x00\xc2\x00g\x00e\x00", "", "Prénom|Âge"},
		{"UTF-16, big endian", "\xfe\xff\x00P\x00r\x00\xe9\x00n\x00o\x00m\x00,\x00\xc2\x00g\x00e", "", "Prénom|Âge"},
		{"Windows-1252", "D\xe9j\xe0 \xe9t\xe9,\xc2ge", "", "Déjà été|Âge"},
		{"Windows-1252 with a Japanese locale", "D\xe9j\xe0 \xe9t\xe9,\xc2ge", "ja-JP", "Déjà été|Âge"},
		{"Windows-1250", "\xafaba,\x8c\xb9ka", "pl-PL", "Żaba|Śąka"},
		{"Windows-1251, guessed", "\xcf\xf0\xe8\xe2\xe5\xf2, \xec\xee\xe9 \xe4\xf0\xf3\xe3 \xe8 \xf2\xee\xe2\xe0\xf0\xe8\xf9", "", "Привет|мой друг и товарищ"},
		{"Windows-1251", "\xcc\xe8\xf0,\xc4\xee\xec", "ru", "Мир|Дом"},
		// The test image has no Japanese font: these are the Russian letters of
		// Shift_JIS.
		{"Shift_JIS", "\x84\x4d\x84\x79\x84\x82,\x84\x44\x84\x80\x84\x7d", "ja", "Мир|Дом"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.Locale = tt.locale

			for _, name := range []string{"text.csv", "text.txt"} {
				got := convertText(t, name, tt.text, opts)
				for want := range strings.SplitSeq(tt.want, "|") {
					if !strings.Contains(got, want) {
						t.Errorf("%s: the PDF text lacks %q:\n%.300s", name, want, got)
					}
				}
			}
		})
	}
}

// TestCLI_TextCopy pins that the UTF-8 copy of a text file leaves the output
// directory and the profile after each request, failed or not, and that the
// attached source of the PDF does not name it.
func TestCLI_TextCopy(t *testing.T) {
	input := writeFixture(t, "note.txt", strings.Repeat("Caf\xe9 cr\xe8me\n", 200))
	outputs, profile := t.TempDir(), filepath.Join(t.TempDir(), "profile")

	var requests strings.Builder
	want := []string{"", "", "", "", "margins_too_large", "margins_too_large", "save_failed"}
	for i, fields := range []string{
		`"addOriginalDocumentAsStream":true`,
		`"pageRanges":"1-2"`,
		`"pageRanges":"3-4"`,
		`"countPages":true`,
		`"countPages":true,"marginTop":90000`,
		`"marginTop":90000`,
		`"pageRanges":"98-99"`,
	} {
		if !strings.Contains(fields, "countPages") {
			fields += fmt.Sprintf(`,"outputPath":%q`, filepath.Join(outputs, fmt.Sprintf("%d.pdf", i)))
		}

		fmt.Fprintf(&requests, `{"inputPath":%q,%s}`+"\n", input, fields)
	}

	cmd := exec.Command(cliBinary(t), "--long-running", "--user-profile-path", profile)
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

	if !slices.Equal(codes, want) {
		t.Errorf("codes = %q, want %q: %s", codes, want, out)
	}

	for _, dir := range []string{outputs, profile} {
		leftovers, err := filepath.Glob(filepath.Join(dir, "lok-*"))
		if err != nil || len(leftovers) > 0 {
			t.Errorf("%s keeps %v (%v)", dir, leftovers, err)
		}
	}

	pdf, err := os.ReadFile(filepath.Join(outputs, "0.pdf"))
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Contains(pdf, []byte("lok-text")) {
		t.Error("the PDF names the copy")
	}
}

// TestText_ReadOnlyDirectory pins that a directory that takes no copy of the
// text gives an error that tells the path and the reason.
func TestText_ReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("write permission does not bind root")
	}

	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}

	_, err := lok.Convert(sharedOffice, writeFixture(t, "note.txt", "Caf\xe9"), filepath.Join(dir, "out.pdf"), lok.DefaultOptions())
	if !errors.Is(err, lok.ErrSaveFailed) || !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), dir) {
		t.Errorf("Convert() = %v, want ErrSaveFailed with the path and the reason", err)
	}
}

// TestCSV_Separators pins that the separators replace the default ones, and
// that a .tsv file splits on tabs alone.
func TestCSV_Separators(t *testing.T) {
	tests := []struct {
		name, file, separators string
		want, unwanted         []string
	}{
		{"semicolon", "a.csv", ";", []string{"1,50"}, []string{";"}},
		{"bar", "a.csv", "|", []string{"1,50;x"}, []string{"|"}},
		{"tab-separated", "a.tsv", "", []string{"1,50;x|y"}, nil},
		{"tab-separated, with separators", "a.tsv", "|", []string{"1,50;x"}, []string{"|"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := lok.DefaultOptions()
			opts.CSVSeparators = tt.separators

			text := convertText(t, tt.file, "a\tb\n1,50;x|y\tz\n", opts)

			for _, want := range tt.want {
				if !strings.Contains(text, want) {
					t.Errorf("the PDF text lacks %q:\n%s", want, text)
				}
			}

			for _, unwanted := range tt.unwanted {
				if strings.Contains(text, unwanted) {
					t.Errorf("the PDF text carries %q:\n%s", unwanted, text)
				}
			}
		})
	}
}

// TestCSV_AsText pins that the cells print as the file has them, and that
// LibreOffice reads them as numbers and dates otherwise.
func TestCSV_AsText(t *testing.T) {
	const content = "id,00123\nlong,1234567890123456789\nhalf,1/2\npower,1e5\ndate,2026-12-25\nsum,=1+1\nlast,x,y,00456\n"

	cells := []string{"00123", "1234567890123456789", "1/2", "1e5", "2026-12-25", "=1+1", "00456"}

	opts := lok.DefaultOptions()
	if text := convertText(t, "a.csv", content, opts); strings.Contains(text, "00123") {
		t.Errorf("the default keeps the zeros of 00123:\n%s", text)
	}

	opts.CSVAsText = true

	text := convertText(t, "a.csv", content, opts)
	for _, want := range cells {
		if !strings.Contains(text, want) {
			t.Errorf("the PDF text lacks %q:\n%s", want, text)
		}
	}
}
