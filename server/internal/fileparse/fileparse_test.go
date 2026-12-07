package fileparse

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func request(offset, limit uint64) Request { return Request{Offset: offset, Limit: limit} }

func zipWith(t *testing.T, entries [][2]string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, entry := range entries {
		f, err := w.CreateHeader(&zip.FileHeader{Name: entry[0], Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(entry[1]))
	}
	w.Close()
	return out.Bytes()
}

func TestASaveKeepsTheCSVDelimiterQuotingAndLineEnds(t *testing.T) {
	original := "\ufeffname;note\r\n\"a;b\";\"say \"\"hi\"\"\"\r\nplain;\"two\nlines\"\r\n"
	style := StyleOf([]byte(original), false)
	if style != (DelimitedStyle{Delimiter: ';', CRLF: true, BOM: true}) {
		t.Fatalf("style %+v", style)
	}
	parsed, err := Parse(Delimited, []byte(original), request(0, 100))
	if err != nil {
		t.Fatal(err)
	}
	rows := *parsed.Rows
	if !reflect.DeepEqual(rows[1], []string{"a;b", `say "hi"`}) || !reflect.DeepEqual(rows[2], []string{"plain", "two\nlines"}) {
		t.Fatalf("rows %q", rows)
	}
	if written := string(WriteDelimited(rows, style)); written != original {
		t.Fatalf("written %q", written)
	}
}

func TestTheDelimiterComesFromTheFirstLineOrTheTSVExtension(t *testing.T) {
	for _, c := range []struct {
		text string
		tsv  bool
		want byte
	}{{"a\tb\tc,d\n", false, '\t'}, {"\"a;b;c\",d\n", false, ','}, {"one\n", false, ','}, {"a,b,c\td\n", true, '\t'}} {
		if got := StyleOf([]byte(c.text), c.tsv).Delimiter; got != c.want {
			t.Errorf("%q: %q", c.text, got)
		}
	}
}

func TestRowsAndTextComeInParts(t *testing.T) {
	csv := []byte("a\nb\nc\n")
	first, _ := Parse(Delimited, csv, request(0, 2))
	if len(*first.Rows) != 2 || first.NextOffset == nil || *first.NextOffset != 2 {
		t.Fatalf("first %+v", first)
	}
	last, _ := Parse(Delimited, csv, request(2, 2))
	if !reflect.DeepEqual(*last.Rows, [][]string{{"c"}}) || !reflect.DeepEqual(*last.RowNumbers, []uint64{3}) ||
		last.NextOffset != nil {
		t.Fatalf("last %+v", last)
	}
	text, _ := Parse(Text, []byte("héllo wörld"), request(1, 4))
	if *text.Text != "éllo" || *text.NextOffset != 5 {
		t.Fatalf("text %+v", text)
	}
}

func TestCSVQuirksAsTheCSVCrate(t *testing.T) {
	parsed, _ := Parse(Delimited, []byte("a,\"b\"c,d\"e\n\n\r\nx,\"q\"\"\"\r\n,\n"), request(0, 10))
	want := [][]string{{"a", "bc", `d"e`}, {"x", `q"`}, {"", ""}}
	if !reflect.DeepEqual(*parsed.Rows, want) {
		t.Fatalf("rows %q", *parsed.Rows)
	}
}

func TestBytesThatAreNotUTF8ShowButAreMarked(t *testing.T) {
	parsed, _ := Parse(Text, []byte("caf\xe9"), request(0, 10))
	if parsed.ValidUTF8 || *parsed.Text != "caf�" {
		t.Fatalf("%+v", parsed)
	}
}

func TestAZipBombStopsAtTheLimit(t *testing.T) {
	zeros := strings.Repeat("\x00", 300*1024*1024)
	bomb := zipWith(t, [][2]string{{"xl/workbook.xml", zeros}})
	if len(bomb) > 2*1024*1024 {
		t.Fatal("bomb too large")
	}
	for _, kind := range []Kind{Sheet, Docx} {
		if _, err := Parse(kind, bomb, request(0, 10)); !errors.Is(err, ErrLimit) {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

func TestMalformedFilesAreUnreadableNotAPanic(t *testing.T) {
	for _, c := range []struct {
		kind Kind
		data string
	}{{Sheet, "PK\x03\x04 not a zip"}, {LegacySheet, "\xd0\xcf\x11\xe0 not a workbook"}, {LegacySheet, "neither"},
		{Docx, "PK\x03\x04 not a zip"}, {PDF, "%PDF-1.7 not a pdf"}} {
		if _, err := parseSafely(c.kind, []byte(c.data), request(0, 10)); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", c.kind, err)
		}
	}
}

func TestDocxTextKeepsParagraphsAndEntities(t *testing.T) {
	document := `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>Fish &amp; chips</w:t></w:r></w:p><w:p><w:r><w:t>Second</w:t><w:tab/><w:t>&#65;</w:t></w:r></w:p></w:body></w:document>`
	parsed, err := Parse(Docx, zipWith(t, [][2]string{{"word/document.xml", document}}), request(0, 100))
	if err != nil || *parsed.Text != "Fish & chips\nSecond\tA\n" {
		t.Fatalf("%q %v", *parsed.Text, err)
	}
}

func TestTheKindComesFromTheDetectedTypeAndTheExtension(t *testing.T) {
	octets := "application/octet-stream"
	for _, c := range []struct {
		name, mime string
		want       Kind
	}{{"a.XLSX", octets, Sheet}, {"a.xls", octets, LegacySheet}, {"a.csv", octets, Delimited},
		{"a.tsv", octets, Delimited}, {"a.txt", octets, Text}, {"a.exe", octets, Other},
		{"a.pdf", "application/pdf", PDF}, {"a.pdf", octets, Other}, {"a.txt", "text/html", Other},
		{"a.png", "image/svg+xml", Other}, {"a.bin", "image/png", Image}} {
		if got := Classify(c.name, c.mime); got != c.want {
			t.Errorf("%s %s: %s", c.name, c.mime, got)
		}
	}
}

// Workbooks ------------------------------------------------------------------------------------------------------

const testStyles = `<styleSheet><numFmts count="1"><numFmt numFmtId="164" formatCode="yyyy-mm-dd"/></numFmts><cellXfs count="2"><xf numFmtId="0"/><xf numFmtId="164"/></cellXfs></styleSheet>`
const testSheet = `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><dimension ref="A1:C4"/><sheetData><row r="1" spans="1:3"><c r="A1" t="s" s="1"><v>0</v></c><c r="B1"><v>2</v></c><c r="C1"><f>B1*2</f><v>4</v></c></row><row r="3"><c r="B3" s="1"><v>46000</v></c></row><row r="4"><c r="A4"><f t="array" ref="A4:B5">SUM(A1:A2)</f><v>1</v></c></row></sheetData><drawing r:id="rId1"/></worksheet>`

func testWorkbook(t *testing.T, sheet, extra string, more ...[2]string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	entries := []struct {
		name, body string
		stored     bool
	}{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`, false},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`, false},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Plan" sheetId="1" r:id="rId1"/><sheet name="Other" sheetId="2" r:id="rId2"/></sheets>` + extra + `</workbook>`, false},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet2.xml"/><Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/><Relationship Id="rId4" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml"/></Relationships>`, false},
		{"xl/styles.xml", testStyles, false},
		{"xl/sharedStrings.xml", `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="1" uniqueCount="1"><si><t>Title</t></si></sst>`, false},
		{"xl/worksheets/sheet1.xml", sheet, false},
		{"xl/worksheets/sheet2.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData/></worksheet>`, false},
		{"xl/charts/chart1.xml", `<c:chartSpace xmlns:c="chart"><c:chart/></c:chartSpace>`, false},
		{"xl/drawings/drawing1.xml", `<xdr:wsDr xmlns:xdr="d"/>`, true},
	}
	var vba []byte
	for i := 0; i < 4096; i++ {
		vba = append(vba, byte(i))
	}
	entries = append(entries, struct {
		name, body string
		stored     bool
	}{"xl/vbaProject.bin", string(vba), true})
	for _, m := range more {
		entries = append(entries, struct {
			name, body string
			stored     bool
		}{m[0], m[1], false})
	}
	for _, entry := range entries {
		method := zip.Deflate
		if entry.stored {
			method = zip.Store
		}
		f, err := w.CreateHeader(&zip.FileHeader{Name: entry.name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(entry.body))
	}
	w.Close()
	return out.Bytes()
}

func patchEdits(pairs ...string) PatchRequest {
	var request PatchRequest
	for i := 0; i < len(pairs); i += 2 {
		request.Edits = append(request.Edits, CellEdit{Cell: pairs[i], Value: pairs[i+1]})
	}
	return request
}

func part(t *testing.T, data []byte, name string) string {
	t.Helper()
	archive, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	text, err := readEntry(archive, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func rowsOf(t *testing.T, data []byte, sheet *string) [][]string {
	t.Helper()
	parsed, err := Parse(Sheet, data, Request{Sheet: sheet, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return *parsed.Rows
}

func mustPatch(t *testing.T, data []byte, request PatchRequest) []byte {
	t.Helper()
	patched, err := Patch(data, request)
	if err != nil {
		t.Fatal(err)
	}
	return patched
}

func TestAWorkbookReadsAsRowsWithDatesAndFormulas(t *testing.T) {
	parsed, err := Parse(Sheet, testWorkbook(t, testSheet, ""), Request{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"Title", "2", "4"}, {"", "2025-12-09"}, {"1"}}
	if !reflect.DeepEqual(*parsed.Rows, want) || !reflect.DeepEqual(*parsed.RowNumbers, []uint64{1, 3, 4}) ||
		!reflect.DeepEqual(parsed.FormulaCells, []string{"C1", "A4"}) || !reflect.DeepEqual(parsed.Sheets, []string{"Plan", "Other"}) {
		t.Fatalf("%q %v %v", *parsed.Rows, *parsed.RowNumbers, parsed.FormulaCells)
	}
}

func TestOnlyTheSheetAndTheWorkbookChangeByteForByte(t *testing.T) {
	original := testWorkbook(t, testSheet, "")
	patched := mustPatch(t, original, patchEdits("B1", "9"))
	before, _ := zip.NewReader(bytes.NewReader(original), int64(len(original)))
	after, _ := zip.NewReader(bytes.NewReader(patched), int64(len(patched)))
	if len(before.File) != len(after.File) {
		t.Fatal("parts differ")
	}
	for i, old := range before.File {
		changed := after.File[i]
		if old.Name != changed.Name {
			t.Fatalf("order: %s %s", old.Name, changed.Name)
		}
		rawOld, _ := old.OpenRaw()
		rawNew, _ := changed.OpenRaw()
		a, _ := io.ReadAll(rawOld)
		b, _ := io.ReadAll(rawNew)
		same := bytes.Equal(a, b) && old.CRC32 == changed.CRC32
		if (old.Name == "xl/worksheets/sheet1.xml" || old.Name == "xl/workbook.xml") == same {
			t.Errorf("%s same=%v", old.Name, same)
		}
	}
	want := strings.ReplaceAll(strings.ReplaceAll(testSheet, `<c r="B1"><v>2</v></c>`, `<c r="B1"><v>9</v></c>`),
		` spans="1:3"`, "")
	if got := part(t, patched, "xl/worksheets/sheet1.xml"); got != want {
		t.Fatalf("%s", got)
	}
}

func TestAFormatStaysAndATextCellStaysText(t *testing.T) {
	patched := mustPatch(t, testWorkbook(t, testSheet, ""), patchEdits("A1", "12", "B3", "2026-11-05"))
	sheet := part(t, patched, "xl/worksheets/sheet1.xml")
	for _, want := range []string{`<c r="A1" s="1" t="inlineStr"><is><t xml:space="preserve">12</t></is></c>`,
		`<c r="B3" s="1"><v>46331</v></c>`} {
		if !strings.Contains(sheet, want) {
			t.Fatalf("%s lacks %s", sheet, want)
		}
	}
	rows := rowsOf(t, patched, nil)
	if rows[0][0] != "12" || rows[1][1] != "2026-11-05" {
		t.Fatalf("%q", rows)
	}
}

func TestNumbersTextAndMarkupAreWrittenCorrectly(t *testing.T) {
	patched := mustPatch(t, testWorkbook(t, testSheet, ""), patchEdits("B1", `<b>&"x"`, "D1", "12.5", "E1", "007", "F1", "+1"))
	sheet := part(t, patched, "xl/worksheets/sheet1.xml")
	if !strings.Contains(sheet, "&lt;b&gt;&amp;&quot;x&quot;") || !strings.Contains(sheet, `<c r="D1"><v>12.5</v></c>`) {
		t.Fatal(sheet)
	}
	if rows := rowsOf(t, patched, nil); !reflect.DeepEqual(rows[0], []string{"Title", `<b>&"x"`, "4", "12.5", "007", "+1"}) {
		t.Fatalf("%q", rows[0])
	}
}

func TestNewCellsAndRowsGoInOrderAndGrowTheDimension(t *testing.T) {
	patched := mustPatch(t, testWorkbook(t, testSheet, ""), patchEdits("A3", "before", "D3", "after", "A2", "new row", "B9", "last"))
	if sheet := part(t, patched, "xl/worksheets/sheet1.xml"); !strings.Contains(sheet, `<dimension ref="A1:D9"/>`) {
		t.Fatal(sheet)
	}
	rows := rowsOf(t, patched, nil)
	if rows[1][0] != "new row" || !reflect.DeepEqual(rows[2], []string{"before", "2025-12-09", "", "after"}) ||
		!reflect.DeepEqual(rows[len(rows)-1], []string{"", "last"}) {
		t.Fatalf("%q", rows)
	}
	other := "Other"
	request := patchEdits("A1", "first")
	request.Sheet = &other
	if rows := rowsOf(t, mustPatch(t, testWorkbook(t, testSheet, ""), request), &other); !reflect.DeepEqual(rows, [][]string{{"first"}}) {
		t.Fatalf("%q", rows)
	}
}

func patchError(t *testing.T, data []byte, request PatchRequest) PatchError {
	t.Helper()
	_, err := Patch(data, request)
	var known *PatchError
	if !errors.As(err, &known) {
		t.Fatalf("error %v", err)
	}
	return *known
}

func TestClearingKeepsTheFormatAndFormulaCellsRefuse(t *testing.T) {
	patched := mustPatch(t, testWorkbook(t, testSheet, ""), patchEdits("B3", ""))
	if !strings.Contains(part(t, patched, "xl/worksheets/sheet1.xml"), `<c r="B3" s="1"/>`) {
		t.Fatal("format lost")
	}
	for _, c := range [][2]string{{"C1", "1"}, {"C1", ""}, {"A4", "1"}, {"B5", "1"}} {
		if got := patchError(t, testWorkbook(t, testSheet, ""), patchEdits(c[0], c[1])); got != (PatchError{"formula", c[0]}) {
			t.Errorf("%v: %v", c, got)
		}
	}
}

func TestAProtectedSheetAndBadInputAreRefused(t *testing.T) {
	locked := strings.Replace(testSheet, "</sheetData>", `</sheetData><sheetProtection sheet="1"/>`, 1)
	if got := patchError(t, testWorkbook(t, locked, ""), patchEdits("B1", "1")); got != (PatchError{"protected", "Plan"}) {
		t.Fatal(got)
	}
	file := testWorkbook(t, testSheet, "")
	for _, bad := range []string{"b1", "1", "XFE1", "A0", "A1048577", "A1:B2"} {
		if got := patchError(t, file, patchEdits(bad, "x")); got != (PatchError{"invalid_cell", bad}) {
			t.Errorf("%s: %v", bad, got)
		}
	}
	if got := patchError(t, file, patchEdits("B1", "a\x01b")); got != (PatchError{"invalid_value", "B1"}) {
		t.Fatal(got)
	}
	if got := patchError(t, []byte("\xd0\xcf\x11\xe0 xls"), patchEdits("B1", "1")); got.Kind != "unreadable" {
		t.Fatal(got)
	}
	none := "None"
	request := patchEdits("A1", "x")
	request.Sheet = &none
	if got := patchError(t, file, request); got.Kind != "unknown_sheet" {
		t.Fatal(got)
	}
}

func TestATableHeaderIsRefusedAndItsRowsChange(t *testing.T) {
	file := testWorkbook(t, testSheet, "",
		[2]string{"xl/worksheets/_rels/sheet1.xml.rels", `<Relationships xmlns="r"><Relationship Id="rId1" Type="http://x/relationships/table" Target="../tables/table1.xml"/></Relationships>`},
		[2]string{"xl/tables/table1.xml", `<table ref="A1:B3" name="T"/>`})
	if got := patchError(t, file, patchEdits("B1", "x")); got != (PatchError{"table_header", "B1"}) {
		t.Fatal(got)
	}
	mustPatch(t, file, patchEdits("B3", "x"))
}

func TestRecalculationOnOpenIsSetWhereTheSchemaWantsIt(t *testing.T) {
	for _, c := range [][2]string{
		{"", `</sheets><calcPr fullCalcOnLoad="1"/></workbook>`},
		{"<definedNames/><extLst/>", `<definedNames/><calcPr fullCalcOnLoad="1"/><extLst/>`},
		{`<calcPr calcId="191029" fullCalcOnLoad="0" calcMode="manual"/>`, `<calcPr calcId="191029" calcMode="manual" fullCalcOnLoad="1"/>`},
	} {
		patched := mustPatch(t, testWorkbook(t, testSheet, c[0]), patchEdits("B1", "1"))
		if got := part(t, patched, "xl/workbook.xml"); !strings.Contains(got, c[1]) {
			t.Errorf("%s", got)
		}
	}
}

func TestAByteOrderMarkAndAPrefixAreKeptInMind(t *testing.T) {
	prefixed := strings.NewReplacer("<worksheet xmlns=", "\ufeff<x:worksheet xmlns:x=", "</worksheet>", "</x:worksheet>",
		"<dimension", "<x:dimension", "sheetData>", "x:sheetData>", "<row", "<x:row", "</row", "</x:row",
		"<c ", "<x:c ", "</c>", "</x:c>", "<v>", "<x:v>", "</v>", "</x:v>", "<f", "<x:f", "</f>", "</x:f>").Replace(testSheet)
	patched := mustPatch(t, testWorkbook(t, prefixed, ""), patchEdits("D1", "7", "A9", "text"))
	sheet := part(t, patched, "xl/worksheets/sheet1.xml")
	if !strings.Contains(sheet, `<x:c r="D1"><x:v>7</x:v></x:c>`) || !strings.Contains(sheet, `<x:row r="9">`) {
		t.Fatal(sheet)
	}
}

func TestCellNamesRoundTrip(t *testing.T) {
	for _, c := range []struct {
		name        string
		row, column uint32
	}{{"A1", 1, 0}, {"Z9", 9, 25}, {"AA10", 10, 26}, {"XFD1048576", 1_048_576, 16_383}} {
		if at, ok := ParseCell(c.name); !ok || at != [2]uint32{c.row, c.column} || CellName(c.row, c.column) != c.name {
			t.Errorf("%s", c.name)
		}
	}
}
