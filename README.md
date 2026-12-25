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

A successful response lists in `fontsMissing` the font families the document asks for that LibreOffice did not have and drew with another font. A metric-compatible replacement, such as Carlito for Calibri, keeps the layout and is not listed. An entry can be a `;`-separated list when the document names one, such as `Batang;바탕`. Single-shot mode prints the same list as a warning on stderr.

```json
{ "success": true, "fontsMissing": ["Minion Pro"] }
```

`pageCount` is the number of pages `pageRanges` numbers: the pages of a text document, or the slides or drawing pages, hidden slides included. It is left out for a spreadsheet, and for a text document exported with `skipEmptyPages`, which numbers only the pages it keeps. `hiddenSlides` lists the 1-based numbers of a presentation's hidden slides: the export leaves them out unless `exportHiddenSlides`, and fails when `pageRanges` selects only hidden slides. A request with `"countPages": true` answers with both without exporting, so `outputPath` can be left out. A caller can then split a long document into several exports, each with its own `pageRanges`, so that LibreOffice holds the pictures of one part at a time.

A failed request also carries a `code`, so you can branch on it without parsing `error`: `invalid_request`, `invalid_password` (LibreOffice rejected the password given for an encrypted document), `margins_too_large` (the margins leave no room for the content on a page), `unknown_sheet` (the workbook has no sheet of a name or a number that `sheets` or `sheetNumbers` selects), `repeat_rows_too_large` (the repeated rows leave no room for the others on a page), `load_failed`, `save_failed`, `office_destroyed`, `panic` or `unknown`.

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

`Options` configures the export: page orientation, paper size and margins, fit of the sheets to a number of pages, choice of the sheets, repeated rows, gridlines and headings, CSV separators, page ranges, PDF/A conformance, image quality, watermark, and viewer preferences. `DefaultOptions` follows LibreOffice's own defaults, but leaves comments and the blank pages Writer inserts as they are (`ExportNotes` and `SkipEmptyPages` off). `BuildFilterOptions` sends every option, so LibreOffice's defaults never apply.

`Locale` takes a BCP 47 language tag such as `en-AU` or `de-DE` and formats the document's locale-dependent content with it: built-in date, number and currency formats, date fields, and the fallback paper size of a document that sets none. Empty follows the system locale, as `soffice` does. LibreOfficeKit applies a language to the whole process and keeps it, so lok puts the system locale back before a load without one; that costs one empty spreadsheet load, only after a load that set a language.

`PaperFormat` gives every page the same paper, in portrait unless `Landscape` is set. With `KeepPageOrientation`, a landscape page takes that paper in landscape. The text of a document and the rows of a sheet flow again on the new page. A slide, a drawing or a picture scales down to fit the paper instead, and is centered on it: it never grows. Its links, comments, form fields, bookmarks and tags follow.

```go
opts.PaperFormat = lok.PaperFormatA4
opts.KeepPageOrientation = true // a landscape page stays landscape
```

`MarginTop`, `MarginRight`, `MarginBottom` and `MarginLeft` set the distance from the edges of the page to its content, in 1/100 mm, for spreadsheets and text documents. A nil side keeps the document's own margin, and 0 is a margin. A header or a footer that no longer fits moves toward the edge, then pushes the content: it never overlaps it. Margins that leave no room for the content on a page that prints fail with `ErrMarginsTooLarge`. `FitToPagesWide` and `FitToPagesTall` shrink each sheet of a spreadsheet to print on at most that many pages across and down. LibreOffice shrinks no further than 10%, so a very large sheet can take more.

```go
opts.MarginTop = new(1000)   // 10 mm
opts.FitToPagesWide = new(1) // one page across, as many down as needed
```

The hidden sheets of a spreadsheet stay out of the PDF, even those with a print range, unless `ExportHiddenSheets` is set. `Sheets` and `SheetNumbers` print only the sheets they name or number, hidden or not, in the order of the workbook, and a sheet that is not there fails with `ErrUnknownSheet`. A sheet left out stays in the workbook, so formulas and charts that read it show the same values. With `SinglePageSheets`, an empty sheet has no page.

In a spreadsheet, `PageRanges` numbers the pages that print: with `SinglePageSheets`, `"2"` is the second of the sheets left once the hidden, unselected and empty ones are out. A link to a page or a sheet that is left out keeps its text and leads nowhere. The others lead to the page of their target, except those LibreOffice does not tell the target of: on the ordinary pages of a spreadsheet, or in a presentation with hidden slides, a link to a page whose number in the document is past the page count of the PDF.

```go
opts.Sheets = []string{"Budget", "2026"} // or by position, from 1:
opts.SheetNumbers = []int{1, 3}
```

A relative link to a file stays relative: `other.docx` is the file of that name beside the PDF, and never shows the folder the document was converted in. A link to a place the document does not have keeps its text and leads nowhere. An absolute link to a file stays as it is, unless the file is in the folder of the document, or `ExportLinksRelativeFsys` is set.

`RepeatRows` prints the first rows of each sheet at the top of every page the sheet takes, in place of the rows the workbook repeats. Rows that leave no room for the others fail with `ErrRepeatRowsTooLarge`. `PrintGridlines` and `PrintHeadings` print the lines between the cells, and the column letters and row numbers; nil keeps the workbook's own setting, and false turns it off. None of them combines with `SinglePageSheets`, except false. `Recalculate` computes the formulas of a workbook again instead of printing the results it stores, and a formula LibreOffice cannot compute, such as a call to a macro or to another file, keeps its stored result. lok also computes the formulas of an Excel workbook that asks for it (`fullCalcOnLoad`), as those of openpyxl and XlsxWriter do. No stored result then turns into an error, and lok prints them all as they are when more than 2000 would.

```go
opts.RepeatRows = new(1)        // the header row on every page
opts.PrintGridlines = new(true)
```

A `.csv`, `.tsv` or `.txt` file is read in UTF-8 or UTF-16 when it starts with a byte order mark, and in UTF-8 when all of it is valid UTF-8. Otherwise `Locale` tells the code page, such as Windows-1251 for `ru` or Shift_JIS for `ja`. Without such a locale, a text that looks Western is read in Windows-1252, and LibreOffice guesses for any other. `CSVSeparators` lists the characters that separate the cells: the comma, the semicolon and the tab by default, the tab alone for a `.tsv` file. A first line such as `sep=;` names the separator of the file, which `CSVSeparators` replaces, and never prints. `CSVAsText` prints the cells as the file has them, so that `00123` keeps its zeros and `1/2` is no date.

```go
opts.CSVSeparators = ";"
opts.CSVAsText = true
```

A field that shows where the file is, such as `FILENAME \p` in Word or `&[Path]&[File]` in the header of a workbook, prints the folder the document was converted in. Set `HideDocumentFolder` to print the name of the file alone. A field that shows only the folder then prints nothing, except Excel's `&[Path]`, which prints the name.

```go
opts.HideDocumentFolder = true // "report.docx", not "/srv/uploads/report.docx"
```

> [!WARNING]
> Calling `Close` (or `Lifecycle.Close`) is optional and usually best skipped: LibreOffice's `destroy()` can crash the Go runtime on shutdown (it installs signal handlers without `SA_ONSTACK`). Prefer letting process exit reclaim resources, or run with `GODEBUG=asyncpreemptoff=1`.

> [!NOTE]
> Page geometry (`Landscape`, `PaperFormat`, `PaperWidth`/`PaperHeight`, the margins, the fit to pages and the choice of the sheets) and the other sheet options are applied by a Basic macro, which LibreOfficeKit cannot do through a UNO dispatch. `Init` creates a private user profile, establishes it with a one-time `soffice` run, installs the macro, and removes the profile on `Close`. Documents load with macro execution on at LibreOffice's "very high" security level and no trusted location, so their own macros don't run unless `EnableMacros` is set: since LibreOffice 26.8.2, a load with macros off blocks every macro, this one included. LibreOffice queues a document's load event instead of firing it, so with `EnableMacros` lok processes that queue right after the load, and the macros bound to the event run before export.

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
