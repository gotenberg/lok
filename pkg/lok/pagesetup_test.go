package lok

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

// TestValidatePageSetup pins the ranges of the margins and of the fit, and
// that an unset one is not a zero one.
func TestValidatePageSetup(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Options)
		// wantName is the option the error names, empty when opts is valid.
		wantName string
	}{
		{"unset", func(*Options) {}, ""},
		{"zero margins", func(o *Options) {
			o.MarginTop, o.MarginRight, o.MarginBottom, o.MarginLeft = new(0), new(0), new(0), new(0)
		}, ""},
		{"negative top margin", func(o *Options) { o.MarginTop = new(-1) }, "MarginTop"},
		{"negative right margin", func(o *Options) { o.MarginRight = new(-1) }, "MarginRight"},
		{"negative bottom margin", func(o *Options) { o.MarginBottom = new(-1) }, "MarginBottom"},
		{"negative left margin", func(o *Options) { o.MarginLeft = new(-1) }, "MarginLeft"},
		{"smallest fit", func(o *Options) { o.FitToPagesWide, o.FitToPagesTall = new(1), new(1) }, ""},
		{"largest fit", func(o *Options) { o.FitToPagesWide, o.FitToPagesTall = new(32767), new(32767) }, ""},
		{"no page across", func(o *Options) { o.FitToPagesWide = new(0) }, "FitToPagesWide"},
		{"no page down", func(o *Options) { o.FitToPagesTall = new(0) }, "FitToPagesTall"},
		{"too many pages across", func(o *Options) { o.FitToPagesWide = new(32768) }, "FitToPagesWide"},
		{"too many pages down", func(o *Options) { o.FitToPagesTall = new(32768) }, "FitToPagesTall"},
		{"fit on single pages", func(o *Options) { o.FitToPagesTall, o.SinglePageSheets = new(1), true }, "SinglePageSheets"},
		{"margins on single pages", func(o *Options) { o.MarginTop, o.SinglePageSheets = new(1), true }, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := DefaultOptions()
			tt.mutate(&opts)

			err := validatePageSetup(opts)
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

// TestPageSetupParameters pins what the preparation macro reads: nothing when
// no option is set, and a zero margin apart from an unset one.
func TestPageSetupParameters(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(*Options)
		wantMargins string
		wantFit     string
	}{
		{"unset", func(*Options) {}, "", ""},
		{"one zero margin", func(o *Options) { o.MarginRight = new(0) }, ",0,,", ""},
		{"every margin", func(o *Options) {
			o.MarginTop, o.MarginRight, o.MarginBottom, o.MarginLeft = new(1), new(2), new(3), new(4)
		}, "1,2,3,4", ""},
		{"a margin past the macro's integers", func(o *Options) { o.MarginLeft = new(math.MaxInt) }, ",,,10000000", ""},
		{"fit across", func(o *Options) { o.FitToPagesWide = new(2) }, "", "2,0"},
		{"fit down", func(o *Options) { o.FitToPagesTall = new(3) }, "", "0,3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := DefaultOptions()
			tt.mutate(&opts)

			if got := marginsParameter(opts); got != tt.wantMargins {
				t.Errorf("marginsParameter() = %q, want %q", got, tt.wantMargins)
			}

			if got := fitToPagesParameter(opts); got != tt.wantFit {
				t.Errorf("fitToPagesParameter() = %q, want %q", got, tt.wantFit)
			}
		})
	}
}

// TestReadPageSetupReport pins the three lines of the macro's report.
func TestReadPageSetupReport(t *testing.T) {
	for report, want := range map[string]pageSetup{
		"ok\n\n":      {},
		"ok\n1,3\n":   {sheetPages: []int{1, 3}},
		"ok\n\n12":    {pages: 12},
		"ok\n1,3\n12": {sheetPages: []int{1, 3}, pages: 12},
	} {
		got, err := readPageSetupReport(report)
		if err != nil || got.pages != want.pages || !slices.Equal(got.sheetPages, want.sheetPages) {
			t.Errorf("readPageSetupReport(%q) = %v, %v, want %v", report, got, err, want)
		}
	}

	for _, report := range []string{"", "ok\n1,x\n", "ok\n\nx"} {
		if _, err := readPageSetupReport(report); !errors.Is(err, ErrSaveFailed) {
			t.Errorf("readPageSetupReport(%q) = %v, want ErrSaveFailed", report, err)
		}
	}

	if _, err := readPageSetupReport("no room\t21000\t29700\t0\t0\n1\n"); !errors.Is(err, ErrMarginsTooLarge) {
		t.Errorf("readPageSetupReport(no room) = %v, want ErrMarginsTooLarge", err)
	}
}

// TestPageSetupError pins that only a macro that says it finished succeeds.
func TestPageSetupError(t *testing.T) {
	if err := pageSetupError("ok"); err != nil {
		t.Errorf("pageSetupError(ok) = %v, want nil", err)
	}

	err := pageSetupError("no room\t21000\t29700\t-500\t1000")
	if !errors.Is(err, ErrMarginsTooLarge) || !strings.Contains(err.Error(), "210 x 297 mm keeps 0 mm across and 10 mm down") {
		t.Errorf("pageSetupError(no room) = %v, want ErrMarginsTooLarge with the lengths", err)
	}

	err = pageSetupError("no room for rows\tMy sheet")
	if !errors.Is(err, ErrRepeatRowsTooLarge) || !strings.Contains(err.Error(), `"My sheet"`) {
		t.Errorf("pageSetupError(no room for rows) = %v, want ErrRepeatRowsTooLarge naming the sheet", err)
	}

	for report, want := range map[string]string{"drop": "", "keep\t0,1,2,3;1,0,0,0": "0,1,2,3;1,0,0,0"} {
		lost, ok := errors.AsType[*lostResultsError](pageSetupError(report))
		if !ok || lost.kept != want {
			t.Errorf("pageSetupError(%q) = %v, want a lostResultsError that keeps %q", report, lost, want)
		}
	}

	for _, report := range []string{"", "keep", "no room", "no room\ta\tb\tc\td"} {
		if err := pageSetupError(report); !errors.Is(err, ErrSaveFailed) {
			t.Errorf("pageSetupError(%q) = %v, want ErrSaveFailed", report, err)
		}
	}
}
