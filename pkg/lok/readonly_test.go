package lok

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWithoutWritePermission(t *testing.T) {
	for _, mode := range []os.FileMode{0o644, 0o600, 0o664, 0o444} {
		path := filepath.Join(t.TempDir(), "input.docx")
		if err := os.WriteFile(path, nil, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}

		restore := withoutWritePermission(path)

		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := info.Mode().Perm(), mode&^0o222; got != want {
			t.Errorf("%o: mode during the load = %o, want %o", mode, got, want)
		}

		restore()

		info, err = os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != mode {
			t.Errorf("%o: mode after restore = %o", mode, got)
		}
	}

	// A missing file changes nothing and restores nothing.
	withoutWritePermission(filepath.Join(t.TempDir(), "missing"))()
}
