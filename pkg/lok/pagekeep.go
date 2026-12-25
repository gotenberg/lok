package lok

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// keepPages keeps only pages, 1-based numbers without a repeat, of the PDF
// LibreOffice wrote at path, and puts them in that order. The bookmarks, named
// destinations, tags and form fields of the others go with them, and so do the
// objects that nothing else uses: the file keeps no content of a page that is
// left out. A link to a page that goes leads nowhere.
func keepPages(path string, pages []int) error {
	return rewritePDF(path, func(pdf *writtenPDF) (revision, error) {
		return keepRevision(pdf, pages)
	})
}

// keepRevision returns the changes of [keepPages].
func keepRevision(pdf *writtenPDF, pages []int) (revision, error) {
	k := keeper{
		pdf:       pdf,
		gone:      make([]bool, len(pdf.offsets)),
		elements:  make(map[int]element),
		bookmarks: make(map[int]int),
		children:  make(map[int][]int),
		places:    make(map[int]int),
	}

	err := k.readPages(pages)
	if err != nil || (!slices.Contains(k.gone, true) && slices.IsSorted(pages)) {
		return revision{}, err
	}

	objects := pdf.objects()
	for _, o := range objects {
		tokens, err := pdf.tokens(o)
		if err != nil {
			return revision{}, err
		}

		k.read(o.number, tokens)
	}

	k.markElements()

	if !slices.IsSorted(pages) {
		for _, siblings := range k.children {
			slices.SortStableFunc(siblings, func(a, b int) int {
				return cmp.Compare(slices.Index(k.kept, k.places[a]), slices.Index(k.kept, k.places[b]))
			})
		}
	}

	used, err := k.used()
	if err != nil {
		return revision{}, err
	}

	for _, o := range objects {
		if !used[o.number] {
			k.edits = append(k.edits, edit{offset: o.offset, size: o.size})
			k.removed = append(k.removed, o.number)

			continue
		}

		tokens, err := pdf.tokens(o)
		if err != nil {
			return revision{}, err
		}

		k.object = o
		if kind := valueOf(tokens, "/Type"); kind != nil && kind[0].is("/Pages") {
			k.listPages(tokens)
			continue
		}

		if o.number == k.destinations {
			k.cutDestinations(tokens)
			continue
		}

		k.cutReferences(tokens)
		k.linkBookmarks(tokens)
	}

	return k.revision, nil
}

// keeper collects the changes that remove pages from a PDF.
type keeper struct {
	reviser

	pdf *writtenPDF

	// gone tells, by object number, what the pages take with them.
	gone []bool

	// kept lists the pages that stay, in their order.
	kept []int

	// destinations is the object that names destinations, 0 without any.
	destinations int

	// elements holds the tags by object number.
	elements map[int]element

	// bookmarks gives the parent of each bookmark, and children the bookmarks
	// that stay under a parent, in their order.
	bookmarks map[int]int
	children  map[int][]int

	// places gives the page of each bookmark.
	places map[int]int
}

// element is an element of the structure tree.
type element struct {
	page, parent int
}

// readPages finds the pages and marks those that go, with their annotations.
func (k *keeper) readPages(pages []int) error {
	numbers, err := k.pdf.pages()
	if err != nil {
		return err
	}

	catalog, err := k.pdf.catalog()
	if err != nil {
		return err
	}

	k.destinations = reference(valueOf(catalog, "/Dests"))

	for _, page := range pages {
		if page > len(numbers) {
			return fmt.Errorf("%w: %d pages, want page %d", errUnexpectedPDF, len(numbers), page)
		}

		k.kept = append(k.kept, numbers[page-1])
	}

	for i, number := range numbers {
		if slices.Contains(pages, i+1) {
			continue
		}

		page, err := k.pdf.tokensOf(number)
		if err != nil {
			return err
		}

		for _, n := range append(references(arrayOf(page, "/Annots")), number) {
			if n < len(k.gone) {
				k.gone[n] = true
			}
		}
	}

	return nil
}

// read notes an element of the structure tree or a bookmark. A bookmark goes
// with its page.
func (k *keeper) read(number int, tokens []pdfToken) {
	if kind := valueOf(tokens, "/Type"); kind != nil && kind[0].is("/StructElem") {
		k.elements[number] = element{
			page:   reference(valueOf(tokens, "/Pg")),
			parent: reference(valueOf(tokens, "/P")),
		}

		return
	}

	parent := reference(valueOf(tokens, "/Parent"))
	if parent == 0 || valueOf(tokens, "/Title") == nil {
		return
	}

	k.places[number] = reference(arrayOf(tokens, "/Dest"))
	if k.isGone(k.places[number]) {
		k.gone[number] = true
		return
	}

	k.bookmarks[number] = parent
	k.children[parent] = append(k.children[parent], number)
}

// markElements marks the tags of the pages that go, except those that hold a
// tag of a page that stays, as the one of the workbook does.
func (k *keeper) markElements() {
	kept := make(map[int]bool)

	for number, e := range k.elements {
		if k.isGone(e.page) {
			continue
		}

		for ok := true; ok && !kept[number]; {
			kept[number] = true
			number = k.elements[number].parent
			_, ok = k.elements[number]
		}
	}

	for number := range k.elements {
		if !kept[number] {
			k.gone[number] = true
		}
	}
}

func (k *keeper) isGone(number int) bool {
	return number > 0 && number < len(k.gone) && k.gone[number]
}

// used tells, by object number, what the trailer leads to without what goes.
func (k *keeper) used() ([]bool, error) {
	used := make([]bool, len(k.gone))
	trailer, _ := tokenize(k.pdf.trailer)

	for pending := references(trailer); len(pending) > 0; {
		number := pending[len(pending)-1]
		pending = pending[:len(pending)-1]

		if number >= len(used) || used[number] || k.gone[number] || k.pdf.offsets[number] == 0 {
			continue
		}

		used[number] = true

		tokens, err := k.pdf.tokensOf(number)
		if err != nil {
			return nil, err
		}

		// A bookmark that goes may be the only one that leads to the next.
		pending = append(append(pending, references(tokens)...), k.children[number]...)
	}

	return used, nil
}

// cutReferences removes the references of an object to what goes.
func (k *keeper) cutReferences(tokens []pdfToken) {
	// The values of a tree of numbers stay in pairs with their keys.
	paired := valueOf(tokens, "/Nums") != nil
	opening := valueOf(tokens, "/OpenAction") != nil

	arrays := []bool{false}
	for i, t := range tokens {
		switch {
		case t.is("["), t.is("<<"):
			arrays = append(arrays, t.is("["))
		case (t.is("]") || t.is(">>")) && len(arrays) > 1:
			arrays = arrays[:len(arrays)-1]
		case t.is("R") && i >= 3 && k.isGone(int(tokens[i-2].number())):
			destination := i+1 < len(tokens) && (tokens[i+1].is("/XYZ") || tokens[i+1].hasPrefix("/Fit"))

			switch {
			case tokens[i-3].is("/Pg"), destination && opening:
				k.replace(tokens[i-2], t, fmt.Sprintf("%d 0 R", k.kept[0]))
			case arrays[len(arrays)-1] && !paired && !destination:
				k.replace(tokens[i-2], t, "")
			case !tokens[i-3].is("/Next") && !tokens[i-3].is("/Prev") && !tokens[i-3].is("/First") && !tokens[i-3].is("/Last"):
				k.replace(tokens[i-2], t, "null")
			}
		}
	}
}

// cutDestinations removes the named destinations that go, /Name[5 0 R/XYZ 0 9 0]
// each.
func (k *keeper) cutDestinations(tokens []pdfToken) {
	for i := 0; i+4 < len(tokens); i++ {
		if !tokens[i+1].is("[") || !k.isGone(reference(tokens[i+2:i+5])) {
			continue
		}

		end := slices.IndexFunc(tokens[i:], func(t pdfToken) bool { return t.is("]") })
		if end > 0 {
			k.replace(tokens[i], tokens[i+end], "")
		}
	}
}

// listPages lists the pages that stay in the tree of pages.
func (k *keeper) listPages(tokens []pdfToken) {
	var kids strings.Builder
	for _, number := range k.kept {
		fmt.Fprintf(&kids, "%d 0 R ", number)
	}

	list, count := valueOf(tokens, "/Kids"), valueOf(tokens, "/Count")
	if list == nil {
		return
	}

	k.replace(list[0], list[len(list)-1], "[ "+kids.String()+"]")

	if count != nil {
		k.replace(count[0], count[0], strconv.Itoa(len(k.kept)))
	}
}

// linkBookmarks links the bookmarks that stay to one another.
func (k *keeper) linkBookmarks(tokens []pdfToken) {
	number := k.object.number

	if parent, ok := k.bookmarks[number]; ok {
		siblings := k.children[parent]
		place := slices.Index(siblings, number)

		// The first one has no key for the one before, nor the last one for the
		// one after.
		added := k.link(tokens, "/Prev", siblings, place-1) + k.link(tokens, "/Next", siblings, place+1)
		if added != "" {
			end := tokens[len(tokens)-1]
			k.replace(end, end, added+">>")
		}
	}

	if valueOf(tokens, "/First") == nil || valueOf(tokens, "/Last") == nil {
		return
	}

	children := k.children[number]
	k.link(tokens, "/First", children, 0)
	k.link(tokens, "/Last", children, len(children)-1)

	if count := valueOf(tokens, "/Count"); count != nil && count[0].number() > 0 {
		k.replace(count[0], count[0], strconv.Itoa(len(children)))
	}
}

// link points a key to the bookmark at place, or removes it when there is none.
// It returns the key to add when the object lacks it.
func (k *keeper) link(tokens []pdfToken, key string, bookmarks []int, place int) (missing string) {
	var link string
	if place >= 0 && place < len(bookmarks) {
		link = fmt.Sprintf("%s %d 0 R", key, bookmarks[place])
	}

	target := valueOf(tokens, key)
	if target == nil {
		return link
	}

	at := slices.IndexFunc(tokens, func(t pdfToken) bool { return t.start == target[0].start })
	k.replace(tokens[at-1], target[len(target)-1], link)

	return ""
}
