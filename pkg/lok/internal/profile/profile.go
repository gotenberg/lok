package profile

import (
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed assets/LokGeometry.xba
var moduleXBA string

// MacroURL is the runMacro URL of the document-preparation macro.
const MacroURL = "macro:///Standard.LokGeometry.Prepare"

// ResetLocaleMacroURL is the runMacro URL of the macro that empties the
// system locale.
const ResetLocaleMacroURL = "macro:///Standard.LokGeometry.ResetLocale"

// ProcessEventsMacroURL is the runMacro URL of the macro that runs the events
// LibreOffice queued, such as a document's load event.
const ProcessEventsMacroURL = "macro:///Standard.LokGeometry.ProcessEvents"

// StartFontTrackingMacroURL is the runMacro URL of the macro that starts
// recording which fonts LibreOffice draws the requested fonts with.
const StartFontTrackingMacroURL = "macro:///Standard.LokGeometry.StartFontTracking"

// FinishFontTrackingMacroURL is the runMacro URL of the macro that stops the
// recording and writes it to the file named by LOK_FONT_MAPPINGS.
const FinishFontTrackingMacroURL = "macro:///Standard.LokGeometry.FinishFontTracking"

// Install establishes the profile at profileDir using the LibreOffice in
// programPath, then adds the geometry macro to its Standard Basic library.
func Install(programPath, profileDir string) error {
	if err := establish(programPath, profileDir); err != nil {
		return err
	}

	standardDir := filepath.Join(profileDir, "user", "basic", "Standard")
	if _, err := os.Stat(standardDir); err != nil {
		return fmt.Errorf("standard basic library not created by establish: %w", err)
	}

	if err := os.WriteFile(filepath.Join(standardDir, "LokGeometry.xba"), []byte(moduleXBA), 0o600); err != nil {
		return fmt.Errorf("writing macro module: %w", err)
	}

	if err := registerModule(filepath.Join(standardDir, "script.xlb")); err != nil {
		return fmt.Errorf("registering macro module: %w", err)
	}

	return nil
}

// establish runs soffice once with --terminate_after_init so LibreOffice writes
// the profile registry and the default Standard Basic library. After this the
// profile is established and a later init keeps any macro on disk.
func establish(programPath, profileDir string) error {
	abs, err := filepath.Abs(profileDir)
	if err != nil {
		return fmt.Errorf("resolving profile path: %w", err)
	}

	userInstallation := (&url.URL{Scheme: "file", Path: abs}).String()

	cmd := exec.Command( //nolint:gosec // soffice path is derived from the caller's program directory
		filepath.Join(programPath, "soffice"),
		"--headless",
		"--invisible",
		"--nologo",
		"--norestore",
		"--terminate_after_init",
		"-env:UserInstallation="+userInstallation,
	)

	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("establishing profile via soffice: %w: %s", err, out)
	}

	return nil
}

// registerModule adds the LokGeometry element to the Standard library index at
// scriptXLB, preserving the existing modules. It is a no-op if already present.
func registerModule(scriptXLB string) error {
	data, err := os.ReadFile(scriptXLB)
	if err != nil {
		return err
	}

	content := string(data)
	if strings.Contains(content, `library:name="LokGeometry"`) {
		return nil
	}

	const closing = "</library:library>"

	idx := strings.LastIndex(content, closing)
	if idx < 0 {
		return fmt.Errorf("unexpected library index format in %s", scriptXLB)
	}

	merged := content[:idx] + ` <library:element library:name="LokGeometry"/>` + "\n" + content[idx:]

	return os.WriteFile(scriptXLB, []byte(merged), 0o600) //nolint:gosec // scriptXLB is inside the private profile directory Init creates, not a caller-controlled path
}
