package agent

// The memory's block arithmetic and rules (memory.go).

import (
	"math/bits"
	"testing"
)

func assertTiling(t *testing.T, total uint64, blocks []block) {
	t.Helper()
	next := uint64(0)
	for _, b := range blocks {
		if b.lo != next || b.size&(b.size-1) != 0 || b.lo%b.size != 0 {
			t.Fatalf("%d: %v", total, blocks)
		}
		next = b.lo + b.size
	}
	if next != total {
		t.Fatalf("%d: %v", total, blocks)
	}
}

func TestASmallMemoryIsReadWordForWord(t *testing.T) {
	if got := cover(3, 10); len(got) != 3 || got[2] != (block{2, 1}) {
		t.Fatal(got)
	}
	if len(cover(0, 10)) != 0 {
		t.Fatal("empty")
	}
}

func TestTheWakeViewFitsItsBudgetAndKeepsTheNewestInDetail(t *testing.T) {
	for _, total := range []uint64{5, 17, 100, 1_000, 12_345} {
		for _, lines := range []uint64{1, 4, 12, 40, 96} {
			blocks := cover(total, lines)
			assertTiling(t, total, blocks)
			fewest := uint64(bits.OnesCount64(total))
			if uint64(len(blocks)) > max(lines, fewest) {
				t.Fatalf("%d %d: %d", total, lines, len(blocks))
			}
			for i := 1; i < len(blocks); i++ {
				if blocks[i-1].size < blocks[i].size {
					t.Fatalf("sizes grow: %v", blocks)
				}
			}
			if lines >= 12 {
				if blocks[len(blocks)-1].size != 1 || uint64(len(blocks)) <= min(lines, total)/2 {
					t.Fatalf("%d %d: %v", total, lines, blocks)
				}
			}
		}
	}
}

func TestBlocksAreDueBottomUpOnceTheirHalvesExist(t *testing.T) {
	written := func(blocks ...block) map[block]summaryState {
		out := map[block]summaryState{}
		for _, b := range blocks {
			out[b] = summaryState{written: true}
		}
		return out
	}
	none := map[uint64]bool{}
	if got := dueBlocks(5, written(), none, 0); len(got) != 2 || got[0] != (dueBlock{0, 2, false}) || got[1] != (dueBlock{2, 2, false}) {
		t.Fatal(got)
	}
	if got := dueBlocks(5, written(block{0, 2}, block{2, 2}), none, 0); len(got) != 1 || got[0] != (dueBlock{0, 4, false}) {
		t.Fatal(got)
	}
	if got := dueBlocks(5, written(block{0, 2}, block{2, 2}, block{0, 4}), none, 0); len(got) != 0 {
		t.Fatal(got)
	}
	claimed := map[block]summaryState{{0, 2}: {until: 1_000}}
	if got := dueBlocks(4, claimed, none, 999); len(got) != 1 || got[0] != (dueBlock{2, 2, false}) {
		t.Fatal(got)
	}
	if got := dueBlocks(4, claimed, none, 1_000); len(got) != 2 {
		t.Fatal(got)
	}
	deleted := map[uint64]bool{0: true, 1: true, 3: true}
	if got := dueBlocks(4, map[block]summaryState{}, deleted, 0); len(got) != 2 || got[0] != (dueBlock{0, 2, true}) || got[1] != (dueBlock{2, 2, false}) {
		t.Fatal(got)
	}
	emptied := map[block]summaryState{{0, 2}: {written: true, empty: true}, {2, 2}: {written: true, empty: true}}
	if got := dueBlocks(4, emptied, deleted, 0); len(got) != 1 || got[0] != (dueBlock{0, 4, true}) {
		t.Fatal(got)
	}
}

func TestOnlyRealBlocksParse(t *testing.T) {
	if b, ok := parseBlock("#0-1"); !ok || b != (block{0, 2}) {
		t.Fatal(b)
	}
	if b, ok := parseBlock("16-31"); !ok || b != (block{16, 16}) {
		t.Fatal(b)
	}
	for _, wrong := range []string{"4-4", "5-6", "4-6", "8-15x", "a-b", "3-2", "-1"} {
		if _, ok := parseBlock(wrong); ok {
			t.Errorf("%q parses", wrong)
		}
	}
}
