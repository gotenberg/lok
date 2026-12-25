package lok

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// pageLinks tells how to settle the links to the pages of an export that leaves
// pages or sheets out.
//
// LibreOffice counts the page a link leads to among those of the document, not
// of the PDF. It writes the address of the document for one past the end of the
// PDF, and for a target it does not export.
type pageLinks struct {
	// pages gives the 1-based page of the PDF for each page LibreOffice counts,
	// 0 for one that is left out. nil keeps the links as they are, and an empty
	// one ends all of them.
	pages []int

	// scale is not 0 when LibreOffice places a link from the top of the page it
	// counts, even where the page it leads to has another height or counts in
	// larger units. It is then the points of the page for each one it writes.
	scale float64
}

// sheetPagesScale undoes the page scale of 10% that the preparation macro gives
// sheets to print on a page of their own.
const sheetPagesScale = 10

// exportLinks returns how to settle the links of an export, or nil when it
// leaves nothing out. sheets is what [sheetsParameter] returned, count and
// hidden those of [Document.pages], and kept the pages [keepPages] keeps, if
// any.
func exportLinks(kind DocumentType, opts Options, sheets string, count int, hidden []int, setup pageSetup, kept []int) *pageLinks {
	switch kind {
	case TextDocument:
		// The links of Writer lead to the right page, or are left out.
		if opts.PageRanges != "" {
			return &pageLinks{}
		}
	case PresentationDocument, DrawingDocument:
		if len(kept) > 0 {
			every, _ := selectedPages("", count)
			return &pageLinks{pages: keptPages(every, kept)}
		}

		if opts.ExportHiddenSlides {
			hidden = nil
		}

		if opts.PageRanges != "" || len(hidden) > 0 {
			return &pageLinks{pages: rangePages(opts.PageRanges, count, hidden)}
		}
	case SpreadsheetDocument:
		if len(kept) > 0 {
			links := &pageLinks{pages: []int{}, scale: sheetPagesScale}

			// The macro leaves the sheets of an embedded document as they are.
			if opts.AddOriginalDocumentAsStream {
				links.scale = 1
			}

			// Without a page for each sheet, the count tells nothing.
			if setup.pages == len(setup.sheetPages) {
				links.pages = keptPages(setup.sheetPages, kept)
			}

			return links
		}

		if opts.PageRanges != "" {
			return &pageLinks{pages: rangePages(opts.PageRanges, setup.pages, nil)}
		}

		if slices.Contains(strings.Split(sheets, ","), sheetLeftOut) {
			return &pageLinks{}
		}
	}

	return nil
}

// keptPages returns pages with 0 for each one that is not in kept.
func keptPages(pages, kept []int) []int {
	stays := make(map[int]bool, len(kept))
	for _, page := range kept {
		stays[page] = true
	}

	result := make([]int, len(pages))
	for i, page := range pages {
		if stays[page] {
			result[i] = page
		}
	}

	return result
}

// rangePages returns the page of the PDF for each of count pages, 0 for one
// that is hidden or that ranges leaves out. All are 0 when ranges is not one that
// [selectedPages] reads.
func rangePages(ranges string, count int, hidden []int) []int {
	selected, _ := selectedPages(ranges, count)
	selected = without(selected, hidden)

	pages := make([]int, count)
	for i, page := range selected {
		if pages[page-1] == 0 {
			pages[page-1] = i + 1
		}
	}

	return pages
}

// without returns pages less those of hidden.
func without(pages, hidden []int) []int {
	if len(hidden) == 0 {
		return pages
	}

	return slices.DeleteFunc(pages, func(page int) bool {
		_, found := slices.BinarySearch(hidden, page)
		return found
	})
}

// slidePages returns the pages [Options.PageRanges] keeps of a presentation or a
// drawing exported whole, hidden slides included, in their order, or nil when
// the export applies the range itself. The links and the bookmarks are right in
// a whole export only.
//
// It leaves to the export a range that selects no page, that is not one, or that
// repeats a page.
func slidePages(kind DocumentType, count int, hidden []int, opts Options) []int {
	if opts.PageRanges == "" || (kind != PresentationDocument && kind != DrawingDocument) {
		return nil
	}

	selected, ok := selectedPages(opts.PageRanges, count)
	if !ok {
		return nil
	}

	if !opts.ExportHiddenSlides {
		selected = without(selected, hidden)
	}

	if hasRepeat(selected) {
		return nil
	}

	return selected
}

// withSlidePages returns the options that export a presentation or a drawing
// whole, and the pages of the PDF to keep then: those of the slides, and those
// of their notes when they follow.
func withSlidePages(kind DocumentType, opts Options, count int, slides []int) (Options, []int) {
	opts.PageRanges = ""
	opts.ExportHiddenSlides = true
	opts.InitialPage = openingPage(opts.InitialPage, slides)

	if kind != PresentationDocument || !opts.ExportNotesPages || opts.ExportOnlyNotesPages {
		return opts, slides
	}

	pages := slices.Clone(slides)
	for _, slide := range slides {
		pages = append(pages, count+slide)
	}

	return opts, pages
}

// slidesParameter returns whether the preparation macro prints each of count
// slides, separated by commas, or an empty string when slides has none.
func slidesParameter(count int, slides []int) string {
	if len(slides) == 0 {
		return ""
	}

	prints := slices.Repeat([]string{"0"}, count)
	for _, slide := range slides {
		prints[slide-1] = "1"
	}

	return strings.Join(prints, ",")
}

// openingPage returns the page that a viewer opens in the whole export, for a
// caller that counts pages, those it gets.
func openingPage(page int, pages []int) int {
	if page < 1 || page > len(pages) {
		return page
	}

	return pages[page-1]
}

// hasRepeat reports whether pages holds a page twice.
func hasRepeat(pages []int) bool {
	sorted := slices.Sorted(slices.Values(pages))
	return len(slices.Compact(sorted)) < len(pages)
}

// settleLinks makes the links of the PDF LibreOffice wrote at path follow links.
// A link to what is left out goes, as one to a place the document does not have:
// its text and its tag stay. inputPath is the document LibreOffice opened, whose
// folder no link shows. See [settler.settleURI].
func settleLinks(path, inputPath string, opts Options, links pageLinks) error {
	input, err := filepath.Abs(inputPath)
	if err != nil {
		return fmt.Errorf("resolve the path of the document: %w", err)
	}

	addresses := []string{input}
	if opts.ConvertOooTargetToPdfTarget {
		addresses = append(addresses, strings.TrimSuffix(input, filepath.Ext(input))+".pdf")
	}

	return rewritePDF(path, func(pdf *writtenPDF) (revision, error) {
		s := settler{links: links, addresses: addresses, cut: make(map[int]bool)}
		return s.revise(pdf)
	})
}

// settler collects the changes of [settleLinks].
type settler struct {
	reviser

	links pageLinks

	// addresses are the paths that stand for the document, its own first.
	addresses []string

	// fileLinks are the links that may be relative ones out of its folder.
	fileLinks []fileLink

	// numbers, heights and units give the object number of each page, its height,
	// and the points in a unit of it.
	numbers        []int
	heights, units []float64

	// cut holds the object numbers of the links that go.
	cut map[int]bool
}

// measurePages reads the numbers, the heights and the units of the pages.
func (s *settler) measurePages(pdf *writtenPDF) error {
	numbers, err := pdf.pages()
	if err != nil {
		return err
	}

	s.numbers = numbers

	for _, number := range numbers {
		page, err := pdf.tokensOf(number)
		if err != nil {
			return err
		}

		box := arrayOf(page, "/MediaBox")
		if len(box) != 4 {
			return fmt.Errorf("%w: a page without its size", errUnexpectedPDF)
		}

		unit := 1.0
		if value := valueOf(page, "/UserUnit"); value != nil {
			unit = max(1, value[0].number())
		}

		s.heights = append(s.heights, box[3].number())
		s.units = append(s.units, unit)
	}

	return nil
}

func (s *settler) revise(pdf *writtenPDF) (revision, error) {
	if s.links.pages != nil {
		err := s.measurePages(pdf)
		if err != nil {
			return revision{}, err
		}
	}

	objects := pdf.objects()
	for _, o := range objects {
		tokens, err := pdf.tokens(o)
		if err != nil {
			return revision{}, err
		}

		s.object = o

		if isLink(tokens) && s.leadsNowhere(tokens) {
			s.cut[o.number] = true
			s.edits = append(s.edits, edit{offset: o.offset, size: o.size})
			s.removed = append(s.removed, o.number)
		}
	}

	s.settleFileLinks()

	if len(s.cut) == 0 {
		return s.revision, nil
	}

	for _, o := range objects {
		if s.cut[o.number] {
			continue
		}

		tokens, err := pdf.tokens(o)
		if err != nil {
			return revision{}, err
		}

		s.object = o
		s.cutLinks(tokens)
	}

	return s.revision, nil
}

func isLink(tokens []pdfToken) bool {
	kind := valueOf(tokens, "/Subtype")
	return kind != nil && kind[0].is("/Link")
}

// leadsNowhere moves the link of tokens to its page or its file, and reports
// whether it has none.
func (s *settler) leadsNowhere(tokens []pdfToken) bool {
	destination := arrayOf(tokens, "/Dest")
	if destination == nil {
		// <</Type/Action/S/URI/URI(https://example.com/)>>
		action := valueOf(tokens, "/A")
		uri := slices.IndexFunc(action, func(t pdfToken) bool { return t.hasPrefix("(") })

		return uri > 0 && action[uri-1].is("/URI") && s.settleURI(action[uri])
	}

	if s.links.pages == nil {
		return false
	}

	from := slices.Index(s.numbers, reference(destination))
	if from < 0 || from >= len(s.links.pages) || s.links.pages[from] < 1 || s.links.pages[from] > len(s.numbers) {
		return true
	}

	to := s.links.pages[from] - 1
	if to != from {
		s.replace(destination[0], destination[2], fmt.Sprintf("%d 0 R", s.numbers[to]))
	}

	// LibreOffice divides the place by the unit of the last page, whichever page
	// the link leads to.
	scale := s.links.scale * s.units[len(s.units)-1] / s.units[to]
	if s.links.scale != 0 && (to != from || scale != 1) && len(destination) > 5 && destination[3].is("/XYZ") {
		x, y := destination[4], destination[5]
		s.replace(x, x, number(x.number()*scale))
		s.replace(y, y, number(s.heights[to]-(s.heights[from]-y.number())*scale))
	}

	return false
}

// isDocument reports whether a URI is the address of the document, or a place in
// it. LibreOffice writes a link relative to the document when
// [Options.ExportLinksRelativeFsys] asks for it.
func (s *settler) isDocument(uri string) bool {
	uri, _, _ = strings.Cut(uri, "#")
	if uri == "" {
		return true
	}

	path, err := url.PathUnescape(strings.TrimPrefix(uri, "file://"))
	if err != nil {
		return false
	}

	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(s.addresses[0]), path)
	}

	return slices.Contains(s.addresses, path)
}

// cutLinks removes the references of a page and of a tag to the links that go.
func (s *settler) cutLinks(tokens []pdfToken) {
	for i := 2; i < len(tokens); i++ {
		if !tokens[i].is("R") || !s.cut[int(tokens[i-2].number())] {
			continue
		}

		from, to := i-2, i

		// <</Type/OBJR/Obj 5 0 R>>
		if i >= 6 && i+1 < len(tokens) && tokens[i-6].is("<<") && tokens[i-4].is("/OBJR") && tokens[i+1].is(">>") {
			from, to = i-6, i+1
		}

		s.replace(tokens[from], tokens[to], "")
	}
}

// escapePattern matches an escape of a literal string (ISO 32000-1, 7.3.4.2).
var escapePattern = regexp.MustCompile(`\\([0-7]{1,3}|(?s:.))`)

// literal returns the text of a literal string.
func literal(token []byte) string {
	text := strings.TrimSuffix(strings.TrimPrefix(string(token), "("), ")")

	return escapePattern.ReplaceAllStringFunc(text, func(escape string) string {
		if code, err := strconv.ParseUint(escape[1:], 8, 16); err == nil {
			return string([]byte{byte(code & 0xff)})
		}

		return escape[1:]
	})
}
