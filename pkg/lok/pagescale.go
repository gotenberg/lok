package lok

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
)

// placement tells where a page goes on the page that replaces it: scaled, then
// moved by x and y. Its lengths are in the units of the new page.
type placement struct {
	scale, x, y float64

	// width and height are the size of the page it places.
	width, height float64
}

func (p placement) across(x float64) float64 { return x*p.scale + p.x }
func (p placement) up(y float64) float64     { return y*p.scale + p.y }

// fitPages scales each page of the PDF LibreOffice wrote at path down to the
// paper of g, centered. A page never grows, and one that has the size of its
// paper already stays as it is.
//
// LibreOffice crops a slide or a drawing whose page becomes smaller: it keeps
// the size and the place of the objects. The links, comments, form fields,
// destinations and figures of tags, which a PDF keeps apart from the content,
// follow the page here.
func fitPages(path string, g geometry) error {
	return rewritePDF(path, func(pdf *writtenPDF) (revision, error) {
		return fitRevision(pdf, g)
	})
}

// fitRevision returns the changes of [fitPages].
func fitRevision(pdf *writtenPDF, g geometry) (revision, error) {
	r := reviser{
		pages:       make(map[int]placement),
		annotations: make(map[int]placement),
		prefixes:    make(map[placement]int),
		next:        pdf.nextObject(),
	}

	pages := 0
	objects := pdf.objects()

	for _, o := range objects {
		head, err := readAt(pdf.src, o.offset, min(40, o.size))
		if err != nil {
			return revision{}, err
		}

		if !pageHeadPattern.Match(head) {
			continue
		}

		pages++

		err = r.addPage(pdf, o, g)
		if err != nil {
			return revision{}, err
		}
	}

	if pages == 0 {
		return revision{}, fmt.Errorf("%w: no page", errUnexpectedPDF)
	}

	if len(r.pages) == 0 {
		return revision{}, nil
	}

	for _, o := range objects {
		tokens, err := pdf.tokens(o)
		if err != nil {
			return revision{}, err
		}

		r.object = o
		r.moveDestinations(tokens)

		if p, ok := r.annotations[o.number]; ok {
			r.moveAnnotation(tokens, p)
		}

		r.moveFigure(tokens)
	}

	return r.revision, nil
}

// reviser collects the changes that place the pages of a PDF.
type reviser struct {
	revision

	// pages and annotations give the placement by object number.
	pages, annotations map[int]placement

	// prefixes gives the number of the content that applies a placement, and
	// suffix the one of the content that ends it.
	prefixes map[placement]int
	suffix   int
	next     int

	// object is the one that [reviser.replace] changes.
	object pdfObject
}

func (r *reviser) add(object []byte) int {
	r.added = append(r.added, object)
	r.next++

	return r.next - 1
}

// replace replaces the text from the start of a token to the end of another.
func (r *reviser) replace(from, to pdfToken, text string) {
	r.edits = append(r.edits, edit{
		offset: r.object.offset + int64(from.start),
		size:   int64(to.end - from.start),
		text:   []byte(text),
	})
}

// addPage places the page object o on its paper: its box takes the size of the
// paper, and two contents around its own scale and clip what it draws. The
// clip hides what a slide holds past its edges, as its page did.
func (r *reviser) addPage(pdf *writtenPDF, o pdfObject, g geometry) error {
	tokens, err := pdf.tokens(o)
	if err != nil {
		return err
	}

	box := arrayOf(tokens, "/MediaBox")
	content := valueOf(tokens, "/Contents")

	if len(box) != 4 || content == nil {
		return fmt.Errorf("%w: a page without its size or its content", errUnexpectedPDF)
	}

	width, height := box[2].number(), box[3].number()

	// A page too long for the units of a PDF counts in larger ones.
	unit := 1.0
	unitValue := valueOf(tokens, "/UserUnit")
	if unitValue != nil {
		unit = unitValue[0].number()
	}

	if !(width > 0 && height > 0 && unit >= 1) || box[0].number() != 0 || box[1].number() != 0 {
		return fmt.Errorf("%w: a page of %v x %v units of %v", errUnexpectedPDF, width, height, unit)
	}

	paperWidth, paperHeight := g.paperFor(width*unit, height*unit)
	paperUnit := max(1, paperWidth/maxPageSide, paperHeight/maxPageSide)

	// Lengths are rounded from 1/100 mm.
	const tolerance = 0.05
	if math.Abs(paperWidth-width*unit) < tolerance && math.Abs(paperHeight-height*unit) < tolerance {
		return nil
	}

	scale := min(1, paperWidth/(width*unit), paperHeight/(height*unit))
	p := placement{
		scale:  scale * unit / paperUnit,
		x:      (paperWidth - width*unit*scale) / 2 / paperUnit,
		y:      (paperHeight - height*unit*scale) / 2 / paperUnit,
		width:  width,
		height: height,
	}

	r.object = o
	r.pages[o.number] = p

	for _, reference := range references(arrayOf(tokens, "/Annots")) {
		r.annotations[reference] = p
	}

	paperBox := fmt.Sprintf("[0 0 %s %s]", number(paperWidth/paperUnit), number(paperHeight/paperUnit))
	if unitValue != nil {
		r.replace(unitValue[0], unitValue[0], number(paperUnit))
	} else if paperUnit > 1 {
		paperBox += "/UserUnit " + number(paperUnit)
	}

	whole := valueOf(tokens, "/MediaBox")
	r.replace(whole[0], whole[len(whole)-1], paperBox)

	prefix, ok := r.prefixes[p]
	if !ok {
		if r.suffix == 0 {
			r.suffix = r.add(contentStream("\nQ"))
		}

		// The scale takes more digits than a length: it multiplies them.
		prefix = r.add(contentStream(fmt.Sprintf("q %s 0 0 %[1]s %s %s cm 0 0 %s %s re W n\n",
			strconv.FormatFloat(p.scale, 'f', 9, 64), number(p.x), number(p.y), number(p.width), number(p.height))))
		r.prefixes[p] = prefix
	}

	r.replace(content[0], content[len(content)-1], fmt.Sprintf("[%d 0 R %s %d 0 R]", prefix, join(content), r.suffix))

	return nil
}

// contentStream returns the object of an uncompressed content.
func contentStream(content string) []byte {
	return fmt.Appendf(nil, "<</Length %d>>\nstream\n%s\nendstream", len(content), content)
}

// moveDestinations moves the destinations of an object with the page each one
// names (ISO 32000-1, 12.3.2.2).
func (r *reviser) moveDestinations(tokens []pdfToken) {
	for i := 0; i+5 < len(tokens); i++ {
		if !tokens[i].is("[") || !tokens[i+3].is("R") {
			continue
		}

		// One coordinate a letter, "-" for the zoom.
		var axes string
		switch string(tokens[i+4].text) {
		case "/XYZ":
			axes = "xy-"
		case "/FitR":
			axes = "xyxy"
		case "/FitH", "/FitBH":
			axes = "y"
		case "/FitV", "/FitBV":
			axes = "x"
		default:
			continue
		}

		page, _ := strconv.Atoi(string(tokens[i+1].text))
		if p, ok := r.pages[page]; ok {
			r.movePoints(tokens[i+5:min(i+5+len(axes), len(tokens))], p, axes)
		}
	}
}

// moveAnnotation moves the annotation of a page: its place, its shape, and the
// size of the text a viewer sets in its field.
func (r *reviser) moveAnnotation(tokens []pdfToken, p placement) {
	for _, key := range []string{"/Rect", "/Vertices", "/QuadPoints", "/InkList"} {
		points := slices.DeleteFunc(slices.Clone(arrayOf(tokens, key)), func(t pdfToken) bool { return t.is("[") || t.is("]") })

		// A signature that shows nothing has an empty rectangle at 0.
		if slices.ContainsFunc(points, func(t pdfToken) bool { return t.number() != 0 }) {
			r.movePoints(points, p, "xy")
		}
	}

	if border := arrayOf(tokens, "/Border"); len(border) >= 3 && border[2].number() > 0 {
		r.replace(border[2], border[2], number(border[2].number()*p.scale))
	}

	if appearance := valueOf(tokens, "/DA"); appearance != nil {
		if size := fontSizePattern.FindSubmatchIndex(appearance[0].text); size != nil {
			points, _ := strconv.ParseFloat(string(appearance[0].text[size[2]:size[3]]), 64)
			if points > 0 {
				token := pdfToken{start: appearance[0].start + size[2], end: appearance[0].start + size[3]}
				r.replace(token, token, number(points*p.scale))
			}
		}
	}
}

// fontSizePattern matches the font size in the default appearance of a field
// (ISO 32000-1, 12.7.3.3), 0 for a size the viewer picks.
var fontSizePattern = regexp.MustCompile(`([\d.]+) Tf\b`)

// moveFigure moves the box of a figure or a table of the structure tree with
// the page it is on (ISO 32000-1, 14.8.5.4.3).
func (r *reviser) moveFigure(tokens []pdfToken) {
	if kind := valueOf(tokens, "/Type"); kind == nil || !kind[0].is("/StructElem") {
		return
	}

	page := references(valueOf(tokens, "/Pg"))
	if len(page) != 1 {
		return
	}

	p, ok := r.pages[page[0]]
	if !ok {
		return
	}

	for i := range tokens {
		if tokens[i].is("/BBox") && i+5 < len(tokens) && tokens[i+1].is("[") {
			r.movePoints(tokens[i+2:i+6], p, "xyxy")
		}
	}
}

// movePoints moves coordinates with a page. axes tells the axis of each, again
// from its start past its end. A null coordinate stays.
func (r *reviser) movePoints(tokens []pdfToken, p placement, axes string) {
	for i, t := range tokens {
		value, err := strconv.ParseFloat(string(t.text), 64)
		if err != nil {
			continue
		}

		switch axes[i%len(axes)] {
		case 'x':
			r.replace(t, t, number(p.across(value)))
		case 'y':
			r.replace(t, t, number(p.up(value)))
		}
	}
}
