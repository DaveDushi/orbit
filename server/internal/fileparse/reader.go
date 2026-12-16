package fileparse

// reader.go: one part of a stored file as rows or text, for the preview panel and the agent (file_content.rs).
// Docs page files, chat files and Drive files are read the same way: only their access rules differ.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/httpx"
)

// Query is which part of a file to read (ContentQuery). Offset and Limit count rows for spreadsheets and
// delimited text, and characters otherwise. PDF text is read only with Extract: the panel shows the pages.
type Query struct {
	Sheet   *string
	Offset  *uint64
	Limit   *uint64
	Extract *bool
}

// TextQuery is text (or rows) from offset, PDF text included: what an agent reads.
func TextQuery(offset, limit uint64, sheet *string) Query {
	extract := true
	return Query{Sheet: sheet, Offset: &offset, Limit: &limit, Extract: &extract}
}

// ParseQuery reads sheet, offset, limit and extract from a query string; other parameters are ignored, and a
// repeated or unparsable one is a 400 (serde's Query).
func ParseQuery(raw string) (Query, error) {
	var query Query
	seen := map[string]bool{}
	bad := httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
		"The request query is not valid for this endpoint.")
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		rawName, rawValue, _ := strings.Cut(pair, "=")
		name, err1 := url.QueryUnescape(rawName)
		value, err2 := url.QueryUnescape(rawValue)
		if err1 != nil || err2 != nil {
			return query, bad
		}
		switch name {
		case "sheet", "offset", "limit", "extract":
		default:
			continue
		}
		if seen[name] {
			return query, bad
		}
		seen[name] = true
		switch name {
		case "sheet":
			query.Sheet = &value
		case "offset", "limit":
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return query, bad
			}
			if name == "offset" {
				query.Offset = &n
			} else {
				query.Limit = &n
			}
		case "extract":
			if value != "true" && value != "false" {
				return query, bad
			}
			b := value == "true"
			query.Extract = &b
		}
	}
	return query, nil
}

// ErrBusy: the server is reading other files.
var ErrBusy = errors.New("the file parser is busy")

// Reader parses files in a child process, at most ParallelParses at once per server.
type Reader struct {
	program Program
	permits chan struct{}
}

// NewReader is a reader that runs program.
func NewReader(program Program) *Reader {
	return &Reader{program: program, permits: make(chan struct{}, ParallelParses)}
}

// shared is the server's reader: page, chat and Drive files share one queue, like every limit of one process.
var shared *Reader

// Shared is the server's reader (this program as the parser).
func Shared() *Reader {
	if shared == nil {
		shared = NewReader(ThisProgram())
	}
	return shared
}

// SetShared replaces the server's reader (tests parse in process).
func SetShared(reader *Reader) { shared = reader }

// Program is the program that parses and patches.
func (r *Reader) Program() Program { return r.program }

// Permit is a place in the parse queue, for a parse or a patch; call the returned func to leave it.
func (r *Reader) Permit(ctx context.Context) (func(), error) {
	timer := time.NewTimer(QueueWait)
	defer timer.Stop()
	select {
	case r.permits <- struct{}{}:
		return func() { <-r.permits }, nil
	case <-timer.C:
		return nil, ErrBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// IsTSV: a .tsv file.
func IsTSV(fileName string) bool { return strings.HasSuffix(strings.ToLower(fileName), ".tsv") }

// Read is one part of a file; nil for a kind that is not read here (images, other files, and PDF without
// Extract). load gets the bytes only when the file is read; its error is returned as it is.
func (r *Reader) Read(ctx context.Context, kind Kind, fileName string, size uint64, query Query,
	load func(context.Context) ([]byte, error)) (*Parsed, error) {
	switch kind {
	case Image, Other:
		return nil, nil
	case PDF:
		if query.Extract == nil || !*query.Extract {
			return nil, nil
		}
	}
	if size > MaxParseBytes {
		return nil, ErrLimit
	}
	rows := kind == Sheet || kind == LegacySheet || kind == Delimited
	limit, most := uint64(50_000), uint64(MaxCharsPerRead)
	if rows {
		limit, most = 200, MaxRowsPerRead
	}
	if query.Limit != nil {
		limit = *query.Limit
	}
	request := Request{TabSeparated: IsTSV(fileName), Sheet: query.Sheet, Limit: min(max(limit, 1), most)}
	if query.Offset != nil {
		request.Offset = *query.Offset
	}
	release, err := r.Permit(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	data, err := load(ctx)
	if err != nil {
		return nil, err
	}
	parsed, err := r.program.Parse(ctx, kind, data, request)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

// Problem is the answer to a read error other than a load error, which each caller maps itself (read_problem).
func Problem(err error) error {
	var parseErr ParseError
	switch {
	case errors.As(err, &parseErr):
		code, title, detail := "file_unreadable", "File cannot be read",
			"This file is damaged or protected, or its format is not supported. Download it to open it."
		switch parseErr {
		case ErrLimit:
			code, title, detail = "file_over_limit", "File too large to read",
				"This file is too large or too complex to read here. Download it to open it."
		case ErrUnknownSheet:
			title, detail = "No such sheet", "The workbook has no sheet with this name."
		}
		return httpx.NewError(http.StatusUnprocessableEntity, code, title, detail)
	case errors.Is(err, ErrBusy):
		return httpx.NewError(http.StatusServiceUnavailable, "file_busy", "Try again",
			"The server is reading other files. Try again in a moment.")
	}
	return httpx.Internal(err)
}

// IsReadError: err came from the reader (a parse error or a full queue), not from loading the bytes.
func IsReadError(err error) bool {
	var parseErr ParseError
	return errors.As(err, &parseErr) || errors.Is(err, ErrBusy)
}

// Content is the content fields of a file's content answer; the field order is the answer's (after `file`).
type Content struct {
	Sheets       []string    `json:"sheets"`
	Sheet        *string     `json:"sheet"`
	Rows         *[][]string `json:"rows"`
	RowNumbers   *[]uint64   `json:"row_numbers"`
	FormulaCells []string    `json:"formula_cells"`
	Text         *string     `json:"text"`
	NextOffset   *uint64     `json:"next_offset"`
	NoText       bool        `json:"no_text"`
}

// ContentOf is the content fields of a parse; nil is an empty part.
func ContentOf(parsed *Parsed) Content {
	if parsed == nil {
		empty := Empty()
		parsed = &empty
	}
	content := Content{Sheets: parsed.Sheets, Sheet: parsed.Sheet, Rows: parsed.Rows, RowNumbers: parsed.RowNumbers,
		FormulaCells: parsed.FormulaCells, Text: parsed.Text, NextOffset: parsed.NextOffset, NoText: parsed.NoText}
	if content.Sheets == nil {
		content.Sheets = []string{}
	}
	if content.FormulaCells == nil {
		content.FormulaCells = []string{}
	}
	return content
}
