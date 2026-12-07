package external

// Fork (S5b drive): the file reader of get_message_file: the server's file parser (fileparse), so PDF, Word,
// workbooks and CSV files are read as the chat panel reads them. S8 sets it in app/mount_mcp.go:
// `agents.Reader = external.ParserReader{}`.

import (
	"context"
	"errors"

	"github.com/coollabsio/orbit/server/internal/fileparse"
)

// ParserReader is FileReader on fileparse.Shared().
type ParserReader struct{}

var parserKinds = map[FileKind]fileparse.Kind{KindImage: fileparse.Image, KindPdf: fileparse.PDF,
	KindSheet: fileparse.Sheet, KindLegacySheet: fileparse.LegacySheet, KindDelimited: fileparse.Delimited,
	KindDocx: fileparse.Docx, KindText: fileparse.Text, KindOther: fileparse.Other}

func (ParserReader) Read(ctx context.Context, kind FileKind, fileName string, sizeBytes uint64, offset, limit uint64,
	sheet *string, data func(context.Context) ([]byte, error)) (*Parsed, error) {
	parsed, err := fileparse.Shared().Read(ctx, parserKinds[kind], fileName, sizeBytes,
		fileparse.TextQuery(offset, limit, sheet), data)
	if errors.Is(err, fileparse.ErrBusy) {
		return nil, ErrReaderBusy
	}
	if err != nil || parsed == nil {
		return nil, err
	}
	sheets := parsed.Sheets
	if sheets == nil {
		sheets = []string{}
	}
	return &Parsed{Sheets: sheets, Sheet: parsed.Sheet, Rows: parsed.Rows, Text: parsed.Text,
		NextOffset: parsed.NextOffset, NoText: parsed.NoText}, nil
}
