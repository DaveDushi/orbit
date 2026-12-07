package fileparse

// parse.go: one part of a stored file as rows or text (file_parse.rs parse). Spreadsheets, PDFs and Word files come
// from outside and their parsers can use much memory, run for a long time or crash on a crafted file, so the server
// parses in a child process (child.go); Parse itself runs only there and in tests.

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/extrame/xls"
	"github.com/ledongthuc/pdf"
)

const (
	// MaxParseBytes: larger files show the name and the download button.
	MaxParseBytes = 50 * 1024 * 1024
	// ParallelParses is how many files one server parses at the same time; the others wait for QueueWait.
	ParallelParses = 2
	QueueWait      = 10 * time.Second
	parseTime      = 20 * time.Second
	// maxUnzippedBytes is all entries of a zip file (xlsx, docx) together, decompressed: the limit for zip bombs.
	maxUnzippedBytes = 256 * 1024 * 1024
	maxZipEntries    = 20_000
	maxCells         = 5_000_000
	maxColumns       = 1_024
	MaxRowsPerRead   = 1_000
	MaxCharsPerRead  = 200_000
	// maxRowsBytes: one read of rows stops at this size, so the answer stays small whatever the cells hold.
	maxRowsBytes   = 8 * 1024 * 1024
	maxOutputBytes = 64 * 1024 * 1024
)

// Request is which part of a file to read (ParseRequest).
type Request struct {
	// TabSeparated: a .tsv file: tabs separate its fields, whatever its first line looks like.
	TabSeparated bool    `json:"tab_separated"`
	Sheet        *string `json:"sheet"`
	Offset       uint64  `json:"offset"`
	Limit        uint64  `json:"limit"`
}

// Parsed is one part of a file. NextOffset is nil at the end.
type Parsed struct {
	Sheets []string    `json:"sheets"`
	Sheet  *string     `json:"sheet"`
	Rows   *[][]string `json:"rows"`
	// RowNumbers is the number of each row in the file, from 1; empty rows of a spreadsheet are left out.
	RowNumbers *[]uint64 `json:"row_numbers"`
	// FormulaCells are the cells among Rows that hold a formula, as B2. They are read-only.
	FormulaCells []string `json:"formula_cells"`
	Text         *string  `json:"text"`
	NextOffset   *uint64  `json:"next_offset"`
	// NoText: a PDF or Word file without text, such as a scan. There is no OCR.
	NoText bool `json:"no_text"`
	// ValidUTF8 is false when the bytes are not UTF-8: they show with replacement characters and cannot be edited.
	ValidUTF8 bool `json:"valid_utf8"`
}

// Empty is Parsed::default(): what a kind that is not read answers.
func Empty() Parsed { return Parsed{Sheets: []string{}, FormulaCells: []string{}} }

// ParseError is why a file was not read.
type ParseError string

const (
	ErrLimit        ParseError = "limit"
	ErrUnreadable   ParseError = "unreadable"
	ErrUnknownSheet ParseError = "unknown_sheet"
)

func (e ParseError) Error() string {
	switch e {
	case ErrLimit:
		return "the file is over a parse limit"
	case ErrUnknownSheet:
		return "the workbook has no such sheet"
	}
	return "the file cannot be read"
}

// Parse parses in this process. Only the child process and tests call it.
func Parse(kind Kind, data []byte, request Request) (Parsed, error) {
	switch kind {
	case Sheet, LegacySheet:
		return parseSheet(data, request)
	case Delimited:
		return parseDelimited(data, request)
	case Text:
		text, valid := decode(data)
		parsed := pageText(text, request)
		parsed.ValidUTF8 = valid
		return parsed, nil
	case PDF:
		text, err := pdfText(data)
		if err != nil {
			return Parsed{}, ErrUnreadable
		}
		return pageText(text, request), nil
	case Docx:
		text, err := docxText(data)
		if err != nil {
			return Parsed{}, err
		}
		return pageText(text, request), nil
	}
	return Empty(), nil
}

// decode is the text of bytes without a byte order mark; false when they are not UTF-8 (or hold a NUL).
func decode(data []byte) (string, bool) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 {
		return string(data), true
	}
	return strings.ToValidUTF8(string(data), "�"), false
}

func pageText(text string, request Request) Parsed {
	parsed := Empty()
	runes := []rune(text)
	offset := min(request.Offset, uint64(len(runes)))
	end := offset + min(request.Limit, uint64(len(runes))-offset)
	part := string(runes[offset:end])
	parsed.Text = &part
	if end < uint64(len(runes)) {
		next := request.Offset + request.Limit
		parsed.NextOffset = &next
	}
	parsed.NoText = strings.TrimSpace(text) == ""
	parsed.ValidUTF8 = true
	return parsed
}

// Delimited text --------------------------------------------------------------------------------------------------

// DelimitedStyle is how a csv or tsv file is written, so that a save keeps it.
type DelimitedStyle struct {
	Delimiter byte
	CRLF      bool
	BOM       bool
}

// StyleOf is a tab for a .tsv file, and otherwise the delimiter with the most uses in the first line outside
// quotes (delimited_style).
func StyleOf(data []byte, tabSeparated bool) DelimitedStyle {
	bom := bytes.HasPrefix(data, []byte("\xef\xbb\xbf"))
	body := data
	if bom {
		body = data[3:]
	}
	delimiters := []byte(",;\t|")
	var counts [4]int
	quoted, crlf := false, false
	for index, b := range body {
		if b == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		if b == '\n' {
			crlf = index > 0 && body[index-1] == '\r'
			break
		}
		if at := bytes.IndexByte(delimiters, b); at >= 0 {
			counts[at]++
		}
	}
	delimiter, most := byte(','), 0
	for at, count := range counts {
		if count > most {
			most, delimiter = count, delimiters[at]
		}
	}
	if tabSeparated {
		delimiter = '\t'
	}
	return DelimitedStyle{Delimiter: delimiter, CRLF: crlf, BOM: bom}
}

// WriteDelimited writes rows in the file's style. A field is quoted only when it must be: when it holds the
// delimiter, a quote or a line end (the csv crate's QuoteStyle::Necessary; a record of one empty field is `""`).
func WriteDelimited(rows [][]string, style DelimitedStyle) []byte {
	var out bytes.Buffer
	if style.BOM {
		out.WriteString("\xef\xbb\xbf")
	}
	terminator := "\n"
	if style.CRLF {
		terminator = "\r\n"
	}
	special := string([]byte{style.Delimiter, '"', '\r', '\n'})
	for _, row := range rows {
		if len(row) == 0 || (len(row) == 1 && row[0] == "") {
			out.WriteString(`""`)
		}
		for i, field := range row {
			if i > 0 {
				out.WriteByte(style.Delimiter)
			}
			if strings.ContainsAny(field, special) {
				out.WriteByte('"')
				out.WriteString(strings.ReplaceAll(field, `"`, `""`))
				out.WriteByte('"')
			} else {
				out.WriteString(field)
			}
		}
		out.WriteString(terminator)
	}
	return out.Bytes()
}

// readRecords splits delimited text into records as the csv crate's reader does (no headers, flexible): quoted
// fields with doubled quotes, `\r`, `\n` or `\r\n` end a record, empty lines are skipped, and a quote that ends a
// quoted field early leaves the rest of the field as it is.
func readRecords(text string, delimiter byte, each func(record []string) bool) {
	var (
		record []string
		field  strings.Builder
		inRec  bool
	)
	endField := func() {
		record = append(record, field.String())
		field.Reset()
	}
	endRecord := func() bool {
		endField()
		ok := each(record)
		record, inRec = nil, false
		return ok
	}
	const (
		start = iota
		unquoted
		quoted
		afterQuote
	)
	state := start
	for i := 0; i < len(text); i++ {
		b := text[i]
		switch state {
		case start:
			if !inRec && (b == '\r' || b == '\n') {
				continue
			}
			inRec = true
			switch {
			case b == '"':
				state = quoted
			case b == delimiter:
				endField()
			case b == '\r' || b == '\n':
				if b == '\r' && i+1 < len(text) && text[i+1] == '\n' {
					i++
				}
				if !endRecord() {
					return
				}
			default:
				field.WriteByte(b)
				state = unquoted
			}
		case unquoted, afterQuote:
			switch {
			case b == delimiter:
				endField()
				state = start
			case b == '\r' || b == '\n':
				if b == '\r' && i+1 < len(text) && text[i+1] == '\n' {
					i++
				}
				state = start
				if !endRecord() {
					return
				}
			case b == '"' && state == afterQuote:
				field.WriteByte('"')
				state = quoted
			default:
				field.WriteByte(b)
				state = unquoted
			}
		case quoted:
			if b == '"' {
				state = afterQuote
			} else {
				field.WriteByte(b)
			}
		}
	}
	if inRec {
		endRecord()
	}
}

func parseDelimited(data []byte, request Request) (Parsed, error) {
	style := StyleOf(data, request.TabSeparated)
	text, valid := decode(data)
	parsed := Empty()
	parsed.Rows, parsed.RowNumbers = &[][]string{}, &[]uint64{}
	parsed.ValidUTF8 = valid
	size := 0
	index := uint64(0)
	readRecords(text, style.Delimiter, func(record []string) bool {
		defer func() { index++ }()
		if index < request.Offset {
			return true
		}
		return pushRow(&parsed, index, record, &size, request)
	})
	return parsed, nil
}

// pushRow adds a row, or sets NextOffset and returns false when this read is full. index is the position in the
// row list, which is also the offset of the next read.
func pushRow(parsed *Parsed, index uint64, row []string, size *int, request Request) bool {
	rows := *parsed.Rows
	if uint64(len(rows)) >= request.Limit || (*size >= maxRowsBytes && len(rows) > 0) {
		parsed.NextOffset = &index
		return false
	}
	for _, cell := range row {
		*size += len(cell)
	}
	*parsed.Rows = append(rows, row)
	*parsed.RowNumbers = append(*parsed.RowNumbers, index+1)
	return true
}

// Spreadsheets ----------------------------------------------------------------------------------------------------

func parseSheet(data []byte, request Request) (Parsed, error) {
	if bytes.HasPrefix(data, []byte("PK")) {
		if err := checkZipLimits(data); err != nil {
			return Parsed{}, err
		}
		book, err := openWorkbook(data)
		if err != nil {
			return Parsed{}, ErrUnreadable
		}
		sheets, sheet, err := chooseSheet(book.sheetNames(), request)
		if err != nil {
			return Parsed{}, err
		}
		parsed := Empty()
		parsed.Sheets, parsed.Sheet = sheets, &sheet
		parsed.Rows, parsed.RowNumbers = &[][]string{}, &[]uint64{}
		parsed.ValidUTF8 = true
		rows := sheetRows{request: request}
		count := 0
		stopped := false
		err = book.cells(sheet, func(cell xlsxCell) bool {
			count++
			if count > maxCells {
				return false
			}
			if !rows.add(&parsed, cell.row, cell.column, cell.text(book.date1904), cell.formula) {
				stopped = true
				return false
			}
			return true
		})
		if err != nil {
			return Parsed{}, ErrUnreadable
		}
		if count > maxCells {
			return Parsed{}, ErrLimit
		}
		if !stopped {
			rows.flush(&parsed)
		}
		return parsed, nil
	}
	return parseLegacySheet(data, request)
}

// parseLegacySheet reads the binary xls format. It has no streaming reader; the child's memory limit bounds it.
// The library prints errors to stdout, which is the child's answer: they go to /dev/null.
func parseLegacySheet(data []byte, request Request) (parsed Parsed, err error) {
	defer func() {
		if recover() != nil {
			parsed, err = Parsed{}, ErrUnreadable
		}
	}()
	stdout := os.Stdout
	if null, openErr := os.OpenFile(os.DevNull, os.O_WRONLY, 0); openErr == nil {
		os.Stdout = null
		defer func() { os.Stdout = stdout; null.Close() }()
	}
	book, err := xls.OpenReader(bytes.NewReader(data), "utf-8")
	if err != nil || book == nil {
		return Parsed{}, ErrUnreadable
	}
	names := []string{}
	for i := 0; i < book.NumSheets(); i++ {
		names = append(names, book.GetSheet(i).Name)
	}
	sheets, sheet, err := chooseSheet(names, request)
	if err != nil {
		return Parsed{}, err
	}
	var worksheet *xls.WorkSheet
	for i := 0; i < book.NumSheets(); i++ {
		if book.GetSheet(i).Name == sheet {
			worksheet = book.GetSheet(i)
			break
		}
	}
	parsed = Empty()
	parsed.Sheets, parsed.Sheet = sheets, &sheet
	parsed.Rows, parsed.RowNumbers = &[][]string{}, &[]uint64{}
	parsed.ValidUTF8 = true
	rows := sheetRows{request: request}
	count := 0
	for r := 0; r <= int(worksheet.MaxRow); r++ {
		row := safeRow(worksheet, r)
		if row == nil {
			continue
		}
		for c := row.FirstCol(); c <= row.LastCol() && c < maxColumns; c++ {
			value := row.Col(c)
			if value == "" {
				continue
			}
			count++
			if count > maxCells {
				return Parsed{}, ErrLimit
			}
			if !rows.add(&parsed, uint32(r), uint32(c), value, false) {
				return parsed, nil
			}
		}
	}
	rows.flush(&parsed)
	return parsed, nil
}

// safeRow is the row r, or nil when the sheet has none (the library's Row panics then).
func safeRow(sheet *xls.WorkSheet, r int) (row *xls.Row) {
	defer func() {
		if recover() != nil {
			row = nil
		}
	}()
	row = sheet.Row(r)
	_ = row.LastCol()
	return row
}

func chooseSheet(sheets []string, request Request) ([]string, string, error) {
	if request.Sheet != nil {
		for _, name := range sheets {
			if name == *request.Sheet {
				return sheets, name, nil
			}
		}
		return nil, "", ErrUnknownSheet
	}
	if len(sheets) == 0 {
		return nil, "", ErrUnreadable
	}
	return sheets, sheets[0], nil
}

// sheetRows groups cells, which arrive in row order, into rows. Rows without a value do not count, so offset is a
// position among the rows with values.
type sheetRows struct {
	request    Request
	hasCurrent bool
	row        uint32
	cells      []string
	// formulas are the columns of the formula cells of the current row.
	formulas []uint32
	// index is how many rows with values came before the current one.
	index uint64
	size  int
}

func (s *sheetRows) add(parsed *Parsed, row, column uint32, value string, formula bool) bool {
	if value == "" && !formula {
		return true
	}
	if s.hasCurrent && s.row != row && !s.flush(parsed) {
		return false
	}
	if formula {
		s.formulas = append(s.formulas, column)
	}
	if !s.hasCurrent {
		s.hasCurrent, s.row, s.cells = true, row, []string{}
	}
	if column < maxColumns {
		for uint32(len(s.cells)) <= column {
			s.cells = append(s.cells, "")
		}
		s.cells[column] = value
	}
	return true
}

func (s *sheetRows) flush(parsed *Parsed) bool {
	if !s.hasCurrent {
		return true
	}
	row, cells, formulas := s.row, s.cells, s.formulas
	s.hasCurrent, s.cells, s.formulas = false, nil, nil
	index := s.index
	s.index++
	if index < s.request.Offset {
		return true
	}
	if !pushRow(parsed, index, cells, &s.size, s.request) {
		return false
	}
	// pushRow counts rows by position; a spreadsheet shows its real row numbers.
	numbers := *parsed.RowNumbers
	numbers[len(numbers)-1] = uint64(row) + 1
	for _, column := range formulas {
		parsed.FormulaCells = append(parsed.FormulaCells, CellName(row+1, column))
	}
	return true
}

// checkZipLimits decompresses every entry and counts the real bytes: the sizes a zip declares can be false. A
// parser that opens the same entries later cannot get more than this.
func checkZipLimits(data []byte) error {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ErrUnreadable
	}
	if len(archive.File) > maxZipEntries {
		return ErrLimit
	}
	left := int64(maxUnzippedBytes)
	for _, entry := range archive.File {
		reader, err := entry.Open()
		if err != nil {
			return ErrUnreadable
		}
		read, err := io.Copy(io.Discard, io.LimitReader(reader, left+1))
		reader.Close()
		if err != nil && read <= left {
			return ErrUnreadable
		}
		if read > left {
			return ErrLimit
		}
		left -= read
	}
	return nil
}

// Word ------------------------------------------------------------------------------------------------------------

func docxText(data []byte) (string, error) {
	if err := checkZipLimits(data); err != nil {
		return "", err
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", ErrUnreadable
	}
	document, err := archive.Open("word/document.xml")
	if err != nil {
		return "", ErrUnreadable
	}
	defer document.Close()
	decoder := xml.NewDecoder(document)
	decoder.Strict = false
	var text strings.Builder
	inText := false
	for {
		token, err := decoder.RawToken()
		if errors.Is(err, io.EOF) {
			return text.String(), nil
		}
		if err != nil {
			return "", ErrUnreadable
		}
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText = true
			case "tab":
				text.WriteByte('\t')
			case "br":
				text.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				text.WriteByte('\n')
			}
		case xml.CharData:
			if inText {
				text.Write(t)
			}
		}
	}
}

// PDF -------------------------------------------------------------------------------------------------------------

// pdfText is the text of every page. The fork's Rust server used pdf_extract: line breaks and spaces can differ.
func pdfText(data []byte) (text string, err error) {
	defer func() {
		if recover() != nil {
			text, err = "", ErrUnreadable
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	plain, err := reader.GetPlainText()
	if err != nil {
		return "", err
	}
	all, err := io.ReadAll(plain)
	return string(all), err
}

// formatFloat is a number as Rust's f64 Display writes it: the shortest text that reads back, never an exponent.
func formatFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
