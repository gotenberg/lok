//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/pdf"

	"github.com/gotenberg/lok/pkg/lok"
)

// TestIconSet_Size pins the size of a conditional format's icons: the height of
// the cell's font, 10 points in icon-set.xlsx, as soffice --convert-to draws
// them. Without the DPI scale the bridge sets, LibreOffice draws them at 2.8
// points. Once LibreOffice stops scaling them in an export, or reads the scale
// some other way, this fails and the bridge must drop it.
//
// The second conversion checks that the first one left LibreOffice as it was.
func TestIconSet_Size(t *testing.T) {
	const dpi = 144

	for _, run := range []string{"first", "second"} {
		t.Run(run, func(t *testing.T) {
			out := convertFixture(t, testdataPath(t, "icon-set.xlsx"), lok.DefaultOptions())

			img, err := openPDF(t, out).RenderPage(context.Background(), 1, pdf.WithRenderDPI(dpi))
			if err != nil {
				t.Fatalf("rendering the first page: %v", err)
			}

			// The icons are the only colored pixels, one above the other.
			bounds := img.Bounds()
			left, right := bounds.Max.X, bounds.Min.X-1
			for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
				for x := bounds.Min.X; x < bounds.Max.X; x++ {
					r, g, b, _ := img.At(x, y).RGBA()
					if max(r, g, b)-min(r, g, b) > 0x4000 {
						left, right = min(left, x), max(right, x)
					}
				}
			}

			// The disc leaves a margin in its icon.
			if width := float64(right-left+1) * 72 / dpi; width < 7.5 || width > 10.5 {
				t.Errorf("the icons are %.1f points wide, want about 10", width)
			}
		})
	}
}
