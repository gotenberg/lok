package lok

import (
	"slices"
	"strings"
)

// metricCompatible maps a font family, in lower case, to the family
// LibreOffice draws in its place with the same metrics, so the line breaks and
// the page count stay the same. The list is the one LibreOfficeKit applies to
// its own missing-font report, in desktop/source/lib/init.cxx.
var metricCompatible = map[string]string{
	"arial":             "liberation sans",
	"arial narrow":      "liberation sans narrow",
	"calibri":           "carlito",
	"cambria":           "caladea",
	"courier new":       "liberation mono",
	"palatino linotype": "p052",
	"symbol":            "opensymbol",
	"times new roman":   "liberation serif",
}

// missingFonts reads the recording the FinishFontTracking macro writes: one
// line per mapping, the requested font, then each font drawn in its place,
// tab-separated, each as "family" or "family/style". It returns the requested
// families no mapping drew with the family itself or a metric-compatible
// replacement, sorted. A family drawn by itself somewhere is installed: other
// mappings of it fall back only for glyphs it lacks.
func missingFonts(mappings string) []string {
	found := map[string]bool{}

	for line := range strings.Lines(mappings) {
		fields := strings.Split(strings.TrimRight(line, "\r\n"), "\t")

		requested := fontFamily(fields[0])
		if requested == "" {
			continue
		}

		found[requested] = found[requested] || drawnAsRequested(requested, fields[1:])
	}

	var missing []string

	for family, ok := range found {
		if !ok {
			missing = append(missing, family)
		}
	}

	slices.Sort(missing)

	return missing
}

// drawnAsRequested reports whether one of the drawn fonts is the requested
// family or its metric-compatible replacement. A document may request a
// ";"-separated list of families, such as "Batang;바탕": drawing any of them
// counts.
func drawnAsRequested(requested string, drawn []string) bool {
	for name := range strings.SplitSeq(requested, ";") {
		name = strings.TrimSpace(name)
		replacement := metricCompatible[strings.ToLower(name)]

		for _, d := range drawn {
			family := fontFamily(d)
			if strings.EqualFold(family, name) || (replacement != "" && strings.EqualFold(family, replacement)) {
				return true
			}
		}
	}

	return false
}

// fontFamily strips the "/style" suffix LibreOffice appends to a font name.
func fontFamily(font string) string {
	family, _, _ := strings.Cut(font, "/")

	return strings.TrimSpace(family)
}
