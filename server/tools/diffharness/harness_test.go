package main

import (
	"encoding/hex"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestDiffJSONTellsMissingFromNullFromExtra(t *testing.T) {
	a, _ := decodeJSON([]byte(`{"gone":1,"nulled":"x","same":[1,2]}`))
	b, _ := decodeJSON([]byte(`{"nulled":null,"same":[1,2],"added":true}`))
	var lines []string
	diffJSON("", a, b, &lines)
	want := []string{
		`/added: extra in B (B=true)`,
		`/gone: missing in B (A=1)`,
		`/nulled: A="x" B=null`,
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("got %q", lines)
	}
}

// Two servers that create the same rows give equal output, though their ids differ; a server whose later
// response points at another new id than the one it created does not.
func TestNewIDsCompareByOrderOfAppearance(t *testing.T) {
	start := time.Now()
	newID := func(n int) string {
		millis := uint64(start.UnixMilli())
		return fmt.Sprintf("%08x-%04x-7000-8000-%012x", millis>>16, millis&0xffff, n)
	}
	// Step 1 creates a task, step 2 refers to it; B refers to `referenced`.
	compare := func(created, referenced string) []string {
		na, nb := newNormalizer(start, &Config{}), newNormalizer(start, &Config{})
		var lines []string
		steps := [][2]string{
			{fmt.Sprintf(`{"id":%q,"created_at":%d}`, newID(1), start.UnixMilli()),
				fmt.Sprintf(`{"id":%q,"created_at":%d}`, created, start.UnixMilli()+5)},
			{fmt.Sprintf(`{"task_id":%q}`, newID(1)), fmt.Sprintf(`{"task_id":%q}`, referenced)},
		}
		for _, step := range steps {
			a, _ := decodeJSON([]byte(step[0]))
			b, _ := decodeJSON([]byte(step[1]))
			diffJSON("", na.Value("", a, false), nb.Value("", b, false), &lines)
		}
		return lines
	}
	if lines := compare(newID(7), newID(7)); len(lines) != 0 {
		t.Fatalf("equal behavior differs: %q", lines)
	}
	if lines := compare(newID(7), newID(8)); len(lines) != 1 {
		t.Fatalf("wrong reference: got %q", lines)
	}
}

// A next_cursor is hex of JSON with the page's last ids: two servers that agree give equal placeholders.
func TestCursorsCompareByTheirDecodedIDs(t *testing.T) {
	start := time.Now()
	newID := func(n int) string {
		millis := uint64(start.UnixMilli())
		return fmt.Sprintf("%08x-%04x-7000-8000-%012x", millis>>16, millis&0xffff, n)
	}
	cursor := func(id string) string {
		return hex.EncodeToString([]byte(fmt.Sprintf(`{"fingerprint":"f1","id":%q}`, id)))
	}
	na, nb := newNormalizer(start, &Config{}), newNormalizer(start, &Config{})
	a, b := na.String("next_cursor", cursor(newID(1)), false), nb.String("next_cursor", cursor(newID(2)), false)
	if a != b || a != `<cursor:{"fingerprint":"f1","id":"<id:1>"}>` {
		t.Fatalf("A %s, B %s", a, b)
	}
	if got := na.String("", "deadbeef", false); got != "deadbeef" {
		t.Fatalf("plain hex changed: %s", got)
	}
}

// A request id inside a body that is compared as text (problem JSON against a plain-text error) is no new id: it
// must not take an <id:N> number and shift the later ids of its side (the s5b-files cascade, S5c).
func TestRequestIDInTextTakesNoIDNumber(t *testing.T) {
	start := time.Now()
	millis := uint64(start.UnixMilli())
	requestID := fmt.Sprintf("%08x-%04x-7000-8000-%012x", millis>>16, millis&0xffff, 1)
	row := fmt.Sprintf("%08x-%04x-7000-8000-%012x", millis>>16, millis&0xffff, 2)
	n := newNormalizer(start, &Config{})
	n.learnRequestID(requestID)
	if got := n.String("", fmt.Sprintf(`{"request_id":%q}`, requestID), false); got != `{"request_id":"<request-id>"}` {
		t.Fatalf("got %s", got)
	}
	if got := n.String("id", row, false); got != "<id:1>" {
		t.Fatalf("the first new id is %s", got)
	}
}

// Two LibreOffice runs of one file differ only in the creation date, the file id and the checksum (S5 previews).
func TestPDFVolatilePartsAreMasked(t *testing.T) {
	pdf := func(date, id, sum string) []byte {
		return []byte("%PDF-1.7\n<</CreationDate(D:" + date + "Z')/Producer(LibreOffice)>>\n/ID [ <" + id + ">\n<" + id +
			"> ]\n/DocChecksum /" + sum + "\n>>\nstartxref")
	}
	a := pdfVolatile(pdf("20261207024318", "549253E8FB4C593317991ABC2069972A", "6109B541E22198EE46BA6B0ACE98F125"))
	b := pdfVolatile(pdf("20261207024319", "BA90FCD95B2B723B708A37DC03A866D2", "D097F4338C42B03C09D5C5A1BB7840A5"))
	if string(a) != string(b) {
		t.Fatalf("A=%q B=%q", a, b)
	}
	if text := s5Text("[mov,mp4 @ 0x55c1ed5a2400] moov atom not found"); text != "[mov,mp4 @ <pointer>] moov atom not found" {
		t.Fatalf("got %q", text)
	}
}
