package profile

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const standardIndex = `<?xml version="1.0" encoding="UTF-8"?>
<library:library xmlns:library="http://openoffice.org/2000/library" library:name="Standard" library:readonly="false" library:passwordprotected="false">
 <library:element library:name="Module1"/>
</library:library>
`

func TestRegisterModule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script.xlb")
	if err := os.WriteFile(path, []byte(standardIndex), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := registerModule(path); err != nil {
		t.Fatalf("registerModule: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(got), `library:name="Module1"`) {
		t.Error("existing Module1 element was removed")
	}

	if !strings.Contains(string(got), `library:name="LokGeometry"`) {
		t.Error("LokGeometry element was not added")
	}
}

func TestRegisterModule_Idempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script.xlb")
	if err := os.WriteFile(path, []byte(standardIndex), 0o600); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := registerModule(path); err != nil {
			t.Fatalf("registerModule: %v", err)
		}
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if n := strings.Count(string(got), `library:name="LokGeometry"`); n != 1 {
		t.Errorf("expected exactly one LokGeometry element, got %d", n)
	}
}

// TestModule_FilesAndErrors pins that the macro writes only the files the
// environment names, and that it hides no failure: Basic then stops, and the
// report lacks the word that tells it finished.
func TestModule_FilesAndErrors(t *testing.T) {
	var statements []string
	for line := range strings.Lines(html.UnescapeString(moduleXBA)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "'") {
			statements = append(statements, line)
		}
	}

	// The configuration node of the languages is not a file.
	const configuration = `"/org.openoffice.`

	path := regexp.MustCompile(`(?i)"(/|\\|[a-z]:\\|file:)`)
	banned := regexp.MustCompile(`(?i)\bOn (Local )?Error\b|^(Open|Kill|FileCopy|MkDir|Print|MsgBox)\b|\bShell\(`)
	variable := regexp.MustCompile(`Environ\((.{0,5})`)
	write := regexp.MustCompile(`\bWriteFile\((.{0,13})`)

	for _, statement := range statements {
		if path.MatchString(strings.ReplaceAll(statement, configuration, "")) {
			t.Errorf("an absolute path: %s", statement)
		}

		if banned.MatchString(statement) {
			t.Errorf("an error handler, a message or a file access: %s", statement)
		}

		for _, name := range variable.FindAllStringSubmatch(statement, -1) {
			if name[1] != `"LOK_` {
				t.Errorf("a variable lok does not set: %s", statement)
			}
		}

		for _, file := range write.FindAllStringSubmatch(statement, -1) {
			if file[1] != `Environ("LOK_` && !strings.HasPrefix(statement, "Sub WriteFile(") {
				t.Errorf("a file the environment does not name: %s", statement)
			}
		}
	}
}

// TestModule_ProcedureNames pins that no procedure has an I in its name. The
// small letter of I is not i in Turkish: once a document converts in that
// language, Basic no longer finds such a procedure, whatever the language of the
// next documents.
func TestModule_ProcedureNames(t *testing.T) {
	names := regexp.MustCompile(`(?m)^(?:Sub|Function) (\w+)`).FindAllStringSubmatch(moduleXBA, -1)
	if len(names) == 0 {
		t.Fatal("no procedure found")
	}

	for _, name := range names {
		if strings.Contains(name[1], "I") {
			t.Errorf("%s has an I in its name", name[1])
		}
	}
}
