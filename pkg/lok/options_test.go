package lok

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestDefaultOptions(t *testing.T) {
	opts := DefaultOptions()

	checks := []struct {
		name string
		got  any
		want any
	}{
		{"ExportFormFields", opts.ExportFormFields, false},
		{"ReduceImageResolution", opts.ReduceImageResolution, true},
		{"ExportBookmarks", opts.ExportBookmarks, true},
		{"Quality", opts.Quality, 90},
		{"MaxImageResolution", opts.MaxImageResolution, 300},
		{"InitialPage", opts.InitialPage, 1},
		{"Zoom", opts.Zoom, 100},
		{"UseTransitionEffects", opts.UseTransitionEffects, true},
		{"DisplayPDFDocumentTitle", opts.DisplayPDFDocumentTitle, true},
		{"OpenBookmarkLevels", opts.OpenBookmarkLevels, -1},
		{"Landscape", opts.Landscape, false},
		{"Password", opts.Password, ""},
		{"PageRanges", opts.PageRanges, ""},
		{"PaperFormat", int(opts.PaperFormat), -1},
		{"EnableMacros", opts.EnableMacros, false},
		{"NativeWatermarkColor", opts.NativeWatermarkColor, (*int)(nil)},
		{"NativeWatermarkRotateAngle", opts.NativeWatermarkRotateAngle, (*int)(nil)},
	}

	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
		}
	}
}

// TestBuildFilterOptions_SendsEveryValue pins that every bool and int reaches
// LibreOffice, defaults included: its own defaults differ from lok's for
// ExportNotes and IsSkipEmptyPages.
func TestBuildFilterOptions_SendsEveryValue(t *testing.T) {
	props := parseFilterJSON(t, BuildFilterOptions(DefaultOptions()))

	wants := []struct {
		name  string
		typ   string
		value any
	}{
		{"ExportFormFields", "boolean", false},
		{"AllowDuplicateFieldNames", "boolean", false},
		{"ExportBookmarks", "boolean", true},
		{"ExportBookmarksToPDFDestination", "boolean", false},
		{"ExportPlaceholders", "boolean", false},
		{"ExportNotes", "boolean", false},
		{"ExportNotesPages", "boolean", false},
		{"ExportOnlyNotesPages", "boolean", false},
		{"ExportNotesInMargin", "boolean", false},
		{"ConvertOOoTargetToPDFTarget", "boolean", false},
		{"ExportLinksRelativeFsys", "boolean", false},
		{"ExportHiddenSlides", "boolean", false},
		{"IsSkipEmptyPages", "boolean", false},
		{"IsAddStream", "boolean", false},
		{"SinglePageSheets", "boolean", false},
		{"UseLosslessCompression", "boolean", false},
		{"ReduceImageResolution", "boolean", true},
		{"PDFUACompliance", "boolean", false},
		{"UseTaggedPDF", "boolean", false},
		{"EmbedStandardFonts", "boolean", false},
		{"FirstPageOnLeft", "boolean", false},
		{"ResizeWindowToInitialPage", "boolean", false},
		{"CenterWindow", "boolean", false},
		{"OpenInFullScreenMode", "boolean", false},
		{"DisplayPDFDocumentTitle", "boolean", true},
		{"HideViewerMenubar", "boolean", false},
		{"HideViewerToolbar", "boolean", false},
		{"HideViewerWindowControls", "boolean", false},
		{"UseTransitionEffects", "boolean", true},
		{"Quality", "long", float64(90)},
		{"MaxImageResolution", "long", float64(300)},
		{"SelectPdfVersion", "long", float64(0)},
		{"InitialView", "long", float64(0)},
		{"InitialPage", "long", float64(1)},
		{"Magnification", "long", float64(0)},
		{"Zoom", "long", float64(100)},
		{"PageLayout", "long", float64(0)},
		{"OpenBookmarkLevels", "long", float64(-1)},
	}

	for _, w := range wants {
		assertProp(t, props, w.name, w.typ, w.value)
	}

	if len(props) != len(wants) {
		t.Fatalf("got %d properties, want %d: %v", len(props), len(wants), props)
	}
}

func TestBuildFilterOptions_SingleBool(t *testing.T) {
	opts := DefaultOptions()
	opts.ExportNotes = true

	result := BuildFilterOptions(opts)
	props := parseFilterJSON(t, result)

	assertProp(t, props, "ExportNotes", "boolean", true)
}

func TestBuildFilterOptions_PageRanges(t *testing.T) {
	opts := DefaultOptions()
	opts.PageRanges = "1-3,5"

	result := BuildFilterOptions(opts)
	props := parseFilterJSON(t, result)

	assertProp(t, props, "PageRange", "string", "1-3,5")
}

func TestBuildFilterOptions_TrickyNames(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(*Options)
		unoName  string
		unoType  string
		unoValue any
	}{
		{
			name:     "ExportBookmarksToPdfDestination",
			mutate:   func(o *Options) { o.ExportBookmarksToPdfDestination = true },
			unoName:  "ExportBookmarksToPDFDestination",
			unoType:  "boolean",
			unoValue: true,
		},
		{
			name:     "ConvertOooTargetToPdfTarget",
			mutate:   func(o *Options) { o.ConvertOooTargetToPdfTarget = true },
			unoName:  "ConvertOOoTargetToPDFTarget",
			unoType:  "boolean",
			unoValue: true,
		},
		{
			name:     "SkipEmptyPages",
			mutate:   func(o *Options) { o.SkipEmptyPages = true },
			unoName:  "IsSkipEmptyPages",
			unoType:  "boolean",
			unoValue: true,
		},
		{
			name:     "AddOriginalDocumentAsStream",
			mutate:   func(o *Options) { o.AddOriginalDocumentAsStream = true },
			unoName:  "IsAddStream",
			unoType:  "boolean",
			unoValue: true,
		},
		{
			name:     "LosslessImageCompression",
			mutate:   func(o *Options) { o.LosslessImageCompression = true },
			unoName:  "UseLosslessCompression",
			unoType:  "boolean",
			unoValue: true,
		},
		{
			name:     "PageRanges",
			mutate:   func(o *Options) { o.PageRanges = "2-4" },
			unoName:  "PageRange",
			unoType:  "string",
			unoValue: "2-4",
		},
		{
			name:     "NativeWatermarkText",
			mutate:   func(o *Options) { o.NativeWatermarkText = "DRAFT" },
			unoName:  "Watermark",
			unoType:  "string",
			unoValue: "DRAFT",
		},
		{
			name:     "NativeWatermarkColor",
			mutate:   func(o *Options) { o.NativeWatermarkColor = new(0xFF0000) },
			unoName:  "WatermarkColor",
			unoType:  "long",
			unoValue: float64(0xFF0000),
		},
		{
			name:     "NativeWatermarkFontHeight",
			mutate:   func(o *Options) { o.NativeWatermarkFontHeight = 48 },
			unoName:  "WatermarkFontHeight",
			unoType:  "long",
			unoValue: float64(48),
		},
		{
			name:     "NativeWatermarkRotateAngle",
			mutate:   func(o *Options) { o.NativeWatermarkRotateAngle = new(450) },
			unoName:  "WatermarkRotateAngle",
			unoType:  "long",
			unoValue: float64(450),
		},
		{
			name:     "NativeWatermarkFontName",
			mutate:   func(o *Options) { o.NativeWatermarkFontName = "DejaVu Sans" },
			unoName:  "WatermarkFontName",
			unoType:  "string",
			unoValue: "DejaVu Sans",
		},
		{
			name:     "NativeTiledWatermarkText",
			mutate:   func(o *Options) { o.NativeTiledWatermarkText = "DRAFT" },
			unoName:  "TiledWatermark",
			unoType:  "string",
			unoValue: "DRAFT",
		},
		{
			name:     "PDFVersion",
			mutate:   func(o *Options) { o.PDFVersion = 2 },
			unoName:  "SelectPdfVersion",
			unoType:  "long",
			unoValue: float64(2),
		},
		{
			name:     "PDFUniversalAccess",
			mutate:   func(o *Options) { o.PDFUniversalAccess = true },
			unoName:  "PDFUACompliance",
			unoType:  "boolean",
			unoValue: true,
		},
		{
			name:     "PageLayout",
			mutate:   func(o *Options) { o.PageLayout = 3 },
			unoName:  "PageLayout",
			unoType:  "long",
			unoValue: float64(3),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := DefaultOptions()
			tt.mutate(&opts)

			result := BuildFilterOptions(opts)
			props := parseFilterJSON(t, result)

			assertProp(t, props, tt.unoName, tt.unoType, tt.unoValue)
		})
	}
}

func TestBuildFilterOptions_Quality(t *testing.T) {
	opts := DefaultOptions()
	opts.Quality = 50

	result := BuildFilterOptions(opts)
	props := parseFilterJSON(t, result)

	assertProp(t, props, "Quality", "long", float64(50))
}

func TestBuildFilterOptions_PDFVersion(t *testing.T) {
	opts := DefaultOptions()
	opts.PDFVersion = 1

	result := BuildFilterOptions(opts)
	props := parseFilterJSON(t, result)

	assertProp(t, props, "SelectPdfVersion", "long", float64(1))
}

func TestBuildFilterOptions_TaggedPdf(t *testing.T) {
	for name, mutate := range map[string]func(*Options){
		"TaggedPdf":          func(o *Options) { o.TaggedPdf = true },
		"PDFUniversalAccess": func(o *Options) { o.PDFUniversalAccess = true },
	} {
		t.Run(name, func(t *testing.T) {
			opts := DefaultOptions()
			mutate(&opts)

			assertProp(t, parseFilterJSON(t, BuildFilterOptions(opts)), "UseTaggedPDF", "boolean", true)
		})
	}
}

func TestBuildFilterOptions_EmbedStandardFonts(t *testing.T) {
	opts := DefaultOptions()
	opts.EmbedStandardFonts = true

	assertProp(t, parseFilterJSON(t, BuildFilterOptions(opts)), "EmbedStandardFonts", "boolean", true)
}

func TestBuildFilterOptions_Watermark(t *testing.T) {
	opts := DefaultOptions()
	opts.NativeWatermarkText = "CONFIDENTIAL"

	result := BuildFilterOptions(opts)
	props := parseFilterJSON(t, result)

	assertProp(t, props, "Watermark", "string", "CONFIDENTIAL")

	if _, ok := props["TiledWatermark"]; ok {
		t.Error("NativeWatermarkText must not set TiledWatermark")
	}
}

// TestBuildFilterOptions_WatermarkZeros pins that a nil watermark color or
// rotation keeps LibreOffice's default, while a pointer to 0 reaches it as
// black or horizontal text. A font height of 0 stays out: LibreOffice fits the
// text to the page only when the property is absent.
func TestBuildFilterOptions_WatermarkZeros(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Options)
		unoName string
		// want is nil when the property must be absent.
		want any
	}{
		{"color nil", func(*Options) {}, "WatermarkColor", nil},
		{"color 0", func(o *Options) { o.NativeWatermarkColor = new(0) }, "WatermarkColor", float64(0)},
		{"rotation nil", func(*Options) {}, "WatermarkRotateAngle", nil},
		{"rotation 0", func(o *Options) { o.NativeWatermarkRotateAngle = new(0) }, "WatermarkRotateAngle", float64(0)},
		{"font height 0", func(o *Options) { o.NativeWatermarkFontHeight = 0 }, "WatermarkFontHeight", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.NativeWatermarkText = "DRAFT"
			tt.mutate(&opts)

			props := parseFilterJSON(t, BuildFilterOptions(opts))

			if tt.want == nil {
				if prop, ok := props[tt.unoName]; ok {
					t.Fatalf("%s = %v, want it absent", tt.unoName, prop)
				}
				return
			}

			assertProp(t, props, tt.unoName, "long", tt.want)
		})
	}
}

func TestBuildFilterOptions_AllOptions(t *testing.T) {
	opts := Options{
		PageRanges:                      "1-5",
		ExportFormFields:                true,
		AllowDuplicateFieldNames:        true,
		ExportBookmarks:                 false,
		ExportBookmarksToPdfDestination: true,
		ExportPlaceholders:              true,
		ExportNotes:                     true,
		ExportNotesPages:                true,
		ExportOnlyNotesPages:            true,
		ExportNotesInMargin:             true,
		ConvertOooTargetToPdfTarget:     true,
		ExportLinksRelativeFsys:         true,
		ExportHiddenSlides:              true,
		SkipEmptyPages:                  true,
		AddOriginalDocumentAsStream:     true,
		SinglePageSheets:                true,
		LosslessImageCompression:        true,
		Quality:                         50,
		ReduceImageResolution:           false,
		MaxImageResolution:              150,
		PDFVersion:                      2,
		PDFUniversalAccess:              true,
		NativeWatermarkText:             "DRAFT",
		InitialView:                     1,
		InitialPage:                     3,
		Magnification:                   2,
		Zoom:                            75,
		PageLayout:                      1,
		FirstPageOnLeft:                 true,
		ResizeWindowToInitialPage:       true,
		CenterWindow:                    true,
		OpenInFullScreenMode:            true,
		DisplayPDFDocumentTitle:         true,
		HideViewerMenubar:               true,
		HideViewerToolbar:               true,
		HideViewerWindowControls:        true,
		UseTransitionEffects:            false,
		OpenBookmarkLevels:              3,
	}

	result := BuildFilterOptions(opts)
	props := parseFilterJSON(t, result)

	// Verify a representative set of properties.
	assertProp(t, props, "PageRange", "string", "1-5")
	assertProp(t, props, "ExportFormFields", "boolean", true)
	assertProp(t, props, "ReduceImageResolution", "boolean", false)
	assertProp(t, props, "ExportBookmarks", "boolean", false)
	assertProp(t, props, "IsSkipEmptyPages", "boolean", true)
	assertProp(t, props, "UseLosslessCompression", "boolean", true)
	assertProp(t, props, "IsAddStream", "boolean", true)
	assertProp(t, props, "SelectPdfVersion", "long", float64(2))
	assertProp(t, props, "PDFUACompliance", "boolean", true)
	assertProp(t, props, "Watermark", "string", "DRAFT")
	assertProp(t, props, "UseTransitionEffects", "boolean", false)
	assertProp(t, props, "OpenBookmarkLevels", "long", float64(3))
	assertProp(t, props, "Quality", "long", float64(50))
	assertProp(t, props, "Zoom", "long", float64(75))

	// Landscape, Password, UpdateIndexes must not appear.
	for _, excluded := range []string{"Landscape", "Password", "UpdateIndexes"} {
		if _, ok := props[excluded]; ok {
			t.Errorf("excluded field %q should not be in filter options", excluded)
		}
	}
}

// TestBuildFilterOptions_OnlyNotesPages pins that the notes pages alone export
// without ExportNotesPages, which LibreOffice needs to export any.
func TestBuildFilterOptions_OnlyNotesPages(t *testing.T) {
	opts := DefaultOptions()
	opts.ExportOnlyNotesPages = true

	props := parseFilterJSON(t, BuildFilterOptions(opts))
	assertProp(t, props, "ExportOnlyNotesPages", "boolean", true)
	assertProp(t, props, "ExportNotesPages", "boolean", true)
}

// parseFilterJSON unmarshals the filter options JSON string into a map.
func parseFilterJSON(t *testing.T, s string) map[string]map[string]any {
	t.Helper()

	if s == "" {
		t.Fatal("expected non-empty filter options JSON")
	}

	var props map[string]map[string]any
	if err := json.Unmarshal([]byte(s), &props); err != nil {
		t.Fatalf("failed to parse filter JSON: %v\nraw: %s", err, s)
	}

	return props
}

// assertProp checks that a UNO property has the expected type and value.
func assertProp(t *testing.T, props map[string]map[string]any, name, typ string, value any) {
	t.Helper()

	prop, ok := props[name]
	if !ok {
		t.Fatalf("missing property %q", name)
	}

	if prop["type"] != typ {
		t.Errorf("%s: type = %v, want %v", name, prop["type"], typ)
	}

	if prop["value"] != value {
		t.Errorf("%s: value = %v (%T), want %v (%T)", name, prop["value"], prop["value"], value, value)
	}
}

func TestResolveGeometry_None(t *testing.T) {
	if g := resolveGeometry(DefaultOptions()); g != (geometry{}) {
		t.Fatalf("expected no geometry for default options, got %+v", g)
	}
}

func TestResolveGeometry_Landscape(t *testing.T) {
	opts := DefaultOptions()
	opts.Landscape = true

	g := resolveGeometry(opts)
	if !g.landscape {
		t.Fatalf("expected landscape geometry, got %+v", g)
	}

	if g.width != 0 || g.height != 0 {
		t.Errorf("expected no explicit size, got %dx%d", g.width, g.height)
	}
}

func TestResolveGeometry_PaperFormat(t *testing.T) {
	opts := DefaultOptions()
	opts.PaperFormat = PaperFormatA4

	g := resolveGeometry(opts)
	if g.width != 21000 || g.height != 29700 {
		t.Errorf("A4 portrait = %dx%d, want 21000x29700", g.width, g.height)
	}

	if g.landscape {
		t.Error("expected portrait orientation")
	}
}

func TestResolveGeometry_PaperFormatLandscape(t *testing.T) {
	opts := DefaultOptions()
	opts.PaperFormat = PaperFormatA4
	opts.Landscape = true

	g := resolveGeometry(opts)
	if g.width != 29700 || g.height != 21000 {
		t.Errorf("A4 landscape = %dx%d, want 29700x21000", g.width, g.height)
	}
}

// TestResolveGeometry_KeepPageOrientation pins that the pages keep their
// orientation only with a paper to turn, and that Landscape wins.
func TestResolveGeometry_KeepPageOrientation(t *testing.T) {
	opts := DefaultOptions()
	opts.KeepPageOrientation = true

	if g := resolveGeometry(opts); g != (geometry{}) {
		t.Errorf("without a paper: got %+v, want no geometry", g)
	}

	opts.PaperFormat = PaperFormatA4
	if g := resolveGeometry(opts); g != (geometry{width: 21000, height: 29700, keepOrientation: true}) {
		t.Errorf("with A4: got %+v", g)
	}

	opts.Landscape = true
	if g := resolveGeometry(opts); g != (geometry{landscape: true, width: 29700, height: 21000}) {
		t.Errorf("with A4 and landscape: got %+v", g)
	}
}

func TestResolveGeometry_CustomSize(t *testing.T) {
	opts := DefaultOptions()
	opts.PaperFormat = PaperFormatUser
	opts.PaperWidth = 10000
	opts.PaperHeight = 20000

	g := resolveGeometry(opts)
	if g.width != 10000 || g.height != 20000 {
		t.Errorf("custom = %dx%d, want 10000x20000", g.width, g.height)
	}
}

func TestPaperFormatDimensions(t *testing.T) {
	if w, h := paperFormatDimensions(PaperFormatLetter); w != 21590 || h != 27940 {
		t.Errorf("Letter = %dx%d, want 21590x27940", w, h)
	}

	if w, h := paperFormatDimensions(PaperFormatUser); w != 0 || h != 0 {
		t.Errorf("User = %dx%d, want 0x0", w, h)
	}
}

func TestBuildLoadOptions_Defaults(t *testing.T) {
	result := BuildLoadOptions(DefaultOptions())
	if result != "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=3" {
		t.Fatalf("expected Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=3 for defaults, got: %s", result)
	}
}

// TestBuildLoadOptions_PasswordIsNotALoadOption pins that the password never
// reaches the load options: LibreOfficeKit ignores it there and hands the
// leftover string to the import filter.
func TestBuildLoadOptions_PasswordIsNotALoadOption(t *testing.T) {
	opts := DefaultOptions()
	opts.Password = "secret"

	// Batch would make the load silent and skip the password request.
	if result := BuildLoadOptions(opts); result != "EnableMacrosExecution=true,MacroSecurityLevel=3" {
		t.Fatalf("expected only the macro keys, got: %s", result)
	}
}

func TestBuildLoadOptions_EnableMacros(t *testing.T) {
	opts := DefaultOptions()
	opts.EnableMacros = true

	result := BuildLoadOptions(opts)
	if result != "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=0" {
		t.Fatalf("expected Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=0, got: %s", result)
	}
}

func TestBuildLoadOptions_FilterOptions(t *testing.T) {
	cases := []struct {
		name  string
		build func() Options
		want  string
	}{
		{"none", DefaultOptions, "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=3"},
		{"password", func() Options {
			o := DefaultOptions()
			o.Password = "secret"

			return o
		}, "EnableMacrosExecution=true,MacroSecurityLevel=3"},
		{"macros", func() Options {
			o := DefaultOptions()
			o.EnableMacros = true

			return o
		}, "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=0"},
		{"csv", func() Options {
			o := DefaultOptions()
			o.FilterOptions = DefaultCSVFilterOptions

			return o
		}, "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=3," + DefaultCSVFilterOptions},
		{"csv and password", func() Options {
			o := DefaultOptions()
			o.Password = "secret"
			o.FilterOptions = DefaultCSVFilterOptions

			return o
		}, "EnableMacrosExecution=true,MacroSecurityLevel=3," + DefaultCSVFilterOptions},
		{"filter options cannot lower the macro level", func() Options {
			o := DefaultOptions()
			o.FilterOptions = "EnableMacrosExecution=true,MacroSecurityLevel=0"

			return o
		}, "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=3,EnableMacrosExecution=true,MacroSecurityLevel=0"},
		{"locale", func() Options {
			o := DefaultOptions()
			o.Locale = "en-AU"

			return o
		}, "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=3,Language=en-AU"},
		{"filter options cannot override the locale", func() Options {
			o := DefaultOptions()
			o.Locale = "en-AU"
			o.FilterOptions = "Language=de-DE"

			return o
		}, "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=3,Language=en-AU,Language=de-DE"},
		{"all", func() Options {
			o := DefaultOptions()
			o.EnableMacros = true
			o.Locale = "de-DE"
			o.FilterOptions = DefaultCSVFilterOptions

			return o
		}, "Batch=true,EnableMacrosExecution=true,MacroSecurityLevel=0,Language=de-DE," + DefaultCSVFilterOptions},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := BuildLoadOptions(c.build()); got != c.want {
				t.Fatalf("BuildLoadOptions() = %q, want %q", got, c.want)
			}
		})
	}
}

// TestBuildLoadOptions_KnownKeysStayExtractable mirrors LibreOfficeKit's
// extractParameter: the keys it consumes must come out and leave the filter
// token, commas included, intact.
func TestBuildLoadOptions_KnownKeysStayExtractable(t *testing.T) {
	opts := DefaultOptions()
	opts.EnableMacros = true
	opts.Locale = "zh-Hans-CN"
	opts.FilterOptions = DefaultCSVFilterOptions

	rest := BuildLoadOptions(opts)
	for _, key := range []string{"Batch", "MacroSecurityLevel", "EnableMacrosExecution", "Language"} {
		rest = extractParameter(rest, key)
	}

	if rest != DefaultCSVFilterOptions {
		t.Fatalf("remaining options = %q, want %q", rest, DefaultCSVFilterOptions)
	}
}

// extractParameter reproduces desktop::extractParameter from LibreOffice's
// desktop/source/lib/init.cxx and returns the options without the parameter.
func extractParameter(options, name string) string {
	prefix := name + "="
	if strings.HasPrefix(options, prefix) {
		if i := strings.Index(options[len(prefix):], ","); i >= 0 {
			return options[len(prefix)+i+1:]
		}

		return ""
	}

	idx := strings.Index(options, ","+prefix)
	if idx < 0 {
		return options
	}

	start := idx + len(prefix) + 1
	if i := strings.Index(options[start:], ","); i >= 0 {
		return options[:idx] + options[start+i:]
	}

	return options[:idx]
}

// TestLoadParameter mirrors where LibreOfficeKit's extractParameter looks
// for a key: at the start of the options, or right after a comma, and the
// first occurrence wins.
func TestLoadParameter(t *testing.T) {
	for _, tc := range []struct {
		options string
		value   string
		found   bool
	}{
		{"", "", false},
		{"EnableMacrosExecution=true", "true", true},
		{"Batch=true,EnableMacrosExecution=false", "false", true},
		{"EnableMacrosExecution=true,EnableMacrosExecution=false", "true", true},
		{"Batch=true", "", false},
		{"XEnableMacrosExecution=true", "", false},
		{"Batch=true,FilterEnableMacrosExecution=true", "", false},
	} {
		value, found := loadParameter(tc.options, "EnableMacrosExecution")
		if value != tc.value || found != tc.found {
			t.Errorf("loadParameter(%q) = %q, %t, want %q, %t", tc.options, value, found, tc.value, tc.found)
		}
	}
}

// TestDocumentMacrosRun pins which loads let the document's macros run, the
// ones after which lok processes the queued load event.
func TestDocumentMacrosRun(t *testing.T) {
	for _, tc := range []struct {
		options string
		want    bool
	}{
		{"", false},
		{documentMacrosOff, false},
		{documentMacrosOn, true},
		{"Batch=true," + documentMacrosOn + ",Language=fr", true},
		{"EnableMacrosExecution=false,MacroSecurityLevel=0", false},
		{"EnableMacrosExecution=true", true},
		{"MacroSecurityLevel=3,EnableMacrosExecution=true", false},
		{BuildLoadOptions(DefaultOptions()), false},
		{BuildLoadOptions(Options{EnableMacros: true}), true},
	} {
		if got := documentMacrosRun(tc.options); got != tc.want {
			t.Errorf("documentMacrosRun(%q) = %t, want %t", tc.options, got, tc.want)
		}
	}
}

// TestValidateLocale pins the language tags lok accepts, and that nothing
// able to add a load option gets through.
func TestValidateLocale(t *testing.T) {
	for _, locale := range []string{"", "fr", "en-AU", "de-DE", "es-419", "zh-Hans", "zh-Hans-CN", "ast-ES"} {
		if err := ValidateLocale(locale); err != nil {
			t.Errorf("ValidateLocale(%q) = %v, want nil", locale, err)
		}
	}

	for _, locale := range []string{"e", "english", "en_AU", "en-AU,Batch=false", "en-AU=", " en-AU", "en-AU ", "en-", "en-A", "en-1234", "de-DE-1996", "x-private"} {
		if err := ValidateLocale(locale); !errors.Is(err, ErrInvalidLocale) {
			t.Errorf("ValidateLocale(%q) = %v, want ErrInvalidLocale", locale, err)
		}
	}
}
