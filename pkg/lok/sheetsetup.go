package lok

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// maxSheetRows is the number of rows of a LibreOffice sheet.
const maxSheetRows = 1_048_576

// validateSheetSetup returns [ErrInvalidPageSetup] when the rows to repeat are
// out of range, or when they, the grid or the headings come with sheets printed
// on a single page.
func validateSheetSetup(opts Options) error {
	if opts.SinglePageSheets {
		if opts.PrintGridlines != nil && *opts.PrintGridlines {
			return fmt.Errorf("%w: PrintGridlines and SinglePageSheets exclude each other", ErrInvalidPageSetup)
		}

		if opts.PrintHeadings != nil && *opts.PrintHeadings {
			return fmt.Errorf("%w: PrintHeadings and SinglePageSheets exclude each other", ErrInvalidPageSetup)
		}
	}

	if opts.RepeatRows == nil {
		return nil
	}

	if *opts.RepeatRows < 1 || *opts.RepeatRows > maxSheetRows {
		return fmt.Errorf("%w: RepeatRows is %d, want 1 to %d", ErrInvalidPageSetup, *opts.RepeatRows, maxSheetRows)
	}

	if opts.SinglePageSheets {
		return fmt.Errorf("%w: RepeatRows and SinglePageSheets exclude each other", ErrInvalidPageSetup)
	}

	return nil
}

// recalculation tells the preparation macro which formulas to compute again. Its
// values are the ones the macro reads.
type recalculation int

const (
	// recalculateNone prints the results of the file.
	recalculateNone recalculation = iota
	// recalculateAll computes every formula, whatever it costs.
	recalculateAll
	// recalculateAuto computes every formula, unless LibreOffice cannot compute
	// too many: see [lostResultsError].
	recalculateAuto
)

// recalculationFor returns what [Options.Recalculate] asks for, or else what
// the workbook at inputPath does.
func recalculationFor(opts Options, inputPath string) recalculation {
	switch {
	case opts.Recalculate:
		return recalculateAll
	case asksForCalculation(inputPath):
		return recalculateAuto
	default:
		return recalculateNone
	}
}

// sheetSetupParameter renders the "recalculate,rows,grid,headings" the
// preparation macro reads. It returns an empty string when neither opts nor
// formulas asks for any.
func sheetSetupParameter(opts Options, formulas recalculation) string {
	if formulas == recalculateNone && opts.RepeatRows == nil && opts.PrintGridlines == nil && opts.PrintHeadings == nil {
		return ""
	}

	rows := 0
	if opts.RepeatRows != nil {
		rows = *opts.RepeatRows
	}

	return strings.Join([]string{
		strconv.Itoa(int(formulas)),
		strconv.Itoa(rows),
		optionalMacroFlag(opts.PrintGridlines),
		optionalMacroFlag(opts.PrintHeadings),
	}, ",")
}

// optionalMacroFlag renders b as [macroFlag] does, and nil as an empty string.
func optionalMacroFlag(b *bool) string {
	if b == nil {
		return ""
	}

	return macroFlag(*b)
}

const (
	// maxWorkbookPart bounds what [fullCalcOnLoad] reads of the main part of a
	// workbook. calcPr follows the list of the sheets and the defined names.
	maxWorkbookPart = 16 << 20

	// maxSheetParts bounds what [hasStoredResult] reads of all the sheets.
	maxSheetParts = 1 << 30
)

// asksForCalculation reports whether the OOXML workbook at path asks for a full
// calculation when it is opened, and stores a result to replace. LibreOffice
// prints the stored results whatever the workbook asks, and computes the
// formulas that store none. It reports false for another format, or for a
// workbook it cannot read.
func asksForCalculation(path string) bool {
	if !slices.Contains([]string{".xlsx", ".xlsm", ".xltx", ".xltm"}, strings.ToLower(filepath.Ext(path))) {
		return false
	}

	workbook, err := zip.OpenReader(path)
	if err != nil {
		return false
	}

	defer workbook.Close()

	return fullCalcOnLoad(&workbook.Reader) && storesResult(&workbook.Reader)
}

// fullCalcOnLoad reports whether the calculation properties of workbook ask for
// a full calculation on load.
func fullCalcOnLoad(workbook *zip.Reader) bool {
	part, err := workbook.Open("xl/workbook.xml")
	if err != nil {
		return false
	}

	defer part.Close()

	decoder := xml.NewDecoder(io.LimitReader(part, maxWorkbookPart))
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}

		element, ok := token.(xml.StartElement)
		if !ok || element.Name.Local != "calcPr" {
			continue
		}

		for _, attribute := range element.Attr {
			if attribute.Name.Local == "fullCalcOnLoad" {
				return attribute.Value == "1" || attribute.Value == "true"
			}
		}

		return false
	}
}

// storesResult reports whether a formula of a sheet of workbook has a result.
func storesResult(workbook *zip.Reader) bool {
	left := int64(maxSheetParts)
	for _, file := range workbook.File {
		if !strings.HasPrefix(file.Name, "xl/worksheets/") || !strings.HasSuffix(file.Name, ".xml") {
			continue
		}

		part, err := file.Open()
		if err != nil {
			return false
		}

		sheet := &io.LimitedReader{R: part, N: left}
		found := hasStoredResult(sheet)
		left = sheet.N

		_ = part.Close()

		if found {
			return true
		}
	}

	return false
}

// hasStoredResult reports whether the sheet r holds has a formula followed by a
// value that is not empty: <f>A1*3</f><v>6</v>, with any prefix. It splits the
// text on the tags, as an XML decoder takes longer than LibreOffice's load of a
// large sheet.
func hasStoredResult(r io.Reader) bool {
	text := bufio.NewReaderSize(r, 64<<10)

	formula := false
	for tag := true; ; {
		// A tag and the text that follows it, up to the next one.
		piece, err := text.ReadSlice('<')

		if tag {
			name, rest, _ := bytes.Cut(piece, []byte(">"))
			if end := bytes.IndexAny(name, " \t\r\n"); end >= 0 {
				name = name[:end]
			}

			name = bytes.Trim(name, "/")
			if _, local, ok := bytes.Cut(name, []byte(":")); ok {
				name = local
			}

			switch string(name) {
			case "f":
				formula = true
			case "v":
				if formula && len(bytes.Trim(rest, "< \t\r\n")) > 0 {
					return true
				}
			case "c":
				formula = false
			}
		}

		// The rest of a piece longer than the buffer starts no tag.
		tag = !errors.Is(err, bufio.ErrBufferFull)
		if err != nil && tag {
			return false
		}
	}
}
