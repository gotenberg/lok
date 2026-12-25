package lok

import (
	"bytes"
	"cmp"
	"crypto/md5" //nolint:gosec // LibreOffice's own checksum, no security property.
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
)

// xrefEntrySize is the size of an entry of a cross-reference table
// (ISO 32000-1, 7.5.4).
const xrefEntrySize = 20

var errUnexpectedPDF = errors.New("unexpected PDF structure")

var (
	startXrefPattern   = regexp.MustCompile(`startxref\s+(\d+)\s+%%EOF\s*$`)
	xrefHeadPattern    = regexp.MustCompile(`^xref\s+0 (\d+)\s`)
	trailerSizePattern = regexp.MustCompile(`^trailer\s*<</Size (\d+)`)
	docChecksumPattern = regexp.MustCompile(`/DocChecksum /([0-9A-F]{32})`)
)

// writtenPDF is a PDF LibreOffice wrote: its objects are uncompressed, and a
// single cross-reference table lists them.
type writtenPDF struct {
	src        io.ReaderAt
	size, xref int64

	// offsets lists the objects by number, 0 for a number without one.
	offsets []int64

	// entries are those of the cross-reference table, and trailer what
	// follows them.
	entries, trailer []byte
}

// edit replaces size bytes at offset by text.
type edit struct {
	offset, size int64
	text         []byte
}

// revision is what to change in a PDF: edits of its objects, the objects to
// add, numbered from the first free number, and the numbers of those that an
// edit removes whole.
type revision struct {
	edits   []edit
	added   [][]byte
	removed []int
}

// rewritePDF applies the revision that revise returns to the PDF LibreOffice
// wrote at path. It reads the objects through the cross-reference table, and
// fails on another structure than LibreOffice's. A PDF without anything to
// change stays as it is.
func rewritePDF(path string, revise func(*writtenPDF) (revision, error)) (err error) {
	src, err := os.Open(path) //nolint:gosec // the file the export just wrote.
	if err != nil {
		return fmt.Errorf("open the PDF: %w", err)
	}
	defer src.Close()

	info, err := src.Stat()
	if err != nil {
		return fmt.Errorf("stat the PDF: %w", err)
	}

	pdf, err := readWrittenPDF(src, info.Size())
	if err != nil {
		return err
	}

	changes, err := revise(pdf)
	if err != nil || len(changes.edits) == 0 {
		return err
	}

	dst, err := os.CreateTemp(filepath.Dir(path), "rewritten-*.pdf")
	if err != nil {
		return fmt.Errorf("create the new PDF: %w", err)
	}

	defer func() {
		if err != nil {
			_ = dst.Close()
			_ = os.Remove(dst.Name()) //nolint:gosec // dst is from os.CreateTemp.
		}
	}()

	err = pdf.write(dst, changes)
	if err != nil {
		return err
	}

	err = dst.Chmod(info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("set the mode of the PDF: %w", err)
	}

	err = dst.Close()
	if err != nil {
		return fmt.Errorf("close the PDF: %w", err)
	}

	err = os.Rename(dst.Name(), path) //nolint:gosec // dst is from os.CreateTemp.
	if err != nil {
		return fmt.Errorf("replace the PDF: %w", err)
	}

	return nil
}

// readWrittenPDF reads the cross-reference table of the PDF of size bytes.
func readWrittenPDF(src io.ReaderAt, size int64) (*writtenPDF, error) {
	tail, err := readAt(src, max(0, size-64), 64)
	if err != nil {
		return nil, err
	}

	match := startXrefPattern.FindSubmatch(tail)
	if match == nil {
		return nil, fmt.Errorf("%w: no startxref", errUnexpectedPDF)
	}

	xref, err := strconv.ParseInt(string(match[1]), 10, 64)
	if err != nil || xref >= size {
		return nil, fmt.Errorf("%w: startxref %s", errUnexpectedPDF, match[1])
	}

	end, err := readAt(src, xref, size-xref)
	if err != nil {
		return nil, err
	}

	table := xrefHeadPattern.FindSubmatchIndex(end)
	if table == nil {
		return nil, fmt.Errorf("%w: no cross-reference table", errUnexpectedPDF)
	}

	count, err := strconv.Atoi(string(end[table[2]:table[3]]))
	if err != nil || count > (len(end)-table[1])/xrefEntrySize {
		return nil, fmt.Errorf("%w: a cross-reference table of %s entries", errUnexpectedPDF, end[table[2]:table[3]])
	}

	pdf := &writtenPDF{
		src:     src,
		size:    size,
		xref:    xref,
		offsets: make([]int64, count),
		entries: end[table[1] : table[1]+count*xrefEntrySize],
		trailer: end[table[1]+count*xrefEntrySize:],
	}

	for i := range pdf.offsets {
		entry := pdf.entries[i*xrefEntrySize : (i+1)*xrefEntrySize]
		if entry[17] != 'n' {
			continue
		}

		pdf.offsets[i], err = strconv.ParseInt(string(entry[:10]), 10, 64)
		if err != nil || pdf.offsets[i] >= xref {
			return nil, fmt.Errorf("%w: entry %d of the cross-reference table", errUnexpectedPDF, i)
		}
	}

	return pdf, nil
}

// write writes the PDF with changes to dst: the objects, those it adds, then
// the cross-reference table and the trailer that follow from them.
func (pdf *writtenPDF) write(dst io.Writer, changes revision) error {
	// The table lists the objects by number, not by place.
	edits := slices.SortedFunc(slices.Values(changes.edits), func(a, b edit) int { return cmp.Compare(a.offset, b.offset) })

	// moved returns where what was at offset goes.
	growth := make([]int64, len(edits)+1)
	for i, e := range edits {
		growth[i+1] = growth[i] + int64(len(e.text)) - e.size
	}

	moved := func(offset int64) int64 {
		before, _ := slices.BinarySearchFunc(edits, offset, func(e edit, offset int64) int { return cmp.Compare(e.offset, offset) })
		return offset + growth[before]
	}

	entries := slices.Clone(pdf.entries)
	for i, offset := range pdf.offsets {
		if offset > 0 {
			copy(entries[i*xrefEntrySize:], fmt.Sprintf("%010d", moved(offset)))
		}
	}

	for _, number := range changes.removed {
		copy(entries[number*xrefEntrySize:], "0000000000 65535 f")
	}

	var added []byte
	for i, object := range changes.added {
		entries = fmt.Appendf(entries, "%010d 00000 n \n", moved(pdf.xref)+int64(len(added)))
		added = fmt.Appendf(added, "%d 0 obj\n%s\nendobj\n\n", pdf.nextObject()+i, object)
	}

	count := len(pdf.offsets) + len(changes.added)

	trailer := pdf.trailer[:bytes.LastIndex(pdf.trailer, []byte("startxref"))]
	if len(changes.added) > 0 {
		size := trailerSizePattern.FindSubmatchIndex(trailer)
		if size == nil {
			return fmt.Errorf("%w: a trailer without its size", errUnexpectedPDF)
		}

		trailer = slices.Concat(trailer[:size[2]], strconv.AppendInt(nil, int64(count), 10), trailer[size[3]:])
	}

	// LibreOffice opens the document embedded in a PDF only when the checksum
	// of what comes before the trailer is the one the trailer holds.
	checksum := docChecksumPattern.FindSubmatchIndex(trailer)
	digest := md5.New() //nolint:gosec // LibreOffice's own checksum, no security property.
	body := dst
	if checksum != nil {
		body = io.MultiWriter(dst, digest)
	}

	var at int64
	for _, e := range edits {
		_, err := io.Copy(body, io.NewSectionReader(pdf.src, at, e.offset-at))
		if err != nil {
			return fmt.Errorf("copy the PDF: %w", err)
		}

		_, err = body.Write(e.text)
		if err != nil {
			return fmt.Errorf("write the PDF: %w", err)
		}

		at = e.offset + e.size
	}

	_, err := io.Copy(body, io.NewSectionReader(pdf.src, at, pdf.xref-at))
	if err != nil {
		return fmt.Errorf("copy the PDF: %w", err)
	}

	_, err = fmt.Fprintf(body, "%sxref\n0 %d\n%s", added, count, entries)
	if err != nil {
		return fmt.Errorf("write the PDF: %w", err)
	}

	if checksum != nil {
		trailer = slices.Concat(trailer[:checksum[2]], fmt.Appendf(nil, "%X", digest.Sum(nil)), trailer[checksum[3]:])
	}

	_, err = fmt.Fprintf(dst, "%sstartxref\n%d\n%%%%EOF\n", trailer, moved(pdf.xref)+int64(len(added)))
	if err != nil {
		return fmt.Errorf("write the PDF: %w", err)
	}

	return nil
}

// nextObject returns the first free object number.
func (pdf *writtenPDF) nextObject() int {
	return len(pdf.offsets)
}

func readAt(src io.ReaderAt, offset, size int64) ([]byte, error) {
	buf := make([]byte, size)

	n, err := src.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read the PDF: %w", err)
	}

	return buf[:n], nil
}
