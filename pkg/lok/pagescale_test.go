package lok

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// revisePDF writes the PDF of objects, applies revise to its path, and returns
// what the file holds then.
func revisePDF(t *testing.T, objects []string, revise func(path string) error) string {
	t.Helper()

	order := make([]int, len(objects))
	for i := range order {
		order[i] = i + 1
	}

	path := filepath.Join(t.TempDir(), "document.pdf")
	if err := os.WriteFile(path, []byte(testPDF(objects, order...)), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := revise(path); err != nil {
		t.Fatalf("revise: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(got)
}

// inOrder reports the first of want that text does not hold after the others.
func inOrder(text string, want []string) (missing string, ok bool) {
	for _, w := range want {
		_, after, found := strings.Cut(text, w)
		if !found {
			return w, false
		}

		text = after
	}

	return "", true
}

// TestFitPages pins what follows a page that shrinks: the boxes, the content,
// the annotations, the destinations and the figures of the tags. A 720 x 360
// page takes half its size on a 360 x 360 paper, and moves up by 90.
func TestFitPages(t *testing.T) {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R/OpenAction[3 0 R /XYZ null 40 0]/Dests<</a[3 0 R/FitR 0 0 720 360]/b[3 0 R/FitH 40]/c[3 0 R/FitBV 40]/d[3 0 R/Fit]/e[4 0 R/XYZ 10 20 0]>>>>",
		"<</Type/Pages/Kids[ 3 0 R 4 0 R ]/Count 2>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 720 360]/Annots[\n6 0 R 7 0 R ]\n/Contents 5 0 R>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 50 60]/Contents 5 0 R>>",
		"<</Length 12>>\nstream\n[3 0 R/FitH 1]\nendstream",
		"<</Type/Annot/Subtype/Link/Border[0 0 2]/Rect[10 20 30 40]/QuadPoints[10 20 30 40 10 20 30 40]/Dest[3 0 R/XYZ 10 20 0]>>",
		`<</Type/Annot/Subtype/Widget/Rect[0 0 0 0]/T(\)/Rect[1 2 3 4])/DA(0 g /F1 12 Tf)>>`,
		"<</Type/StructElem/S/Figure/Pg 3 0 R/A[<</O/Layout/BBox[10 20 30 40]>>]>>",
		"<</Type/StructElem/S/Figure/Pg 4 0 R/A<</O/Layout/BBox[10 20 30 40]>>>>",
		"<</Type/XObject/Subtype/Form/BBox[0 0 200 100]/Length 2>>\nstream\nq \nendstream",
	}

	got := revisePDF(t, objects, func(path string) error {
		return fitPages(path, geometry{width: 12700, height: 12700})
	})

	missing, ok := inOrder(got, []string{
		"/OpenAction[3 0 R /XYZ null 110 0]",
		"/a[3 0 R/FitR 0 90 360 270]/b[3 0 R/FitH 110]/c[3 0 R/FitBV 20]/d[3 0 R/Fit]/e[4 0 R/XYZ 165 170 0]",
		"/MediaBox[0 0 360 360]/Annots[\n6 0 R 7 0 R ]\n/Contents [12 0 R 5 0 R 11 0 R]>>",
		"/MediaBox[0 0 360 360]/Contents [13 0 R 5 0 R 11 0 R]>>",
		"stream\n[3 0 R/FitH 1]\nendstream",
		"/Border[0 0 1]/Rect[5 100 15 110]/QuadPoints[5 100 15 110 5 100 15 110]/Dest[3 0 R/XYZ 5 100 0]",
		`/Rect[0 0 0 0]/T(\)/Rect[1 2 3 4])/DA(0 g /F1 6 Tf)`,
		"/Pg 3 0 R/A[<</O/Layout/BBox[5 100 15 110]>>]",
		"/Pg 4 0 R/A<</O/Layout/BBox[165 170 185 190]>>",
		"/BBox[0 0 200 100]",
		"11 0 obj\n<</Length 2>>\nstream\n\nQ\nendstream",
		"q 0.500000000 0 0 0.500000000 0 90 cm 0 0 720 360 re W n\n",
		"q 1.000000000 0 0 1.000000000 155 150 cm 0 0 50 60 re W n\n",
		"xref\n0 14\n",
		"<</Size 14/Root 1 0 R>>",
	})
	if !ok {
		t.Errorf("no %q in its place in:\n%s", missing, got)
	}
}

// TestFitPages_Orientation pins the paper each page takes.
func TestFitPages_Orientation(t *testing.T) {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[ 3 0 R 4 0 R ]/Count 2>>",
		"<</Type/Page/MediaBox[0 0 960 540]/Contents 5 0 R>>",
		"<</Type/Page/MediaBox[0 0 540 960]/UserUnit 2/Contents 5 0 R>>",
		"<</Length 0>>\nstream\n\nendstream",
	}

	tests := map[string]struct {
		geometry geometry
		want     []string
	}{
		"each page's own": {
			geometry{width: 21000, height: 29700, keepOrientation: true},
			[]string{"/MediaBox[0 0 841.88976 595.27559]/", "/MediaBox[0 0 595.27559 841.88976]/UserUnit 1/"},
		},
		"paper as it is": {
			geometry{width: 21000, height: 29700},
			[]string{"/MediaBox[0 0 595.27559 841.88976]/", "/MediaBox[0 0 595.27559 841.88976]/UserUnit 1/"},
		},
		"landscape without a paper": {
			geometry{landscape: true},
			[]string{"/MediaBox[0 0 960 540]/Contents 5 0 R", "/MediaBox[0 0 1920 1080]/UserUnit 1/"},
		},
		"paper past the units of a page": {
			geometry{width: 1016000, height: 508000},
			[]string{"/MediaBox[0 0 14400 7200]/UserUnit 2/", "/MediaBox[0 0 14400 7200]/UserUnit 2/"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := revisePDF(t, objects, func(path string) error { return fitPages(path, tc.geometry) })

			if missing, ok := inOrder(got, tc.want); !ok {
				t.Errorf("no %q in its place in:\n%s", missing, got)
			}
		})
	}
}

// TestFitPages_SamePaper pins that pages that have the size of their paper leave
// the file as it is.
func TestFitPages_SamePaper(t *testing.T) {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[ 3 0 R ]/Count 1>>",
		"<</Type/Page/MediaBox[0 0 841.889763779528 595.275590551181]/Contents 4 0 R>>",
		"<</Length 0>>\nstream\n\nendstream",
	}

	got := revisePDF(t, objects, func(path string) error {
		return fitPages(path, geometry{width: 21000, height: 29700, keepOrientation: true})
	})
	if want := testPDF(objects, 1, 2, 3, 4); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestKeepPages pins what goes with a page: its content, its annotations, its
// tags and its bookmark, and that the rest holds together without them.
func TestKeepPages(t *testing.T) {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R/OpenAction[3 0 R /XYZ 0 9 0]/Outlines 9 0 R/StructTreeRoot 13 0 R/AcroForm<</Fields[ 22 0 R 23 0 R ]>>>>",
		"<</Type/Pages/Kids[ 3 0 R 4 0 R 5 0 R ]/Count 3>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Annots[\n22 0 R ]/StructParents 0/Contents 6 0 R>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Annots[\n21 0 R 23 0 R ]/StructParents 1/Contents 7 0 R>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/StructParents 2/Contents 8 0 R>>",
		"<</Length 24 0 R>>\nstream\nfirst\nendstream",
		"<</Length 6>>\nstream\nsecond\nendstream",
		"<</Length 5>>\nstream\nthird\nendstream",
		"<</Count 3/First 10 0 R/Last 12 0 R\n>>",
		"<</Count 0/Title<01>\n/Dest[3 0 R/XYZ 0 9 0]/Parent 9 0 R/Next 11 0 R>>",
		"<</Count 0/Title<02>\n/Dest[4 0 R/XYZ 0 9 0]/Parent 9 0 R/Prev 10 0 R/Next 12 0 R>>",
		"<</Count 0/Title<03>\n/Dest[5 0 R/XYZ 0 9 0]/Parent 9 0 R/Prev 11 0 R>>",
		"<</Type/StructTreeRoot/ParentTree 20 0 R/K[14 0 R  ]\n>>",
		"<</Type/StructElem/S/Workbook/P 13 0 R/Pg 3 0 R/K[15 0 R  17 0 R  ]\n>>",
		"<</Type/StructElem/S/Worksheet/P 14 0 R/Pg 3 0 R/K[16 0 R  ]\n>>",
		"<</Type/StructElem/S/P/P 15 0 R/Pg 3 0 R/K[0 ]\n>>",
		"<</Type/StructElem/S/Worksheet/P 14 0 R/Pg 4 0 R/K[18 0 R  ]\n>>",
		"<</Type/StructElem/S/P/P 17 0 R/Pg 4 0 R/K[0 ]\n>>",
		"<</Title(Report)>>",
		"<</Nums[\n0 [ 16 0 R ]\n1 [ 18 0 R ]\n2 16 0 R\n]>>",
		"<</Type/Annot/Subtype/Link/Rect[0 0 1 1]/Dest[3 0 R/XYZ 0 9 0]>>",
		"<</Type/Annot/Subtype/Widget/Rect[0 0 1 1]/T(secret)/P 3 0 R>>",
		"<</Type/Annot/Subtype/Widget/Rect[0 0 1 1]/T(open)/P 4 0 R>>",
		"5",
	}

	got := revisePDF(t, objects, func(path string) error { return keepPages(path, []int{2}) })

	missing, ok := inOrder(got, []string{
		"/OpenAction[4 0 R /XYZ 0 9 0]", "/Fields[  23 0 R ]",
		"/Kids[ 4 0 R ]/Count 1>>",
		"4 0 obj\n", "second",
		"<</Count 1/First 11 0 R/Last 11 0 R\n>>",
		"/Title<02>\n/Dest[4 0 R/XYZ 0 9 0]/Parent 9 0 R>>",
		"/Pg 4 0 R/K[  17 0 R  ]",
		"17 0 obj\n", "18 0 obj\n",
		"<</Nums[\n0 [ null ]\n1 [ 18 0 R ]\n2 null\n]>>",
		"/Dest[null/XYZ 0 9 0]",
		"T(open)",
		"xref\n0 25\n0000000000 65535 f \n", "0000000000 65535 f \n",
	})
	if !ok {
		t.Errorf("no %q in its place in:\n%s", missing, got)
	}

	for _, s := range []string{"first", "third", "secret", "<01>", "<03>", "16 0 obj", "24 0 obj"} {
		if strings.Contains(got, s) {
			t.Errorf("the PDF still holds %q", s)
		}
	}
}

// TestKeepPages_Every pins that keeping every page leaves the file as it is.
func TestKeepPages_Every(t *testing.T) {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[ 3 0 R ]/Count 1>>",
		"<</Type/Page/MediaBox[0 0 9 9]>>",
	}

	got := revisePDF(t, objects, func(path string) error { return keepPages(path, []int{1}) })
	if want := testPDF(objects, 1, 2, 3); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// FuzzRewritePDF pins that no object, whatever it holds, stops the process, and
// that the file a failure leaves is the one LibreOffice wrote.
func FuzzRewritePDF(f *testing.F) {
	f.Add("<</Type/Page/MediaBox[0 0 9 9]/Contents 4 0 R/Annots[5 0 R]>>", "<</Dest[3 0 R/XYZ 1 2 0]/Rect[1 2 3 4]>>")
	f.Add("<</Type/Page/MediaBox[0 0 9 9]/UserUnit/Contents[4 0 R", "(((\\")
	f.Add("<</Type/Page/MediaBox[0 0 1e999 NaN]/Contents>>", "[3 0 R/FitR 1]")
	f.Add("<</Type/Page/Contents 4 0 R/MediaBox[0 0 9 9]>>", "<</Title()/Parent 5 0 R/Next 5 0 R/First/Last>>")
	f.Add("<</Type/Page>>", "<</Type/StructElem/P 5 0 R/Pg 3 0 R/K[5 0 R]/A<</BBox[")
	f.Add("<</Type/Page/MediaBox[0 0 9 9]/Annots[5 0 R]/K<</Type/OBJR/Obj 5 0 R>>>>", "<</Subtype/Link/A<</S/URI/URI(\\7)>>/Dest[6 0 R/XYZ")
	f.Add("<</Type/Page/MediaBox[0 0 9 9]/UserUnit 2>>", "<</Subtype/Link/Dest[3 0 R/XYZ 1 2 0]/a[3 0 R")

	f.Fuzz(func(t *testing.T, page, object string) {
		content := []byte(testPDF([]string{
			"<</Type/Catalog/Pages 2 0 R/Outlines 5 0 R/Dests 5 0 R>>",
			"<</Type/Pages/Kids[ 3 0 R 6 0 R ]/Count 2>>",
			page,
			"<</Length 0>>\nstream\n\nendstream",
			object,
			"<</Type/Page/MediaBox[0 0 9 9]/Contents 4 0 R>>",
		}, 1, 2, 3, 4, 5, 6))

		for name, rewrite := range map[string]func(path string) error{
			"fitPages": func(path string) error {
				return fitPages(path, geometry{width: 100, height: 200, keepOrientation: true})
			},
			"keepPages":          func(path string) error { return keepPages(path, []int{2}) },
			"keepPages in order": func(path string) error { return keepPages(path, []int{2, 1}) },
			"settleLinks": func(path string) error {
				return settleLinks(path, "/work/a.odp", Options{}, pageLinks{pages: []int{2, 1}, fromTop: true})
			},
		} {
			path := filepath.Join(t.TempDir(), "document.pdf")
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}

			err := rewrite(path)
			if err == nil {
				continue
			}

			got, readErr := os.ReadFile(path)
			if !errors.Is(err, errUnexpectedPDF) || readErr != nil || !bytes.Equal(got, content) {
				t.Errorf("%s() = %v, want errUnexpectedPDF and the file as it was", name, err)
			}
		}
	})
}

// TestKeepPages_Order pins pages that change places: their bookmarks follow, with
// the keys that link each to the next, and a named destination goes with its page.
func TestKeepPages_Order(t *testing.T) {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R/Outlines 6 0 R/Dests 10 0 R>>",
		"<</Type/Pages/Kids[ 3 0 R 4 0 R 5 0 R ]/Count 3>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>",
		"<</Count 3/First 7 0 R/Last 9 0 R>>",
		"<</Count 0/Title<01>/Dest[3 0 R/XYZ 0 9 0]/Parent 6 0 R/Next 8 0 R>>",
		"<</Count 0/Title<02>/Dest[4 0 R/XYZ 0 9 0]/Parent 6 0 R/Prev 7 0 R/Next 9 0 R>>",
		"<</Count 0/Title<03>/Dest[5 0 R/XYZ 0 9 0]/Parent 6 0 R/Prev 8 0 R>>",
		"<</One[3 0 R/XYZ 0 9 0]/Two[4 0 R/XYZ 0 9 0]/Three[5 0 R/FitR 0 0 9 9]>>",
	}

	got := revisePDF(t, objects, func(path string) error { return keepPages(path, []int{3, 1}) })

	missing, ok := inOrder(got, []string{
		"/Kids[ 5 0 R 3 0 R ]/Count 2>>",
		"<</Count 2/First 9 0 R/Last 7 0 R>>",
		"/Title<01>/Dest[3 0 R/XYZ 0 9 0]/Parent 6 0 R/Prev 9 0 R>>",
		"/Title<03>/Dest[5 0 R/XYZ 0 9 0]/Parent 6 0 R/Next 7 0 R>>",
		"<</One[3 0 R/XYZ 0 9 0]/Three[5 0 R/FitR 0 0 9 9]>>",
	})
	if !ok {
		t.Errorf("no %q in its place in:\n%s", missing, got)
	}
}
