package lok

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// LibreOffice resolves a relative link against the folder it opens the document
// in, when it loads it. The PDF then shows that folder, which means nothing to
// its reader. The links to files below settle that: a link the document holds
// relative is relative to the PDF.

// drivePattern matches the start of a path on a Windows drive.
var drivePattern = regexp.MustCompile(`^[A-Za-z]:`)

// fileLink is a link LibreOffice may have resolved from a relative one.
type fileLink struct {
	object  pdfObject
	address pdfToken

	// relative is the address to write when it did.
	relative string

	// path is what [pathStart] returns for the link.
	path string

	// apart tells that the link has only the root in common with the folder of
	// the document.
	apart bool
}

// mayHoldFileLinks reports whether the PDF LibreOffice wrote at path may hold a
// link that [settleLinks] changes in an export that leaves nothing out. It reads
// the file from end to end, which costs less than its objects.
func mayHoldFileLinks(path string, opts Options) (found bool, err error) {
	// LibreOffice writes the address of the document as a relative one too when
	// it is asked for relative links.
	pattern := []byte("/URI(file:")
	if opts.ExportLinksRelativeFsys {
		pattern = []byte("/URI(")
	}

	pdf, err := os.Open(path) //nolint:gosec // the file the export just wrote.
	if err != nil {
		return false, fmt.Errorf("open the PDF: %w", err)
	}
	defer pdf.Close()

	buf := make([]byte, 256<<10)
	kept := 0

	for {
		n, err := pdf.Read(buf[kept:])
		if bytes.Contains(buf[:kept+n], pattern) {
			return true, nil
		}

		if errors.Is(err, io.EOF) {
			return false, nil
		}

		if err != nil {
			return false, fmt.Errorf("read the PDF: %w", err)
		}

		// The pattern may continue in what comes next.
		kept = copy(buf, buf[max(0, kept+n-len(pattern)+1):kept+n])
	}
}

// settleURI settles the link to address, a literal string, and reports whether it
// goes.
func (s *settler) settleURI(address pdfToken) bool {
	uri, fragment := literal(address.text), ""
	if i := strings.IndexByte(uri, '#'); i >= 0 {
		uri, fragment = uri[:i], uri[i:]
	}

	if s.isDocument(uri) {
		return true
	}

	document := strings.Split(s.addresses[0], "/")[1:]

	// LibreOffice resolves the links of a binary PowerPoint file against the root.
	if slices.Contains([]string{".ppt", ".pps", ".pot"}, strings.ToLower(filepath.Ext(s.addresses[0]))) {
		document = document[len(document)-1:]
	}

	path, isFile := strings.CutPrefix(uri, "file:///")
	segments := strings.Split(path, "/")

	// LibreOffice takes a package for a folder, and a link without "../" for one
	// to a file in it.
	if !isFile {
		if len(segments) > 1 && unescaped(segments[0]) == document[len(document)-1] {
			s.replace(address, address, literalString(strings.Join(segments[1:], "/")+fragment))
		}

		return false
	}

	if drivePattern.MatchString(path) {
		return false
	}

	shared := 0
	for shared < min(len(document), len(segments)) && unescaped(segments[shared]) == document[shared] {
		shared++
	}

	// LibreOffice escapes the "?" of a relative link, as if it were in the name of
	// the file.
	relative := strings.Replace(strings.Join(segments[shared:], "/"), "%3F", "?", 1)

	folders := len(document) - 1
	if shared < folders || folders == 0 {
		s.fileLinks = append(s.fileLinks, fileLink{
			object:   s.object,
			address:  address,
			relative: strings.Repeat("../", max(0, folders-shared)) + relative + fragment,
			path:     pathStart("/" + path),
			apart:    shared == 0 && folders > 0,
		})

		return false
	}

	// The folder of the document stands for an empty link.
	if relative == "" {
		return true
	}

	// The colon of a name would end a scheme.
	if name, _, _ := strings.Cut(relative, "/"); strings.Contains(name, ":") {
		relative = "./" + relative
	}

	s.replace(address, address, literalString(relative+fragment))

	return false
}

// settleFileLinks makes the links that lead out of the folder of the document
// relative, less those the document holds as they are.
func (s *settler) settleFileLinks() {
	if len(s.fileLinks) == 0 {
		return
	}

	paths := make(map[string]bool, len(s.fileLinks))
	for _, link := range s.fileLinks {
		paths[link.path] = false
	}

	climbs := findPaths(s.addresses[0], paths)

	for _, link := range s.fileLinks {
		// A document that cannot be read holds no link that climbs either. One of
		// its links to the folders of the server is no link of its author.
		if paths[link.path] || link.apart && !climbs {
			continue
		}

		s.object = link.object
		s.replace(link.address, link.address, literalString(link.relative))
	}
}

// findPaths sets to true each of paths that the document at path holds, and
// reports whether it holds a relative path that climbs. It reads the text of the
// parts of a package, and any other file as it is. What it cannot read holds
// nothing.
func findPaths(path string, paths map[string]bool) (climbs bool) {
	finder := pathFinder{paths: paths}

	parts, err := zip.OpenReader(path)
	if err != nil {
		file, err := os.Open(path) //nolint:gosec // the document LibreOffice opened.
		if err != nil {
			return false
		}
		defer file.Close()

		finder.read(file)

		return finder.climbs
	}
	defer parts.Close()

	for _, part := range parts.File {
		if !slices.Contains([]string{".xml", ".rels", ".htm", ".html", ".mht", ".rtf"}, strings.ToLower(filepath.Ext(part.Name))) {
			continue
		}

		text, err := part.Open()
		if err != nil {
			continue
		}

		finder.read(text)
		_ = text.Close()
	}

	return finder.climbs
}

// pathFinder looks for paths in the text of a document.
type pathFinder struct {
	paths  map[string]bool
	climbs bool
}

// read looks into text: in the longest runs of characters that every document
// writes the same way in a path.
func (f *pathFinder) read(text io.Reader) {
	const maxPath = 4096

	buf := make([]byte, 64<<10)
	run := make([]byte, 0, maxPath)

	for {
		n, err := text.Read(buf)
		for _, c := range buf[:n] {
			switch {
			case c == 0:
				// UTF-16 has one beside each ASCII character.
			case c == '\\':
				run = append(run, '/')
			case isPlain(c):
				run = append(run, c)
			case len(run) > 0:
				f.find(run)
				run = run[:0]
			}

			// No path is that long.
			if len(run) == maxPath {
				run = run[:0]
			}
		}

		if err != nil {
			f.find(run)
			return
		}
	}
}

func (f *pathFinder) find(run []byte) {
	f.climbs = f.climbs || bytes.Contains(run, []byte("../"))

	if !bytes.HasPrefix(run, []byte("/")) {
		return
	}

	// "file:///srv/a.docx" and "/srv/a.docx" are the same path.
	path := "/" + string(bytes.TrimLeft(run, "/"))
	if _, ok := f.paths[path]; ok {
		f.paths[path] = true
	}
}

// pathStart returns the start of an escaped path that every document writes the
// same way.
func pathStart(path string) string {
	end := 0
	for end < len(path) && isPlain(path[end]) {
		end++
	}

	return path[:end]
}

func isPlain(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '/' || c == '.' || c == '-' || c == '_'
}

// unescaped returns the segment of a path a URI holds escaped.
func unescaped(segment string) string {
	name, err := url.PathUnescape(segment)
	if err != nil {
		return segment
	}

	return name
}

// literalString returns the literal string of text, the reverse of [literal].
func literalString(text string) string {
	return "(" + strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(text) + ")"
}
