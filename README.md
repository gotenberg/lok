# lok

Go library and CLI providing CGO bindings to [LibreOfficeKit](https://docs.libreoffice.org/libreofficekit.html) for document-to-PDF conversion. It loads LibreOffice as an in-process shared library via `dlopen`, eliminating the need for Python or UNO sockets.

> [!NOTE]
> lok powers the LibreOffice conversions of [Gotenberg](https://github.com/gotenberg/gotenberg) 9. Its API is pre-1.0 and may change between releases.

## Prerequisites

Build and runtime dependencies (Debian/Ubuntu):

```bash
apt-get install -y \
  gcc \
  libc6-dev \
  libreoffice-core \
  libreoffice-writer \
  libreoffice-calc \
  libreoffice-impress \
  libreofficekit-dev \
  fontconfig \
  fonts-liberation
```

- **Go 1.27.5+** with `CGO_ENABLED=1`
- **gcc, libc6-dev**: C compiler and headers for CGO
- **libreoffice-core, -writer, -calc, -impress**: LibreOffice runtime
- **libreofficekit-dev**: C headers for the LibreOfficeKit API
- **fontconfig, fonts-liberation**: fonts for document rendering

## CLI

Prebuilt `lok` binaries for Linux (amd64, 386, arm64, armv7, ppc64le), the platforms Gotenberg ships, come with each [GitHub release](https://github.com/gotenberg/lok/releases). They need glibc 2.34+ and LibreOffice at runtime. The install script downloads one, verifies its checksum and installs it in `/usr/local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/gotenberg/lok/main/install.sh | sh
```

Set `LOK_VERSION=v1.2.3` to pin a release and `LOK_INSTALL_DIR` to install elsewhere.

The `cmd/lok` binary converts a single document to PDF:

```bash
go build -o lok ./cmd/lok

lok \
  --input-path input.docx \
  --output-path output.pdf \
  --libreoffice-program-path /usr/lib/libreoffice/program \
  --landscape \
  --quality 50 \
  --page-ranges "1-3"
```

Run `lok --help` for the full list of flags (page geometry, PDF export filter, viewer preferences).

`--output-format` saves an Office document instead of a PDF: `xlsx` for a spreadsheet, `docx` for a text document, `pptx` for a presentation. It upgrades a legacy file, such as an `.xls`:

```bash
lok --input-path input.xls --output-path output.xlsx --output-format xlsx
```

Such a save keeps the document as it is, tracked changes included. The load options, the page geometry, `--update-indexes` and `--disable-calc-header` still apply. The other options configure the PDF export and have no effect. A format that does not match the document, such as `xlsx` for a text document, fails.

By default, each run uses a private temporary LibreOffice user profile. `--user-profile-path` points LibreOffice at a directory you control instead, and lok leaves it in place on exit. Seed `<dir>/user/registrymodifications.xcu` beforehand to apply LibreOffice settings, for example a proxy or `BlockUntrustedRefererLinks`.

### Long-running mode

In long-running mode, the binary keeps a single LibreOffice instance alive and reads JSON requests from stdin:

```bash
lok --long-running --libreoffice-program-path /usr/lib/libreoffice/program
```

```json
{ "inputPath": "/tmp/in.docx", "outputPath": "/tmp/out.pdf", "landscape": true }
```

```json
{ "success": true }
```

A request takes the same options as the flags, in camel case, such as `outputFormat` for `--output-format`.

A successful response lists in `fontsMissing` the font families the document asks for that LibreOffice did not have and drew with another font. A metric-compatible replacement, such as Carlito for Calibri, keeps the layout and is not listed. An entry can be a `;`-separated list when the document names one, such as `Batang;바탕`. Single-shot mode prints the same list as a warning on stderr. A response to a request with an `outputFormat` other than `pdf` leaves out `fontsMissing`, `pageCount` and `hiddenSlides`.

```json
{ "success": true, "fontsMissing": ["Minion Pro"] }
```

`pageCount` is the number of pages `pageRanges` numbers: the pages of a text document, or the slides or drawing pages, hidden slides included. It is left out for a spreadsheet, and for a text document exported with `skipEmptyPages`, which numbers only the pages it keeps. `hiddenSlides` lists the 1-based numbers of a presentation's hidden slides: the export leaves them out unless `exportHiddenSlides`, and fails when `pageRanges` selects only hidden slides. A request with `"countPages": true` answers with both without exporting, so `outputPath` can be left out. A caller can then split a long document into several exports, each with its own `pageRanges`, so that LibreOffice holds the pictures of one part at a time.

A failed request also carries a `code`, so you can branch on it without parsing `error`: `invalid_request`, `invalid_password` (LibreOffice rejected the password given for an encrypted document), `load_failed`, `save_failed`, `office_destroyed`, `panic` or `unknown`.

```json
{
  "success": false,
  "code": "invalid_password",
  "error": "failed to load document: wrong document password"
}
```

This avoids the ~1-2s `lok_init` overhead per conversion.

## Recommended usage

**Prefer the CLI binary over embedding the library directly in your Go process.**

LibreOffice loads as a shared library (`dlopen`) and has characteristics that make in-process embedding difficult:

- **Memory leaks.** LibreOffice leaks ~0.5 MiB per conversion. `destroy()` + `lok_init()` does not fully reclaim memory because the shared library stays loaded without `dlclose`. The only reliable way to reclaim memory is process death.
- **No cancellation.** LibreOfficeKit calls are blocking C functions. Go contexts, timeouts, and cancellation do not interrupt them. A hung conversion will block the goroutine (and the underlying OS thread) indefinitely.
- **Signal handler conflicts.** LibreOffice installs signal handlers without `SA_ONSTACK`, which can crash the Go runtime. This requires `GODEBUG=asyncpreemptoff=1` as a workaround.
- **Not thread-safe.** A single LibreOfficeKit instance cannot be used from multiple goroutines concurrently, even for operations on different documents.

The `cmd/lok` binary sidesteps all of these: the caller spawns it as a subprocess, can kill it on timeout, and gets full memory reclamation on process exit. For batch workloads, the `--long-running` mode avoids re-initialization overhead while still allowing the caller to kill and restart the process when needed.

## Library usage

When embedding directly is acceptable (short-lived or controlled processes; otherwise prefer the CLI):

```go
import "github.com/gotenberg/lok/pkg/lok"

office, err := lok.Init("/usr/lib/libreoffice/program")
if err != nil {
    log.Fatal(err)
}

opts := lok.DefaultOptions()
opts.Landscape = true
opts.Quality = 50

report, err := lok.Convert(office, "input.docx", "output.pdf", opts)
if err != nil {
    log.Fatal(err)
}

if len(report.FontsMissing) > 0 {
    log.Printf("fonts missing: %v", report.FontsMissing)
}
```

`Options` configures the export: page orientation and paper size, page ranges, PDF/A conformance, image quality, watermark, and viewer preferences. `DefaultOptions` follows LibreOffice's own defaults, but leaves comments and the blank pages Writer inserts as they are (`ExportNotes` and `SkipEmptyPages` off). `BuildFilterOptions` sends every option, so LibreOffice's defaults never apply.

`Locale` takes a BCP 47 language tag such as `en-AU` or `de-DE` and formats the document's locale-dependent content with it: built-in date, number and currency formats, date fields, and the fallback paper size of a document that sets none. Empty follows the system locale, as `soffice` does. LibreOfficeKit applies a language to the whole process and keeps it, so lok puts the system locale back before a load without one; that costs one empty spreadsheet load, only after a load that set a language.

> [!WARNING]
> Calling `Close` (or `Lifecycle.Close`) is optional and usually best skipped: LibreOffice's `destroy()` can crash the Go runtime on shutdown (it installs signal handlers without `SA_ONSTACK`). Prefer letting process exit reclaim resources, or run with `GODEBUG=asyncpreemptoff=1`.

> [!NOTE]
> Page geometry (`Landscape`, `PaperFormat`, `PaperWidth`/`PaperHeight`) is applied by a Basic macro, which LibreOfficeKit cannot do through a UNO dispatch. `Init` creates a private user profile, establishes it with a one-time `soffice` run, installs the macro, and removes the profile on `Close`. Documents load with macro execution on at LibreOffice's "very high" security level and no trusted location, so their own macros don't run unless `EnableMacros` is set: since LibreOffice 26.8.2, a load with macros off blocks every macro, this one included. LibreOffice queues a document's load event instead of firing it, so with `EnableMacros` lok processes that queue right after the load, and the macros bound to the event run before export.

### Lifecycle

`Lifecycle` reuses one `Office` across conversions and trims LibreOffice's leaked memory on a schedule:

```go
lc, err := lok.NewLifecycle(lok.LifecycleConfig{
    ProgramPath:  "/usr/lib/libreoffice/program",
    TrimInterval: 10,
})
if err != nil {
    log.Fatal(err)
}

report, err := lc.Convert("input.docx", "output.pdf", lok.DefaultOptions())
```

## Contributing

- Contributing guide: [CONTRIBUTING.md](CONTRIBUTING.md)
- Bug reports: [GitHub Issues](https://github.com/gotenberg/lok/issues)
- Security vulnerabilities: [SECURITY.md](SECURITY.md)
