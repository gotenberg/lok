package main

import (
	"encoding/json"
	"flag"
	"slices"
	"testing"

	"github.com/gotenberg/lok/pkg/lok"
)

// TestBuildOptsFromRequest_WatermarkZeros pins that a long-running request
// keeps an absent watermark color or rotation nil, so LibreOffice applies its
// default, and passes an explicit 0 through.
func TestBuildOptsFromRequest_WatermarkZeros(t *testing.T) {
	tests := []struct {
		name string
		line string
		// wantColor and wantAngle are nil when the option must stay unset.
		wantColor *int
		wantAngle *int
	}{
		{"absent", `{}`, nil, nil},
		{"rotation 0", `{"nativeWatermarkRotateAngle":0}`, nil, new(0)},
		{"color 0", `{"nativeWatermarkColor":0}`, new(0), nil},
		{"both set", `{"nativeWatermarkColor":16711680,"nativeWatermarkRotateAngle":450}`, new(0xFF0000), new(450)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req longRunningRequest
			if err := json.Unmarshal([]byte(tt.line), &req); err != nil {
				t.Fatalf("decoding %s: %v", tt.line, err)
			}

			opts := buildOptsFromRequest(req)

			assertOptionalInt(t, "NativeWatermarkColor", opts.NativeWatermarkColor, tt.wantColor)
			assertOptionalInt(t, "NativeWatermarkRotateAngle", opts.NativeWatermarkRotateAngle, tt.wantAngle)
		})
	}
}

// TestSetOptionalInt pins that an optional integer flag stays nil until given,
// takes an explicit 0, and parses hexadecimal like [flag.IntVar].
func TestSetOptionalInt(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want *int
	}{
		{"unset", nil, nil},
		{"zero", []string{"-n", "0"}, new(0)},
		{"hexadecimal", []string{"-n", "0xFF0000"}, new(0xFF0000)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *int

			fs := flag.NewFlagSet("lok", flag.ContinueOnError)
			fs.Func("n", "", setOptionalInt(&got))

			if err := fs.Parse(tt.args); err != nil {
				t.Fatalf("parsing %v: %v", tt.args, err)
			}

			assertOptionalInt(t, "-n", got, tt.want)
		})
	}

	t.Run("invalid", func(t *testing.T) {
		var got *int

		if err := setOptionalInt(&got)("red"); err == nil {
			t.Fatal("expected an error for a non-integer value")
		}

		if got != nil {
			t.Fatalf("got %d after a parse error, want nil", *got)
		}
	})
}

func assertOptionalInt(t *testing.T, name string, got, want *int) {
	t.Helper()

	switch {
	case want == nil && got != nil:
		t.Errorf("%s = %d, want nil", name, *got)
	case want != nil && got == nil:
		t.Errorf("%s = nil, want %d", name, *want)
	case want != nil && *got != *want:
		t.Errorf("%s = %d, want %d", name, *got, *want)
	}
}

// TestBuildOptsFromRequest_Locale pins that a long-running request sets the
// locale, and that an absent one keeps the system locale.
func TestBuildOptsFromRequest_Locale(t *testing.T) {
	for line, want := range map[string]string{`{}`: "", `{"locale":"en-AU"}`: "en-AU"} {
		var req longRunningRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatalf("decoding %s: %v", line, err)
		}

		if got := buildOptsFromRequest(req).Locale; got != want {
			t.Errorf("%s: Locale = %q, want %q", line, got, want)
		}
	}
}

func TestBuildOptsFromRequest_Sheets(t *testing.T) {
	line := `{"sheets":["Budget"],"sheetNumbers":[3],"exportHiddenSheets":true,"keepPageOrientation":true}`

	var req longRunningRequest
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		t.Fatalf("decoding %s: %v", line, err)
	}

	opts := buildOptsFromRequest(req)
	if !slices.Equal(opts.Sheets, []string{"Budget"}) || !slices.Equal(opts.SheetNumbers, []int{3}) {
		t.Errorf("sheets = %q and %v, want Budget and 3", opts.Sheets, opts.SheetNumbers)
	}

	if !opts.ExportHiddenSheets || !opts.KeepPageOrientation {
		t.Errorf("ExportHiddenSheets = %t, KeepPageOrientation = %t, want both", opts.ExportHiddenSheets, opts.KeepPageOrientation)
	}
}

// TestFailure_InvalidLocale pins that an invalid locale is the caller's
// mistake, not a load failure.
func TestFailure_InvalidLocale(t *testing.T) {
	if got := failure(lok.ValidateLocale("en-AU,Batch=false")).Code; got != codeInvalidRequest {
		t.Errorf("code = %q, want %q", got, codeInvalidRequest)
	}
}

// TestBuildOptsFromRequest_PageSetup pins that a long-running request keeps an
// absent margin or page count nil, and passes an explicit 0 through.
func TestBuildOptsFromRequest_PageSetup(t *testing.T) {
	tests := []struct {
		name string
		line string
		// want holds the top, right, bottom and left margins, then the pages
		// across and down.
		want [6]*int
	}{
		{"absent", `{}`, [6]*int{}},
		{"zeros", `{"marginTop":0,"marginRight":0,"marginBottom":0,"marginLeft":0,"fitToPagesWide":0,"fitToPagesTall":0}`, [6]*int{new(0), new(0), new(0), new(0), new(0), new(0)}},
		{"every field", `{"marginTop":1,"marginRight":2,"marginBottom":3,"marginLeft":4,"fitToPagesWide":5,"fitToPagesTall":6}`, [6]*int{new(1), new(2), new(3), new(4), new(5), new(6)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req longRunningRequest
			if err := json.Unmarshal([]byte(tt.line), &req); err != nil {
				t.Fatalf("decoding %s: %v", tt.line, err)
			}

			opts := buildOptsFromRequest(req)

			assertOptionalInt(t, "MarginTop", opts.MarginTop, tt.want[0])
			assertOptionalInt(t, "MarginRight", opts.MarginRight, tt.want[1])
			assertOptionalInt(t, "MarginBottom", opts.MarginBottom, tt.want[2])
			assertOptionalInt(t, "MarginLeft", opts.MarginLeft, tt.want[3])
			assertOptionalInt(t, "FitToPagesWide", opts.FitToPagesWide, tt.want[4])
			assertOptionalInt(t, "FitToPagesTall", opts.FitToPagesTall, tt.want[5])
		})
	}
}

// TestFailure_PageSetup pins the codes of the page setup errors: an option out
// of range is an invalid request, margins too large for the document have their
// own code.
func TestFailure_PageSetup(t *testing.T) {
	for err, want := range map[error]string{
		lok.ErrInvalidPageSetup:   codeInvalidRequest,
		lok.ErrInvalidCSVOptions:  codeInvalidRequest,
		lok.ErrMarginsTooLarge:    codeMarginsTooLarge,
		lok.ErrRepeatRowsTooLarge: codeRowsTooLarge,
		lok.ErrUnknownSheet:       codeUnknownSheet,
	} {
		if got := failure(err).Code; got != want {
			t.Errorf("failure(%v).Code = %q, want %q", err, got, want)
		}
	}
}

// TestBuildOptsFromRequest_SheetSetup pins that a long-running request sets the CSV
// and the sheet options, and leaves the absent ones unset.
func TestBuildOptsFromRequest_SheetSetup(t *testing.T) {
	decode := func(line string) lok.Options {
		var req longRunningRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatalf("decoding %s: %v", line, err)
		}

		return buildOptsFromRequest(req)
	}

	opts := decode(`{}`)
	if opts.CSVSeparators != "" || opts.CSVAsText || opts.RepeatRows != nil || opts.PrintGridlines != nil || opts.PrintHeadings != nil || opts.Recalculate {
		t.Errorf("an empty request sets a sheet option: %+v", opts)
	}

	if opts = decode(`{"hideDocumentFolder":true}`); !opts.HideDocumentFolder {
		t.Error("HideDocumentFolder = false, want true")
	}

	opts = decode(`{"csvSeparators":";\t","csvAsText":true,"repeatRows":2,"printGridlines":true,"printHeadings":false,"recalculate":true}`)
	if opts.CSVSeparators != ";\t" || !opts.CSVAsText || !opts.Recalculate {
		t.Errorf("CSVSeparators, CSVAsText, Recalculate = %q, %t, %t", opts.CSVSeparators, opts.CSVAsText, opts.Recalculate)
	}

	assertOptionalInt(t, "RepeatRows", opts.RepeatRows, new(2))

	if opts.PrintGridlines == nil || !*opts.PrintGridlines || opts.PrintHeadings == nil || *opts.PrintHeadings {
		t.Errorf("PrintGridlines, PrintHeadings = %v, %v, want true, false", opts.PrintGridlines, opts.PrintHeadings)
	}
}

// TestSetOptionalBool pins that a flag alone means true, and that a value it
// cannot read is an error.
func TestSetOptionalBool(t *testing.T) {
	for arg, want := range map[string]bool{"-n": true, "-n=true": true, "-n=false": false} {
		var got *bool

		fs := flag.NewFlagSet("lok", flag.ContinueOnError)
		fs.BoolFunc("n", "", setOptionalBool(&got))

		if err := fs.Parse([]string{arg}); err != nil {
			t.Fatalf("parsing %s: %v", arg, err)
		}

		if got == nil || *got != want {
			t.Errorf("%s = %v, want %t", arg, got, want)
		}
	}

	if err := setOptionalBool(new(*bool))("maybe"); err == nil {
		t.Error("expected an error for a value that is no boolean")
	}
}
