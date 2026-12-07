package chat

// Fork (merge round 1, S7's need): a message sent from the Ask bar carries the page the caller is on, for the team
// agent (Rust agent::inputs::PageContext). It is kept only when the message is for an agent; never shown in chat.

import (
	"slices"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// pageTitleMaxChars is the longest item title the agent gets (PAGE_TITLE_MAX_CHARS).
const pageTitleMaxChars = 200

var (
	pageAreas     = []string{"home", "tasks", "docs", "drive", "activity", "settings", "account", "admin", "apps", "other"}
	pageItemKinds = []string{"task", "doc", "drive_folder"}
)

// PageContext is the Ask bar's page: the area and the task, doc or Drive folder open on it.
type PageContext struct {
	Page string    `json:"page"`
	Item *PageItem `json:"item"`
}

type PageItem struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Title string `json:"title"`
}

// valid: the area and kind are known names and the item id is an id (serde's enums and Id).
func (p *PageContext) valid() bool {
	if !slices.Contains(pageAreas, p.Page) {
		return false
	}
	if p.Item == nil {
		return true
	}
	if !slices.Contains(pageItemKinds, p.Item.Kind) {
		return false
	}
	_, err := id.Parse(p.Item.ID)
	return err == nil
}

// cleanedJSON is the context with a title that is one short line (PageContext::cleaned), as JSON.
func (p *PageContext) cleanedJSON() ([]byte, error) {
	cleaned := *p
	if p.Item != nil {
		item := *p.Item
		runes := []rune(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, item.Title))
		if len(runes) > pageTitleMaxChars {
			runes = runes[:pageTitleMaxChars]
		}
		item.Title = strings.TrimSpace(string(runes))
		cleaned.Item = &item
	}
	return jsonx.Marshal(cleaned)
}
