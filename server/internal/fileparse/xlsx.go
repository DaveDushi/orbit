package fileparse

// xlsx.go: a streaming reader of xlsx workbooks, cell by cell (calamine's worksheet_cells_reader): it never
// allocates the rectangle between the first and the last cell, which a crafted file makes as large as it wants.
// Cell text follows file_parse.rs cell_text: dates as 2026-10-30 (or with the time), numbers as Rust writes them,
// booleans as TRUE/FALSE, errors as #ERROR.

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

type workbook struct {
	archive  *zip.Reader
	sheets   [][2]string // name, entry path
	date1904 bool
	strings  []string
	// dateStyles marks the cell styles (index into cellXfs) that show a date or time.
	dateStyles []bool
}

func (b *workbook) sheetNames() []string {
	names := make([]string, len(b.sheets))
	for i, sheet := range b.sheets {
		names[i] = sheet[0]
	}
	return names
}

func readEntry(archive *zip.Reader, name string) ([]byte, error) {
	file, err := archive.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

// relationship is (Id, Type, Target) of a relationships part.
type relationship struct{ id, kind, target string }

func relationshipsOf(data []byte) ([]relationship, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var found []relationship
	for {
		token, err := decoder.RawToken()
		if errors.Is(err, io.EOF) {
			return found, nil
		}
		if err != nil {
			return nil, err
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "Relationship" {
			found = append(found, relationship{attr(start, "Id"), attr(start, "Type"), attr(start, "Target")})
		}
	}
}

// attr is the value of the attribute local name of start (any prefix).
func attr(start xml.StartElement, local string) string {
	for _, a := range start.Attr {
		if a.Name.Local == local && a.Name.Space != "xmlns" {
			return a.Value
		}
	}
	return ""
}

func hasAttr(start xml.StartElement, local string) (string, bool) {
	for _, a := range start.Attr {
		if a.Name.Local == local && a.Name.Space != "xmlns" {
			return a.Value, true
		}
	}
	return "", false
}

// resolvePath is an entry's path from a relationship target of a part in directory.
func resolvePath(directory, target string) string {
	joined := directory + "/" + target
	if strings.HasPrefix(target, "/") {
		joined = target[1:]
	}
	var parts []string
	for _, part := range strings.Split(joined, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/")
}

func parentPath(path string) string {
	if at := strings.LastIndexByte(path, '/'); at >= 0 {
		return path[:at]
	}
	return ""
}

func relsPath(part string) string {
	if at := strings.LastIndexByte(part, '/'); at >= 0 {
		return part[:at] + "/_rels/" + part[at+1:] + ".rels"
	}
	return "_rels/" + part + ".rels"
}

// workbookPath is the main part of the package (xl/workbook.xml in practice).
func workbookPath(archive *zip.Reader) (string, error) {
	root, err := readEntry(archive, "_rels/.rels")
	if err != nil {
		return "", err
	}
	relations, err := relationshipsOf(root)
	if err != nil {
		return "", err
	}
	for _, relation := range relations {
		if strings.HasSuffix(relation.kind, "/officeDocument") {
			return resolvePath("", relation.target), nil
		}
	}
	return "", ErrUnreadable
}

func openWorkbook(data []byte) (*workbook, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	book := &workbook{archive: archive}
	path, err := workbookPath(archive)
	if err != nil {
		return nil, err
	}
	content, err := readEntry(archive, path)
	if err != nil {
		return nil, err
	}
	sheets, date1904, err := workbookSheets(content)
	if err != nil {
		return nil, err
	}
	book.date1904 = date1904
	relsData, err := readEntry(archive, relsPath(path))
	if err != nil {
		return nil, err
	}
	relations, err := relationshipsOf(relsData)
	if err != nil {
		return nil, err
	}
	for _, sheet := range sheets {
		for _, relation := range relations {
			if relation.id == sheet[1] {
				book.sheets = append(book.sheets, [2]string{sheet[0], resolvePath(parentPath(path), relation.target)})
				break
			}
		}
	}
	for _, relation := range relations {
		switch {
		case strings.HasSuffix(relation.kind, "/sharedStrings"):
			if data, err := readEntry(archive, resolvePath(parentPath(path), relation.target)); err == nil {
				if book.strings, err = sharedStrings(data); err != nil {
					return nil, err
				}
			}
		case strings.HasSuffix(relation.kind, "/styles"):
			if data, err := readEntry(archive, resolvePath(parentPath(path), relation.target)); err == nil {
				if book.dateStyles, err = dateStyles(data); err != nil {
					return nil, err
				}
			}
		}
	}
	return book, nil
}

// workbookSheets is the sheets (name, relationship id) and the date system of a workbook.
func workbookSheets(data []byte) ([][2]string, bool, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var sheets [][2]string
	date1904 := false
	for {
		token, err := decoder.RawToken()
		if errors.Is(err, io.EOF) {
			return sheets, date1904, nil
		}
		if err != nil {
			return nil, false, err
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "workbookPr":
			date1904 = isTrue(attr(start, "date1904"))
		case "sheet":
			name, hasName := hasAttr(start, "name")
			relation := ""
			for _, a := range start.Attr {
				if a.Name.Local == "id" && a.Name.Space != "xmlns" {
					relation = a.Value
				}
			}
			if hasName && relation != "" {
				sheets = append(sheets, [2]string{name, relation})
			}
		}
	}
}

func isTrue(value string) bool { return value == "1" || value == "true" }

// textOf reads the text of the <t> elements up to the end of the element just opened, without phonetic runs.
func textOf(decoder *xml.Decoder, end string) (string, error) {
	var text strings.Builder
	depth, inText, phonetic := 1, false, 0
	for depth > 0 {
		token, err := decoder.Token()
		if err != nil {
			return "", err
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "t":
				inText = phonetic == 0
			case "rPh":
				phonetic++
			}
		case xml.EndElement:
			depth--
			switch t.Name.Local {
			case "t":
				inText = false
			case "rPh":
				phonetic--
			}
		case xml.CharData:
			if inText {
				text.Write(t)
			}
		}
	}
	return text.String(), nil
}

func sharedStrings(data []byte) ([]string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var list []string
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return list, nil
		}
		if err != nil {
			return nil, err
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "si" {
			text, err := textOf(decoder, "si")
			if err != nil {
				return nil, err
			}
			list = append(list, text)
		}
	}
}

// dateStyles marks every cellXfs style whose number format shows a date or time.
func dateStyles(data []byte) ([]bool, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	custom := map[string]string{}
	var styles []bool
	inXfs := false
	for {
		token, err := decoder.RawToken()
		if errors.Is(err, io.EOF) {
			return styles, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "numFmt":
				custom[attr(t, "numFmtId")] = attr(t, "formatCode")
			case "cellXfs":
				inXfs = true
			case "xf":
				if inXfs {
					id := attr(t, "numFmtId")
					code, ok := custom[id]
					if ok {
						styles = append(styles, isDateFormat(code))
					} else {
						number, _ := strconv.Atoi(id)
						styles = append(styles, builtinDate(number))
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "cellXfs" {
				inXfs = false
			}
		}
	}
}

// builtinDate: the built-in number formats of dates, times and durations.
func builtinDate(id int) bool {
	return (id >= 14 && id <= 22) || (id >= 45 && id <= 47)
}

// isDateFormat: a format code with a day, month, year, hour or second outside quotes, escapes and brackets
// (calamine detect_custom_number_format); [h], [m] and [s] are durations.
func isDateFormat(code string) bool {
	lower := strings.ToLower(code)
	if lower == "general" {
		return false
	}
	for i := 0; i < len(lower); i++ {
		switch c := lower[i]; c {
		case '\\', '_', '*':
			i++
		case '"':
			end := strings.IndexByte(lower[i+1:], '"')
			if end < 0 {
				return false
			}
			i += end + 1
		case '[':
			end := strings.IndexByte(lower[i+1:], ']')
			if end < 0 {
				return false
			}
			inner := lower[i+1 : i+1+end]
			if strings.Trim(inner, "hms") == "" && inner != "" {
				return true
			}
			i += end + 1
		case 'd', 'm', 'y', 'h', 's':
			return true
		}
	}
	return false
}

type cellKind int

const (
	cellNumber cellKind = iota
	cellShared
	cellText
	cellBool
	cellError
	cellISODate
)

// xlsxCell is one cell of a sheet: its 1-based row as 0-based (calamine positions), value and whether it holds a
// formula.
type xlsxCell struct {
	row, column uint32
	kind        cellKind
	value       string
	hasValue    bool
	date        bool
	formula     bool
}

// text is cell_text: "" for an empty cell.
func (c xlsxCell) text(date1904 bool) string {
	if !c.hasValue {
		return ""
	}
	switch c.kind {
	case cellShared, cellText:
		return c.value
	case cellBool:
		if c.value == "1" || c.value == "true" {
			return "TRUE"
		}
		return "FALSE"
	case cellError:
		return "#ERROR"
	case cellISODate:
		for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05Z07:00", "2006-01-02"} {
			if moment, err := time.Parse(layout, c.value); err == nil {
				return formatMoment(moment)
			}
		}
		return c.value
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(c.value), 64)
	if err != nil {
		return "#ERROR"
	}
	if c.date {
		if moment, ok := excelMoment(number, date1904); ok {
			return formatMoment(moment)
		}
		return ""
	}
	return formatFloat(number)
}

// excelMoment is the date of an Excel serial number (1900 system with its leap year bug, or 1904).
func excelMoment(serial float64, date1904 bool) (time.Time, bool) {
	if date1904 {
		serial += 1462
	} else if serial < 60 {
		serial++
	}
	ms := math.Round(serial * 86_400_000)
	if math.IsNaN(ms) || math.Abs(ms) > 1e15 {
		return time.Time{}, false
	}
	epoch := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	return epoch.Add(time.Duration(ms) * time.Millisecond), true
}

func formatMoment(moment time.Time) string {
	if moment.Hour() == 0 && moment.Minute() == 0 && moment.Second() == 0 && moment.Nanosecond() == 0 {
		return moment.Format("2006-01-02")
	}
	return moment.Format("2006-01-02 15:04:05")
}

// cells calls each for every cell of the sheet named name, in file order, until it returns false.
func (b *workbook) cells(name string, each func(xlsxCell) bool) error {
	path := ""
	for _, sheet := range b.sheets {
		if sheet[0] == name {
			path = sheet[1]
		}
	}
	if path == "" {
		return ErrUnreadable
	}
	file, err := b.archive.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := xml.NewDecoder(file)
	row, column := uint32(0), uint32(0)
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "row":
			if r, err := strconv.ParseUint(attr(start, "r"), 10, 32); err == nil && r > 0 {
				row = uint32(r) - 1
			} else {
				row++
			}
			column = 0
		case "c":
			cell := xlsxCell{row: row, column: column}
			if reference, ok := hasAttr(start, "r"); ok {
				position, valid := ParseCell(strings.ReplaceAll(reference, "$", ""))
				if !valid {
					return ErrUnreadable
				}
				cell.row, cell.column = position[0]-1, position[1]
			}
			column = cell.column + 1
			switch attr(start, "t") {
			case "s":
				cell.kind = cellShared
			case "str", "inlineStr":
				cell.kind = cellText
			case "b":
				cell.kind = cellBool
			case "e":
				cell.kind = cellError
			case "d":
				cell.kind = cellISODate
			}
			if style, err := strconv.Atoi(attr(start, "s")); err == nil && style >= 0 && style < len(b.dateStyles) {
				cell.date = b.dateStyles[style]
			}
			if err := b.readCell(decoder, &cell); err != nil {
				return err
			}
			if !each(cell) {
				return nil
			}
		}
	}
}

func (b *workbook) readCell(decoder *xml.Decoder, cell *xlsxCell) error {
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.EndElement:
			if t.Name.Local == "c" {
				if cell.kind == cellShared && cell.hasValue {
					index, err := strconv.Atoi(strings.TrimSpace(cell.value))
					if err != nil || index < 0 || index >= len(b.strings) {
						return ErrUnreadable
					}
					cell.value = b.strings[index]
				}
				if cell.hasValue && cell.value == "" && cell.kind != cellShared && cell.kind != cellText {
					cell.hasValue = false
				}
				return nil
			}
		case xml.StartElement:
			switch t.Name.Local {
			case "f":
				cell.formula = true
				if err := decoder.Skip(); err != nil {
					return err
				}
			case "v":
				text, err := charData(decoder)
				if err != nil {
					return err
				}
				cell.value, cell.hasValue = text, true
			case "is":
				text, err := textOf(decoder, "is")
				if err != nil {
					return err
				}
				cell.value, cell.hasValue = text, true
			default:
				if err := decoder.Skip(); err != nil {
					return err
				}
			}
		}
	}
}

// charData is the text up to the end of the element just opened.
func charData(decoder *xml.Decoder) (string, error) {
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", err
		}
		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			return text.String(), nil
		case xml.StartElement:
			if err := decoder.Skip(); err != nil {
				return "", err
			}
		}
	}
}

// ParseCell is B2 as a 1-based row and a 0-based column ([row, column]).
func ParseCell(cell string) ([2]uint32, bool) {
	digits := strings.IndexFunc(cell, func(r rune) bool { return r >= '0' && r <= '9' })
	if digits <= 0 || digits > 3 {
		return [2]uint32{}, false
	}
	letters, number := cell[:digits], cell[digits:]
	for i := 0; i < len(letters); i++ {
		if letters[i] < 'A' || letters[i] > 'Z' {
			return [2]uint32{}, false
		}
	}
	row, err := strconv.ParseUint(number, 10, 32)
	if err != nil || strings.HasPrefix(number, "0") || strings.HasPrefix(number, "+") || row < 1 ||
		row > maxRow {
		return [2]uint32{}, false
	}
	column := uint32(0)
	for i := 0; i < len(letters); i++ {
		column = column*26 + uint32(letters[i]-'A'+1)
	}
	column--
	if column > maxColumn {
		return [2]uint32{}, false
	}
	return [2]uint32{uint32(row), column}, true
}

// CellName is (row, column) as B2.
func CellName(row, column uint32) string {
	var letters []byte
	left := column + 1
	for left > 0 {
		letters = append([]byte{byte('A' + (left-1)%26)}, letters...)
		left = (left - 1) / 26
	}
	return string(letters) + strconv.FormatUint(uint64(row), 10)
}
