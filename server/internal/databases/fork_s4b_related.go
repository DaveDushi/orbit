package databases

// Fork (S4b): for the token API's agent rules (Rust token_api/databases.rs related_page_id).

// RelatedPageID is the page id of a related page {id, title} in an agent row value (a relation item, or a page that a
// rollup or formula shows); false for any other value.
func RelatedPageID(item any) (string, bool) {
	switch v := item.(type) {
	case agentPage:
		return v.ID.String(), true
	case map[string]any:
		if _, titled := v["title"]; len(v) != 2 || !titled {
			return "", false
		}
		text, ok := v["id"].(string)
		return text, ok
	}
	return "", false
}
