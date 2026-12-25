package lok

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/lok/pkg/lok/internal/charset"
)

func TestValidateCSVOptions(t *testing.T) {
	tests := []struct {
		name  string
		opts  Options
		valid bool
	}{
		{"unset", Options{}, true},
		{"filter options alone", Options{FilterOptions: "59,34,76"}, true},
		{"separators", Options{CSVSeparators: ";|\t §、", CSVAsText: true}, true},
		{"eight separators", Options{CSVSeparators: "12345678"}, true},
		{"nine separators", Options{CSVSeparators: "123456789"}, false},
		{"double quote", Options{CSVSeparators: `;"`}, false},
		{"line feed", Options{CSVSeparators: "\n"}, false},
		{"carriage return", Options{CSVSeparators: "\r"}, false},
		{"NUL", Options{CSVSeparators: "\x00"}, false},
		{"invalid UTF-8", Options{CSVSeparators: "\xff"}, false},
		{"above the basic plane", Options{CSVSeparators: "😀"}, false},
		{"separators and filter options", Options{CSVSeparators: ";", FilterOptions: "59"}, false},
		{"text and filter options", Options{CSVAsText: true, FilterOptions: "59"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCSVOptions(tt.opts)
			if tt.valid && err != nil || !tt.valid && !errors.Is(err, ErrInvalidCSVOptions) {
				t.Errorf("validateCSVOptions() = %v, want valid %t", err, tt.valid)
			}
		})
	}
}

// TestCSVFilterOptions pins the token of each option, which holds nothing but
// numbers and keywords.
func TestCSVFilterOptions(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		path string
		c    charset.Charset
		want string
	}{
		{"defaults", Options{}, "a.csv", charset.UTF8, DefaultCSVFilterOptions},
		{"not a text", Options{}, "a.csv", charset.Binary, DefaultCSVFilterOptions},
		{"tab-separated", Options{}, "a.TSV", charset.ASCII, "9,34,76,1,,0,false,true,true,false"},
		{"separators", Options{CSVSeparators: ",|、"}, "a.tsv", charset.UTF8BOM, "44/124/12289,34,76,1,,0,false,true,true,false"},
		{"code page", Options{}, "a.csv", charset.Windows1252, "44/59/9,34,1,1,,0,false,true,true,false"},
		{"UTF-16", Options{}, "a.csv", charset.UTF16, "44/59/9,34,65535,1,,0,false,true,true,false"},
		{"guess", Options{}, "a.csv", charset.Unknown, "44/59/9,34,DETECT,1,,0,false,true,true,false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := csvFilterOptions(tt.opts, tt.path, tt.c); got != tt.want {
				t.Errorf("csvFilterOptions() = %q, want %q", got, tt.want)
			}
		})
	}

	text := csvFilterOptions(Options{CSVAsText: true}, "a.csv", charset.UTF8)
	if !strings.HasPrefix(text, "44/59/9,34,76,1,1/2/2/2/3/2/") || !strings.HasSuffix(text, "/16384/2,0,false,true,true,false") {
		t.Errorf("csvFilterOptions() of texts = %.40q...%q", text, text[len(text)-40:])
	}
}

// TestReadText pins which files are converted, and that the copy goes in the
// given directory and is removed.
func TestReadText(t *testing.T) {
	tests := []struct {
		name, file, content string
		opts                Options
		wantCopy            string
		wantFilter          string
	}{
		{"accents in UTF-8", "a.txt", "é", Options{}, "\xef\xbb\xbfé", ""},
		{"accents in Windows-1252", "A.TXT", "\xe9t\xe9", Options{}, "\xef\xbb\xbfété", ""},
		{"code page of the locale", "a.txt", "\xcc", Options{Locale: "ru"}, "\xef\xbb\xbfМ", ""},
		{"ASCII", "a.txt", "e", Options{}, "", ""},
		{"byte order mark", "a.txt", "\xef\xbb\xbfé", Options{}, "", ""},
		{"unknown", "a.txt", "\xcf\xf0\xe8", Options{}, "", ""},
		{"filter options", "a.txt", "\xe9t\xe9", Options{FilterOptions: "x"}, "", "x"},
		{"other format", "a.docx", "\xe9t\xe9", Options{}, "", ""},
		{"CSV", "a.csv", "\xe9t\xe9", Options{}, "", "44/59/9,34,1,1,,0,false,true,true,false"},
		{"CSV with filter options", "a.csv", "\xe9t\xe9", Options{FilterOptions: "x"}, "", "x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(t.TempDir(), tt.file)
			if err := os.WriteFile(input, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}

			path, opts, remove, err := readText(input, dir, tt.opts)
			if err != nil {
				t.Fatalf("readText: %v", err)
			}

			if opts.FilterOptions != tt.wantFilter {
				t.Errorf("FilterOptions = %q, want %q", opts.FilterOptions, tt.wantFilter)
			}

			if tt.wantCopy == "" {
				if path != input {
					t.Errorf("path = %q, want the input", path)
				}
			} else {
				content, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}

				if string(content) != tt.wantCopy || filepath.Dir(path) != dir {
					t.Errorf("copy %q = %q, want %q in %q", path, content, tt.wantCopy, dir)
				}
			}

			remove()

			if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
				t.Errorf("files left: %v, %v", left, err)
			}
		})
	}

	t.Run("missing input", func(t *testing.T) {
		_, _, _, err := readText(filepath.Join(t.TempDir(), "a.csv"), t.TempDir(), Options{})
		if !errors.Is(err, ErrLoadFailed) {
			t.Errorf("readText() = %v, want ErrLoadFailed", err)
		}
	})

	t.Run("no room for the copy", func(t *testing.T) {
		input := filepath.Join(t.TempDir(), "a.txt")
		if err := os.WriteFile(input, []byte("é"), 0o600); err != nil {
			t.Fatal(err)
		}

		_, _, _, err := readText(input, filepath.Join(t.TempDir(), "missing"), Options{})
		if !errors.Is(err, ErrSaveFailed) {
			t.Errorf("readText() = %v, want ErrSaveFailed", err)
		}
	})
}
