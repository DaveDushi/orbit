package pages

// Fork: one-time repair (`orbit pages repair-markdown`, page_markdown_repair.rs) of Docs pages that the agent wrote
// before its Markdown converter knew GFM tables and links: such a table is one plain paragraph per row (`| a | b |`,
// then `|---|---|`), and a link is its Markdown text (`[label](https://…)`).
//
// Only blocks in the exact shape the agent's old converter wrote change: plain text (one unstyled text item) without
// children. A run of such paragraphs that is a GFM table becomes one table block, and such a block whose text holds
// an http(s) or mailto Markdown link gets its text re-read as inline Markdown; both go through MarkdownToBlocks, the
// converter of Markdown imports. A repaired block no longer has that shape, so a second run changes nothing.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// repairRequestID is the request id of the repair's page writes (audit log).
const repairRequestID = "repair-page-markdown"

// repairTextBlocks are the block types whose plain text can hold a Markdown link.
var repairTextBlocks = []string{"paragraph", "heading", "bulletListItem", "numberedListItem", "checkListItem", "quote"}

// safeLinks are the link schemes the editor keeps.
var safeLinks = []string{"http://", "https://", "mailto:"}

// plainText is the text of a block in the old converter's shape: one unstyled text item, no children.
func plainText(block any) (string, bool) {
	object, _ := block.(map[string]any)
	content, _ := object["content"].([]any)
	if len(content) != 1 {
		return "", false
	}
	item, _ := content[0].(map[string]any)
	if styles, present := item["styles"]; present {
		if styles, ok := styles.(map[string]any); ok && len(styles) > 0 {
			return "", false
		}
	}
	if children, ok := object["children"].([]any); ok && len(children) > 0 {
		return "", false
	}
	text, ok := item["text"].(string)
	return text, item["type"] == "text" && ok
}

func blockType(block any) string {
	object, _ := block.(map[string]any)
	kind, _ := object["type"].(string)
	return kind
}

func tableRow(block any) (string, bool) {
	text, ok := plainText(block)
	if !ok || blockType(block) != "paragraph" {
		return "", false
	}
	text = strings.TrimSpace(text)
	return text, len(text) > 1 && strings.HasPrefix(text, "|") && strings.HasSuffix(text, "|")
}

// delimiterRow is a GFM delimiter row such as |---|:--:|.
func delimiterRow(text string) bool {
	for _, cell := range strings.Split(strings.Trim(text, "|"), "|") {
		cell = strings.TrimRight(strings.TrimLeft(strings.TrimSpace(cell), ":"), ":")
		if cell == "" || strings.Trim(cell, "-") != "" {
			return false
		}
	}
	return true
}

// hasMarkdownLink: plain text holds a Markdown link with a scheme the editor keeps.
func hasMarkdownLink(text string) bool {
	for _, scheme := range safeLinks {
		if at := strings.Index(text, "]("+scheme); at >= 0 && strings.Contains(text[:at], "[") {
			return true
		}
	}
	return false
}

func safeLink(item any) bool {
	object, _ := item.(map[string]any)
	href, ok := object["href"].(string)
	if object["type"] != "link" || !ok {
		return false
	}
	lower := strings.ToLower(href)
	return slices.ContainsFunc(safeLinks, func(scheme string) bool { return strings.HasPrefix(lower, scheme) })
}

// RepairBlocks is the repaired content, or nil when no block is in a shape this repair changes.
func RepairBlocks(blocks []any) []any {
	out := make([]any, 0, len(blocks))
	changed := false
	for index := 0; index < len(blocks); {
		var rows []string
		for _, block := range blocks[index:] {
			row, ok := tableRow(block)
			if !ok {
				break
			}
			rows = append(rows, row)
		}
		if len(rows) >= 2 && delimiterRow(rows[1]) {
			if converted := doc.MarkdownToBlocks(strings.Join(rows, "\n"), nil); len(converted) == 1 &&
				blockType(converted[0]) == "table" {
				out = append(out, converted[0])
				changed = true
				index += len(rows)
				continue
			}
		}
		block := blocks[index]
		index++
		if text, ok := plainText(block); ok && slices.Contains(repairTextBlocks, blockType(block)) &&
			hasMarkdownLink(text) {
			if converted := doc.MarkdownToBlocks(text, nil); len(converted) == 1 &&
				blockType(converted[0]) == "paragraph" {
				content, _ := converted[0].(map[string]any)["content"].([]any)
				if slices.ContainsFunc(content, safeLink) {
					relinked := map[string]any{}
					for key, value := range block.(map[string]any) {
						relinked[key] = value
					}
					relinked["content"] = content
					out = append(out, relinked)
					changed = true
					continue
				}
			}
		}
		out = append(out, block)
	}
	if !changed {
		return nil
	}
	return out
}

// RepairedPage is one page the repair changed, would change, or could not change.
type RepairedPage struct {
	ID    id.ID
	Title string
	// Why the page was left as it is (it is locked, or changed meanwhile); empty when it changed.
	Skipped string
}

// RepairPages repairs every live page (a dry run only finds them). Pages are written as their last editor, with a
// version check, like an edit: page history keeps the state before when its newest version is older than the
// snapshot interval.
func RepairPages(ctx context.Context, database *db.Database, dryRun bool) ([]RepairedPage, error) {
	rows, err := database.Pool().QueryContext(ctx, "SELECT id, workspace_id, title, updated_by, version, content_json "+
		"FROM pages WHERE deleted_at IS NULL ORDER BY workspace_id, id")
	if err != nil {
		return nil, err
	}
	type page struct {
		id, workspaceID, updatedBy id.ID
		title, content             string
		version                    int64
	}
	var all []page
	for rows.Next() {
		var p page
		if err := rows.Scan(&p.id, &p.workspaceID, &p.title, &p.updatedBy, &p.version, &p.content); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	store := NewStore(database)
	report := []RepairedPage{}
	for _, p := range all {
		content, err := doc.ParseBlocks([]byte(p.content))
		if err != nil {
			return nil, fmt.Errorf("page %s: stored content is not valid: %w", p.id, err)
		}
		repaired := RepairBlocks(content)
		if repaired == nil {
			continue
		}
		entry := RepairedPage{ID: p.id, Title: p.title}
		if !dryRun {
			_, err := store.Update(ctx, p.workspaceID, p.id, p.updatedBy, uint64(p.version),
				Changes{Content: repaired, HasContent: true}, repairRequestID, timestamp.Now())
			var conflict *VersionConflictError
			switch {
			case errors.Is(err, ErrLocked):
				entry.Skipped = "locked"
			case errors.As(err, &conflict):
				entry.Skipped = "changed meanwhile"
			case errors.Is(err, ErrNotFound):
				entry.Skipped = "its last editor cannot see it"
			case err != nil:
				return nil, err
			}
		}
		report = append(report, entry)
	}
	return report, nil
}

// RepairReport is the CLI's text of a repair (cli.rs pages).
func RepairReport(report []RepairedPage, dryRun bool) string {
	lines := make([]string, 0, len(report)+1)
	done := 0
	for _, p := range report {
		title, _ := json.Marshal(p.Title)
		switch {
		case p.Skipped != "":
			lines = append(lines, fmt.Sprintf("skipped %s %s: %s", p.ID, title, p.Skipped))
		case dryRun:
			lines = append(lines, fmt.Sprintf("would repair %s %s", p.ID, title))
			done++
		default:
			lines = append(lines, fmt.Sprintf("repaired %s %s", p.ID, title))
			done++
		}
	}
	verb := "repaired"
	if dryRun {
		verb = "to repair"
	}
	lines = append(lines, fmt.Sprintf("%d page(s) %s, %d skipped", done, verb, len(report)-done))
	return strings.Join(lines, "\n")
}
