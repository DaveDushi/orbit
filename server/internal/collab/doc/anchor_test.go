package doc

import (
	"testing"

	ygo "github.com/Deln0r/ygo"
)

func paragraph(id, text string) map[string]any {
	return map[string]any{"type": "paragraph", "id": id, "props": map[string]any{},
		"content": []any{map[string]any{"type": "text", "text": text, "styles": map[string]any{}}}, "children": []any{}}
}

func TestAnchorOfReadsTheMarkedTextOfOneThread(t *testing.T) {
	d := NewDoc(1)
	if err := ygo.ApplyUpdate(d, BlocksToUpdate([]any{paragraph("a", "Pack the box. Tape it twice."),
		paragraph("b", "Ship before 15:00.")}, 2)); err != nil {
		t.Fatal(err)
	}
	if got := AnchorOf(d, "t1"); got.Blocks != 0 || got.Text != "" {
		t.Fatalf("no mark: %+v", got)
	}
	if !MarkComment(d, "Tape it twice.", "t1") || !MarkComment(d, "Ship", "t2") {
		t.Fatal("marking failed")
	}
	if got := AnchorOf(d, "t1"); got.Blocks != 1 || got.Text != "Tape it twice." {
		t.Fatalf("t1: %+v", got)
	}
	if got := AnchorOf(d, "t2"); got.Blocks != 1 || got.Text != "Ship" {
		t.Fatalf("t2: %+v", got)
	}
	if !MarkComment(d, "before 15:00.", "t1") {
		t.Fatal("second block")
	}
	if got := AnchorOf(d, "t1"); got.Blocks != 2 || got.Text != "Tape it twice.\nbefore 15:00." {
		t.Fatalf("two blocks: %+v", got)
	}
	// The marks are not styles: the blocks read as before.
	blocks := DocToBlocks(d)
	if len(blocks) != 2 || !SameText(BlocksToMarkdown(blocks, KeepLinks{}), "Pack the box. Tape it twice.\n\nShip before 15:00.") {
		t.Fatalf("blocks: %v", blocks)
	}
	if !SameText(" a\n b ", "a b") || SameText("a", "b") {
		t.Fatal("SameText")
	}
}
