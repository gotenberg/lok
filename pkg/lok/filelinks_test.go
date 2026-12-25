package lok

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// writeParts writes a package at path with the text of each of parts, by name.
func writeParts(t *testing.T, path string, parts map[string]string) {
	t.Helper()

	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	w := zip.NewWriter(file)
	for name, text := range parts {
		part, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := part.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestSettleLinks_Files pins the address of each link to a file. The document is
// in DIR/a b, and holds text: in UTF-16 for a binary format. UP climbs from its
// folder to the root.
func TestSettleLinks_Files(t *testing.T) {
	const kept = "kept"

	tests := map[string]struct {
		name, text, link, want string
	}{
		"beside the document":          {"d.docx", "", "file://DIR/a%20b/other.docx", "other.docx"},
		"place in a file":              {"d.docx", "", "file://DIR/a%20b/sub/other.docx#Part", "sub/other.docx#Part"},
		"folder":                       {"d.docx", "", "file://DIR/a%20b/sub/", "sub/"},
		"folder of the document":       {"d.html", "", "file://DIR/a%20b/", ""},
		"place not in the document":    {"d.docx", "", "file://DIR/a%20b/d.docx#Missing", ""},
		"escapes":                      {"d.docx", "", `file://DIR/a%20b/%C3%A9%20\(1\).docx`, `%C3%A9%20\(1\).docx`},
		"query":                        {"d.html", "", "file://DIR/a%20b/page.html%3Fa=1&b=%3F", "page.html?a=1&b=%3F"},
		"colon":                        {"d.docx", "", "file://DIR/a%20b/a:b.docx", "./a:b.docx"},
		"in the package":               {"d.odt", "", "file://DIR/a%20b/d.odt/www.example.com", "www.example.com"},
		"in the package relative":      {"d.odt", "", "d.odt/www.example.com#a", "www.example.com#a"},
		"relative":                     {"d.odt", "", "../../srv/a.docx", kept},
		"parent folder":                {"d.docx", "", "file://DIR/up.docx", "../up.docx"},
		"parent folder not readable":   {"d.doc", "", "file://DIR/up.docx", "../up.docx"},
		"parent folder as written":     {"d.html", `<a href="file://DIR/up.docx#a">`, "file://DIR/up.docx#a", kept},
		"parent folder in a part":      {"d.docx", `<Relationship Target="file://DIR/my%20up.docx"/>`, "file://DIR/my%20up.docx", kept},
		"parent folder in UTF-16":      {"d.doc", `file://DIR/up.docx`, "file://DIR/up.docx", kept},
		"parent folder name elsewhere": {"d.html", `<a href="../up.docx">DIR/up.doc</a>`, "file://DIR/up.docx", "../up.docx"},
		"other folder":                 {"d.docx", `<Relationship Target="file:///srv-1/a.docx"/><Relationship Target="../b.docx"/>`, "file:///srv-1/a.docx", kept},
		"other folder without scheme":  {"d.docx", `<Relationship Target="/srv-1/a.docx"/><Relationship Target="../b.docx"/>`, "file:///srv-1/a.docx", kept},
		"other folder not readable":    {"d.doc", "", "file:///srv-1/a.docx", kept},
		"up to the root":               {"d.docx", `<Relationship Target="../../../../../srv-1/a.docx"/>`, "file:///srv-1/a.docx", "UPsrv-1/a.docx"},
		"up to the root backslashes":   {"d.docx", `<Relationship Target="..\..\srv-1\a.docx"/>`, "file:///srv-1/a.docx", "UPsrv-1/a.docx"},
		"drive":                        {"d.docx", `<Relationship Target="../b.docx"/>`, "file:///C:/docs/a.docx", kept},
		"share":                        {"d.docx", `<Relationship Target="../b.docx"/>`, "file://server/share/a.docx", kept},
		"web":                          {"d.docx", `<Relationship Target="../b.docx"/>`, "https://example.com/a?b=file:///c#d", kept},
		"binary PowerPoint":            {"d.ppt", "", "file:///other.docx", "other.docx"},
		"binary PowerPoint parent":     {"d.PPT", "", "file:///../up.docx", "../up.docx"},
		"binary PowerPoint as written": {"d.ppt", `file:///srv-1/a.docx`, "file:///srv-1/a.docx", kept},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			expand := strings.NewReplacer("DIR", dir, "UP", strings.Repeat("../", strings.Count(dir, "/")+1)).Replace

			if err := os.Mkdir(filepath.Join(dir, "a b"), 0o700); err != nil {
				t.Fatal(err)
			}

			input := filepath.Join(dir, "a b", tc.name)
			if ext := filepath.Ext(tc.name); ext == ".docx" || ext == ".odt" {
				writeParts(t, input, map[string]string{
					"word/media/image1.png":        "file://" + dir + "/up.docx",
					"word/_rels/document.xml.rels": expand(tc.text),
				})
			} else {
				text := expand(tc.text)
				if ext != ".html" {
					text = strings.Join(strings.Split(text, ""), "\x00")
				}

				if err := os.WriteFile(input, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			link := "/A<</Type/Action/S/URI/URI(" + expand(tc.link) + ")>>"

			got := revisePDF(t, linkedPDF(link), func(path string) error {
				return settleLinks(path, input, Options{}, pageLinks{})
			})

			want := "/A<</Type/Action/S/URI/URI(" + expand(tc.want) + ")>>/StructParent"
			switch tc.want {
			case kept:
				want = link
			case "":
				want = "/Annots[  ]"
			}

			if !strings.Contains(got, want) {
				t.Errorf("no %q in:\n%s", want, got)
			}
		})
	}
}

// TestPathFinder pins that a path is found wherever a read ends.
func TestPathFinder(t *testing.T) {
	text := strings.Repeat("a/", 5000) + ` "../b" file:///srv/a.docx`

	for name, reader := range map[string]io.Reader{
		"one read":   strings.NewReader(text),
		"many reads": iotest.OneByteReader(strings.NewReader(text)),
	} {
		paths := map[string]bool{"/srv/a.docx": false, "/srv/b.docx": false, "/a.docx": false}
		finder := pathFinder{paths: paths}
		finder.read(reader)

		if !finder.climbs || !paths["/srv/a.docx"] || paths["/srv/b.docx"] || paths["/a.docx"] {
			t.Errorf("%s: climbs %t, %v", name, finder.climbs, paths)
		}
	}
}

// TestMayHoldFileLinks pins the links to look for, wherever a read ends.
func TestMayHoldFileLinks(t *testing.T) {
	relative := Options{ExportLinksRelativeFsys: true}

	for name, tc := range map[string]struct {
		text string
		opts Options
		want bool
	}{
		"none":                        {"/Type/Catalog", Options{}, false},
		"web":                         {"/URI/URI(https://example.com/)", Options{}, false},
		"file":                        {"/URI/URI(file:///a)", Options{}, true},
		"file over the end of a read": {strings.Repeat(" ", 256<<10-5) + "/URI(file:///a)", Options{}, true},
		"file at the end":             {strings.Repeat(" ", 1<<20) + "/URI(file:", Options{}, true},
		"relative":                    {"/URI/URI(a.docx)", Options{}, false},
		"relative links asked for":    {"/URI/URI(a.docx)", relative, true},
		"no link, relative asked for": {"/URI/A", relative, false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.pdf")
			if err := os.WriteFile(path, []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}

			got, err := mayHoldFileLinks(path, tc.opts)
			if err != nil || got != tc.want {
				t.Errorf("mayHoldFileLinks() = %t, %v, want %t", got, err, tc.want)
			}
		})
	}
}
