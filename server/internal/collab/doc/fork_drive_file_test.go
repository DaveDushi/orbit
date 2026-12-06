package doc

import (
	"strings"
	"testing"
)

type driveLinks struct {
	KeepLinks
	file DriveFileLink
}

func (l driveLinks) DriveFile(string, string) DriveFileLink { return l.file }

// Fork: a driveFile block shows as the reader may see its file (Rust export/markdown.rs), and Markdown that keeps
// its line keeps the block (markdown_merge.rs).
func TestDriveFileBlocks(t *testing.T) {
	blocks := []any{
		map[string]any{"id": "p1", "type": "paragraph", "content": "Intro"},
		map[string]any{"id": "d1", "type": "driveFile", "props": map[string]any{"workspaceId": "w", "nodeId": "n"},
			"children": []any{}},
	}
	available := driveLinks{file: DriveFileLink{State: DriveFileAvailable,
		Link: PageLink{Title: " Plan [v2].pdf ", Href: "/drive/f1"}}}
	for name, c := range map[string]struct {
		resolver ExportLinkResolver
		want     string
	}{
		"no resolver": {KeepLinks{}, "*Locked Drive file*"},
		"locked":      {driveLinks{}, "*Locked Drive file*"},
		"unavailable": {driveLinks{file: DriveFileLink{State: DriveFileUnavailable}}, "*File not available*"},
		"available":   {available, `[Plan \[v2\].pdf](/drive/f1)`},
	} {
		got := BlocksToMarkdown(blocks, c.resolver)
		if want := "Intro\n\n" + c.want + "\n"; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	markdown := BlocksToMarkdown(blocks, available)
	kept := Merge(blocks, strings.Replace(markdown, "Intro", "Intro changed", 1), nil, available)
	if len(kept) != 2 || get(kept[1], "type") != "driveFile" || get(kept[1], "id") != "d1" {
		t.Fatalf("unchanged line: %#v", kept)
	}
	changed := Merge(blocks, "Intro\n\n[Other](/drive/f2)\n", nil, available)
	if len(changed) != 2 || get(changed[1], "type") != "paragraph" || get(changed[1], "id") != "d1" {
		t.Fatalf("changed line: %#v", changed)
	}
}
