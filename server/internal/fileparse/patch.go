package fileparse

// patch.go: edits cells of an xlsx workbook without rewriting it (xlsx_patch.rs): only the edited <c> elements of
// the sheet XML change, workbook.xml gets fullCalcOnLoad, and every other zip entry is copied with its compressed
// bytes unchanged, so formats, charts, macros and everything Orbit does not know stay. Runs in the limited child
// process, because the input comes from outside.

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxEdits      = 5_000
	maxCellChars  = 32_767
	maxRow        = 1_048_576
	maxColumn     = 16_383
	maxUint32     = ^uint32(0)
	patchReadable = "the file cannot be changed: it is damaged, or not an xlsx file"
)

// afterCalcPr are the elements of CT_Workbook that come after calcPr.
var afterCalcPr = []string{"oleSize", "customWorkbookViews", "pivotCaches", "smartTagPr", "smartTagTypes",
	"webPublishing", "fileRecoveryPr", "webPublishObjects", "extLst"}

// CellEdit is one changed cell.
type CellEdit struct {
	// Cell is the cell in A1 style, for example B2.
	Cell string `json:"cell"`
	// Value is the new value. Empty clears the cell and keeps its format.
	Value string `json:"value"`
}

// PatchRequest is the cells to change on Sheet (default: the first sheet).
type PatchRequest struct {
	Sheet *string    `json:"sheet"`
	Edits []CellEdit `json:"edits"`
}

// PatchError is why a workbook did not change. Kind is the Rust variant (snake case); Cell or Sheet its value.
type PatchError struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

func (e *PatchError) Error() string {
	switch e.Kind {
	case "formula":
		return fmt.Sprintf("cell %s holds a formula, and formula cells are read-only", e.Value)
	case "table_header":
		return fmt.Sprintf("cell %s is a table header, which cannot change here", e.Value)
	case "protected":
		return fmt.Sprintf("sheet \"%s\" is protected", e.Value)
	case "invalid_cell":
		return fmt.Sprintf("\"%s\" is not a cell", e.Value)
	case "invalid_value":
		return fmt.Sprintf("the value for cell %s is too long or has characters a workbook cannot hold", e.Value)
	case "too_many_edits":
		return "too many cells in one save"
	case "unknown_sheet":
		return "the workbook has no such sheet"
	case "limit":
		return "the file is over a limit"
	}
	return patchReadable
}

// Code is the problem code of the error (page_file_routes.rs patch_problem).
func (e *PatchError) Code() string {
	switch e.Kind {
	case "formula", "table_header", "protected":
		return "cell_read_only"
	case "invalid_cell", "invalid_value", "too_many_edits", "unknown_sheet":
		return "validation_failed"
	case "limit":
		return "file_over_limit"
	}
	return "file_unreadable"
}

func patchErr(kind string, value ...string) *PatchError {
	e := &PatchError{Kind: kind}
	if len(value) > 0 {
		e.Value = value[0]
	}
	return e
}

func unreadable() *PatchError { return patchErr("unreadable") }

func fromParse(err error) *PatchError {
	switch {
	case errors.Is(err, ErrLimit):
		return patchErr("limit")
	case errors.Is(err, ErrUnknownSheet):
		return patchErr("unknown_sheet")
	}
	return unreadable()
}

type position = [2]uint32
type cellRange = [2]position

func parseRange(text string) (cellRange, bool) {
	text = strings.ReplaceAll(text, "$", "")
	if from, to, ok := strings.Cut(text, ":"); ok {
		a, okA := ParseCell(from)
		b, okB := ParseCell(to)
		return cellRange{a, b}, okA && okB
	}
	a, ok := ParseCell(text)
	return cellRange{a, a}, ok
}

func inRange(r cellRange, p position) bool {
	return p[0] >= r[0][0] && p[0] <= r[1][0] && p[1] >= r[0][1] && p[1] <= r[1][1]
}

func escapeXML(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(text)
}

func prefixOf(name xml.Name) string {
	if name.Space == "" {
		return ""
	}
	return name.Space + ":"
}

func validValue(value string) bool {
	if utf8.RuneCountInString(value) > maxCellChars {
		return false
	}
	for _, c := range value {
		if (c < ' ' && c != '\t' && c != '\n' && c != '\r') || c == '￾' || c == '￿' {
			return false
		}
	}
	return true
}

// isNumber is a number as a spreadsheet writes it. 007 and +1 stay text.
func isNumber(value string) bool {
	digits := strings.TrimPrefix(value, "-")
	mantissa := digits
	if at := strings.IndexAny(digits, "eE"); at >= 0 {
		mantissa = digits[:at]
	}
	whole, _, _ := strings.Cut(mantissa, ".")
	if whole == "" || strings.Trim(whole, "0123456789") != "" || (whole != "0" && strings.HasPrefix(whole, "0")) {
		return false
	}
	if strings.Trim(value, "0123456789.-+eE") != "" {
		return false
	}
	number, err := strconv.ParseFloat(value, 64)
	return err == nil && !isInf(number)
}

func isInf(f float64) bool { return f > 1.7976931348623157e308 || f < -1.7976931348623157e308 }

// dateSerial is 2026-10-30 or 2026-10-30 14:00:00 as the serial number of a date cell.
func dateSerial(value string, date1904 bool) (float64, bool) {
	moment, err := time.Parse("2006-01-02 15:04:05", value)
	if err != nil {
		if moment, err = time.Parse("2006-01-02", value); err != nil {
			return 0, false
		}
	}
	epoch := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if date1904 {
		epoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	seconds := int64(moment.Sub(epoch) / time.Second)
	// Before March 1900 the serials of the 1900 system are off by Excel's leap year bug.
	if seconds < 61*86_400 {
		return 0, false
	}
	return float64(seconds) / 86_400, true
}

type sheetContext struct {
	prefix string
	// dates are the cells of date format among the edited ones; only they turn a date text into a serial.
	dates    map[position]bool
	date1904 bool
}

// cellXML is the new element of a cell. oldType is its t, and style its s.
func cellXML(context *sheetContext, at position, style, oldType *string, value string) string {
	c, v := context.prefix+"c", context.prefix+"v"
	name := CellName(at[0], at[1])
	styleText := ""
	if style != nil {
		styleText = ` s="` + escapeXML(*style) + `"`
	}
	if value == "" {
		if styleText == "" {
			return ""
		}
		return "<" + c + ` r="` + name + `"` + styleText + "/>"
	}
	old := ""
	if oldType != nil {
		old = *oldType
	}
	wasText := old == "s" || old == "str" || old == "inlineStr"
	if old == "b" && (value == "TRUE" || value == "FALSE") {
		bit := "0"
		if value == "TRUE" {
			bit = "1"
		}
		return "<" + c + ` r="` + name + `"` + styleText + ` t="b"><` + v + ">" + bit + "</" + v + "></" + c + ">"
	}
	if context.dates[at] {
		if serial, ok := dateSerial(value, context.date1904); ok {
			return "<" + c + ` r="` + name + `"` + styleText + "><" + v + ">" + formatFloat(serial) + "</" + v + "></" +
				c + ">"
		}
	}
	if !wasText && isNumber(value) {
		return "<" + c + ` r="` + name + `"` + styleText + "><" + v + ">" + value + "</" + v + "></" + c + ">"
	}
	is, t := context.prefix+"is", context.prefix+"t"
	return "<" + c + ` r="` + name + `"` + styleText + ` t="inlineStr"><` + is + "><" + t +
		` xml:space="preserve">` + escapeXML(value) + "</" + t + "></" + is + "></" + c + ">"
}

// edits is the pending edits in cell order (the BTreeMap of Rust).
type edits struct {
	values map[position]string
}

func (e *edits) sorted() []position {
	keys := make([]position, 0, len(e.values))
	for key := range e.values {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	return keys
}

type editedCell struct {
	at    position
	value string
}

// takeRowBefore removes the edits of row before column.
func (e *edits) takeRowBefore(row, before uint32) []editedCell {
	var taken []editedCell
	for _, key := range e.sorted() {
		if key[0] == row && key[1] < before {
			taken = append(taken, editedCell{key, e.values[key]})
			delete(e.values, key)
		}
	}
	return taken
}

func (e *edits) rowEdited(row uint32) bool {
	for key := range e.values {
		if key[0] == row {
			return true
		}
	}
	return false
}

func newCells(context *sheetContext, cells []editedCell) string {
	var out strings.Builder
	for _, cell := range cells {
		out.WriteString(cellXML(context, cell.at, nil, nil, cell.value))
	}
	return out.String()
}

// takeRowsBefore is new <row> elements for the edits in rows before beforeRow.
func takeRowsBefore(context *sheetContext, e *edits, beforeRow uint32) string {
	var out strings.Builder
	for {
		keys := e.sorted()
		if len(keys) == 0 || keys[0][0] >= beforeRow {
			return out.String()
		}
		row := keys[0][0]
		cells := newCells(context, e.takeRowBefore(row, maxUint32))
		if cells != "" {
			name := context.prefix + "row"
			out.WriteString("<" + name + ` r="` + strconv.FormatUint(uint64(row), 10) + `">` + cells + "</" + name + ">")
		}
	}
}

// withoutAttribute is an opening tag without the attribute name.
func withoutAttribute(tag, name string) string {
	marker := " " + name + "="
	at := strings.Index(tag, marker)
	if at < 0 {
		return tag
	}
	value := at + len(marker)
	if value >= len(tag) {
		return tag
	}
	quote := tag[value]
	closing := strings.IndexByte(tag[value+1:], quote)
	if closing < 0 {
		return tag
	}
	return tag[:at] + tag[value+1+closing+1:]
}

type splice struct {
	start, end int
	text       string
}

func apply(text string, splices []splice) string {
	sort.SliceStable(splices, func(i, j int) bool {
		if splices[i].start != splices[j].start {
			return splices[i].start < splices[j].start
		}
		return splices[i].end < splices[j].end
	})
	var out strings.Builder
	at := 0
	for _, s := range splices {
		out.WriteString(text[at:s.start])
		out.WriteString(s.text)
		at = s.end
	}
	out.WriteString(text[at:])
	return out.String()
}

// xmlEvent is a tag of a document with its byte range: start or empty element (Empty), or end.
type xmlEvent struct {
	start, end int
	open       *xml.StartElement
	close      *xml.EndElement
	empty      bool
}

// events walks the tags of text with their byte ranges.
func events(text string, each func(xmlEvent) error) error {
	decoder := xml.NewDecoder(strings.NewReader(text))
	skipClose := false
	for {
		start := int(decoder.InputOffset())
		token, err := decoder.RawToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return unreadable()
		}
		end := int(decoder.InputOffset())
		switch t := token.(type) {
		case xml.StartElement:
			empty := end >= 2 && text[end-2:end] == "/>"
			skipClose = empty
			if err := each(xmlEvent{start: start, end: end, open: &t, empty: empty}); err != nil {
				return err
			}
		case xml.EndElement:
			if skipClose {
				skipClose = false
				continue
			}
			if err := each(xmlEvent{start: start, end: end, close: &t}); err != nil {
				return err
			}
		}
	}
}

type openCell struct {
	at         position
	start      int
	style      *string
	oldType    *string
	hasFormula bool
}

func optionalAttr(start xml.StartElement, local string) *string {
	if value, ok := hasAttr(start, local); ok {
		return &value
	}
	return nil
}

func patchSheet(text string, all map[position]string, sheet string, dates map[position]bool,
	date1904 bool) (string, error) {
	context := &sheetContext{dates: dates, date1904: date1904}
	pending := &edits{values: map[position]string{}}
	for key, value := range all {
		pending.values[key] = value
	}
	var (
		splices                  []splice
		inData, foundData, inRow bool
		row, column              uint32
		open                     *openCell
		formulaRanges            []cellRange
		protected                bool
		dimStart, dimEnd         int
		dimension                *cellRange
		hasDimension             bool
	)
	err := events(text, func(event xmlEvent) error {
		if event.open != nil {
			tag := *event.open
			switch tag.Name.Local {
			case "dimension":
				if !inData && event.empty {
					hasDimension, dimStart, dimEnd = true, event.start, event.end
					dimension = nil
					if r, ok := parseRange(attr(tag, "ref")); ok {
						dimension = &r
					}
				}
			case "sheetProtection":
				protected = isTrue(attr(tag, "sheet"))
			case "sheetData":
				foundData = true
				context.prefix = prefixOf(tag.Name)
				if event.empty {
					name := context.prefix + "sheetData"
					rows := takeRowsBefore(context, pending, maxUint32)
					splices = append(splices, splice{event.start, event.end, "<" + name + ">" + rows + "</" + name + ">"})
				} else {
					inData = true
				}
			case "row":
				if !inData {
					return nil
				}
				number := row + 1
				if value, ok := hasAttr(tag, "r"); ok {
					if parsed, err := strconv.ParseUint(value, 10, 32); err == nil {
						number = uint32(parsed)
					}
				}
				if number <= row || number > maxRow {
					return unreadable()
				}
				if rows := takeRowsBefore(context, pending, number); rows != "" {
					splices = append(splices, splice{event.start, event.start, rows})
				}
				row, column = number, 0
				edited := pending.rowEdited(row)
				if event.empty {
					if edited {
						cells := newCells(context, pending.takeRowBefore(row, maxUint32))
						opening := withoutAttribute(text[event.start:event.end-2], "spans")
						splices = append(splices, splice{event.start, event.end,
							opening + ">" + cells + "</" + prefixOf(tag.Name) + tag.Name.Local + ">"})
					}
				} else {
					inRow = true
					if edited {
						opening := text[event.start:event.end]
						if clean := withoutAttribute(opening, "spans"); clean != opening {
							splices = append(splices, splice{event.start, event.end, clean})
						}
					}
				}
			case "c":
				if !inRow {
					return nil
				}
				at := position{row, column}
				if name, ok := hasAttr(tag, "r"); ok {
					parsed, valid := ParseCell(strings.ReplaceAll(name, "$", ""))
					if !valid {
						return unreadable()
					}
					at = parsed
				}
				if at[0] != row || (at[1] < column && column > 0) {
					return unreadable()
				}
				column = at[1] + 1
				if before := pending.takeRowBefore(row, at[1]); len(before) > 0 {
					splices = append(splices, splice{event.start, event.start, newCells(context, before)})
				}
				cell := &openCell{at: at, start: event.start, style: optionalAttr(tag, "s"),
					oldType: optionalAttr(tag, "t")}
				if event.empty {
					if value, ok := pending.values[at]; ok {
						delete(pending.values, at)
						splices = append(splices, splice{event.start, event.end,
							cellXML(context, at, cell.style, cell.oldType, value)})
					}
				} else {
					open = cell
				}
			case "f":
				if open != nil {
					open.hasFormula = true
					if kind := attr(tag, "t"); kind == "array" || kind == "dataTable" {
						if r, ok := parseRange(attr(tag, "ref")); ok {
							formulaRanges = append(formulaRanges, r)
						}
					}
				}
			}
			return nil
		}
		switch event.close.Name.Local {
		case "c":
			if inRow && open != nil {
				cell := open
				open = nil
				if value, ok := pending.values[cell.at]; ok {
					delete(pending.values, cell.at)
					if cell.hasFormula {
						return patchErr("formula", CellName(cell.at[0], cell.at[1]))
					}
					splices = append(splices, splice{cell.start, event.end,
						cellXML(context, cell.at, cell.style, cell.oldType, value)})
				}
			}
		case "row":
			if inRow {
				inRow = false
				if rest := pending.takeRowBefore(row, maxUint32); len(rest) > 0 {
					splices = append(splices, splice{event.start, event.start, newCells(context, rest)})
				}
			}
		case "sheetData":
			if inData {
				inData = false
				if rows := takeRowsBefore(context, pending, maxUint32); rows != "" {
					splices = append(splices, splice{event.start, event.start, rows})
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if !foundData || len(pending.values) > 0 {
		return "", unreadable()
	}
	if protected {
		return "", patchErr("protected", sheet)
	}
	order := (&edits{values: all}).sorted()
	for _, at := range order {
		for _, r := range formulaRanges {
			if inRange(r, at) {
				return "", patchErr("formula", CellName(at[0], at[1]))
			}
		}
	}
	// The dimension is a hint too, but a false one can hide new cells from some readers.
	if hasDimension && dimension != nil {
		top, left, bottom, right := dimension[0][0], dimension[0][1], dimension[1][0], dimension[1][1]
		nt, nl, nb, nr := top, left, bottom, right
		for _, at := range order {
			if all[at] == "" {
				continue
			}
			nt, nl, nb, nr = min(nt, at[0]), min(nl, at[1]), max(nb, at[0]), max(nr, at[1])
		}
		if nt != top || nl != left || nb != bottom || nr != right {
			splices = append(splices, splice{dimStart, dimEnd, "<" + context.prefix + `dimension ref="` +
				CellName(nt, nl) + ":" + CellName(nb, nr) + `"/>`})
		}
	}
	return apply(text, splices), nil
}

// patchWorkbook is workbook.xml that recalculates on open.
func patchWorkbook(text string) (string, error) {
	depth := 0
	prefix := ""
	insertAt := -1
	calcStart, calcEnd := -1, -1
	err := events(text, func(event xmlEvent) error {
		if event.open != nil {
			name := event.open.Name.Local
			if depth == 0 {
				prefix = prefixOf(event.open.Name)
			} else if depth == 1 {
				if name == "calcPr" {
					calcStart, calcEnd = event.start, event.end
				} else if insertAt < 0 {
					for _, after := range afterCalcPr {
						if after == name {
							insertAt = event.start
						}
					}
				}
			}
			if !event.empty {
				depth++
			}
			return nil
		}
		depth = max(depth-1, 0)
		if depth == 0 && insertAt < 0 {
			insertAt = event.start
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if calcStart >= 0 {
		body := withoutAttribute(text[calcStart:calcEnd], "fullCalcOnLoad")
		closing := len(body) - 1
		if strings.HasSuffix(body, "/>") {
			closing = len(body) - 2
		}
		return apply(text, []splice{{calcStart, calcEnd, body[:closing] + ` fullCalcOnLoad="1"` + body[closing:]}}), nil
	}
	if insertAt < 0 {
		return "", unreadable()
	}
	return apply(text, []splice{{insertAt, insertAt, "<" + prefix + `calcPr fullCalcOnLoad="1"/>`}}), nil
}

// withoutBOM is the XML without a byte order mark.
func withoutBOM(text string) string { return strings.TrimPrefix(text, "\ufeff") }

// tableHeaders are the header cells of the tables on a sheet: Excel repairs a file whose header text differs from
// the table's column names.
func tableHeaders(archive *zip.Reader, sheetPath string) ([]cellRange, error) {
	rels, err := readEntry(archive, relsPath(sheetPath))
	if err != nil {
		return nil, nil
	}
	relations, err := relationshipsOf([]byte(withoutBOM(string(rels))))
	if err != nil {
		return nil, unreadable()
	}
	var headers []cellRange
	for _, relation := range relations {
		if !strings.HasSuffix(relation.kind, "/table") {
			continue
		}
		table, err := readEntry(archive, resolvePath(parentPath(sheetPath), relation.target))
		if err != nil {
			return nil, unreadable()
		}
		decoder := xml.NewDecoder(strings.NewReader(withoutBOM(string(table))))
		for {
			token, err := decoder.RawToken()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, unreadable()
			}
			start, ok := token.(xml.StartElement)
			if !ok || start.Name.Local != "table" {
				continue
			}
			count := uint64(1)
			if value, ok := hasAttr(start, "headerRowCount"); ok {
				if parsed, err := strconv.ParseUint(value, 10, 32); err == nil {
					count = parsed
				}
			}
			if r, ok := parseRange(attr(start, "ref")); count > 0 && ok {
				headers = append(headers, cellRange{r[0], {r[0][0] + uint32(count) - 1, r[1][1]}})
			}
			break
		}
	}
	return headers, nil
}

// dateCells is which edited cells show as dates: only there a date text means a date.
func dateCells(data []byte, sheet string, all map[position]string) (map[position]bool, error) {
	dates := map[position]bool{}
	any := false
	for _, value := range all {
		if _, ok := dateSerial(value, false); ok {
			any = true
		}
	}
	if !any {
		return dates, nil
	}
	book, err := openWorkbook(data)
	if err != nil {
		return nil, unreadable()
	}
	if err := book.cells(sheet, func(cell xlsxCell) bool {
		at := position{cell.row + 1, cell.column}
		if _, ok := all[at]; ok && cell.hasValue && ((cell.kind == cellNumber && cell.date) ||
			cell.kind == cellISODate) {
			dates[at] = true
		}
		return true
	}); err != nil {
		return nil, unreadable()
	}
	return dates, nil
}

// Patch is the workbook with request.Edits applied. Every part other than the sheet and workbook.xml keeps its
// stored bytes.
func Patch(data []byte, request PatchRequest) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte("PK")) {
		return nil, unreadable()
	}
	if len(request.Edits) > MaxEdits {
		return nil, patchErr("too_many_edits")
	}
	all := map[position]string{}
	for _, edit := range request.Edits {
		at, ok := ParseCell(edit.Cell)
		if !ok {
			return nil, patchErr("invalid_cell", edit.Cell)
		}
		if !validValue(edit.Value) {
			return nil, patchErr("invalid_value", edit.Cell)
		}
		all[at] = edit.Value
	}
	if err := checkZipLimits(data); err != nil {
		return nil, fromParse(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, unreadable()
	}
	bookPath, err := workbookPath(archive)
	if err != nil {
		return nil, unreadable()
	}
	bookXML, err := readEntry(archive, bookPath)
	if err != nil {
		return nil, unreadable()
	}
	sheets, date1904, err := workbookSheets([]byte(withoutBOM(string(bookXML))))
	if err != nil {
		return nil, unreadable()
	}
	var chosen [2]string
	switch {
	case request.Sheet != nil:
		found := false
		for _, sheet := range sheets {
			if sheet[0] == *request.Sheet {
				chosen, found = sheet, true
				break
			}
		}
		if !found {
			return nil, patchErr("unknown_sheet")
		}
	case len(sheets) == 0:
		return nil, unreadable()
	default:
		chosen = sheets[0]
	}
	bookRels, err := readEntry(archive, relsPath(bookPath))
	if err != nil {
		return nil, unreadable()
	}
	relations, err := relationshipsOf([]byte(withoutBOM(string(bookRels))))
	if err != nil {
		return nil, unreadable()
	}
	sheetPath := ""
	for _, relation := range relations {
		if relation.id == chosen[1] {
			sheetPath = resolvePath(parentPath(bookPath), relation.target)
			break
		}
	}
	if sheetPath == "" {
		return nil, unreadable()
	}
	headers, err := tableHeaders(archive, sheetPath)
	if err != nil {
		return nil, err
	}
	order := (&edits{values: all}).sorted()
	for _, header := range headers {
		for _, at := range order {
			if inRange(header, at) {
				return nil, patchErr("table_header", CellName(at[0], at[1]))
			}
		}
	}
	sheetXML, err := readEntry(archive, sheetPath)
	if err != nil {
		return nil, unreadable()
	}
	dates, err := dateCells(data, chosen[0], all)
	if err != nil {
		return nil, err
	}
	newSheet, err := patchSheet(withoutBOM(string(sheetXML)), all, chosen[0], dates, date1904)
	if err != nil {
		return nil, err
	}
	newBook, err := patchWorkbook(withoutBOM(string(bookXML)))
	if err != nil {
		return nil, err
	}
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for _, entry := range archive.File {
		var text *string
		switch entry.Name {
		case sheetPath:
			text = &newSheet
		case bookPath:
			text = &newBook
		}
		if text == nil {
			if err := writer.Copy(entry); err != nil {
				return nil, unreadable()
			}
			continue
		}
		header := &zip.FileHeader{Name: entry.Name, Method: zip.Deflate, Modified: entry.Modified}
		w, err := writer.CreateHeader(header)
		if err != nil {
			return nil, unreadable()
		}
		if _, err := io.WriteString(w, *text); err != nil {
			return nil, unreadable()
		}
	}
	if err := writer.Close(); err != nil {
		return nil, unreadable()
	}
	patched := output.Bytes()
	// The result must read back, or it does not replace the file.
	check, err := openWorkbook(patched)
	if err != nil {
		return nil, unreadable()
	}
	if err := check.cells(chosen[0], func(xlsxCell) bool { return true }); err != nil {
		return nil, unreadable()
	}
	return patched, nil
}
