package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// The apps read every catalog list as a list (a nil slice is JSON null), and each entry must be addable as it says.
func TestCatalogEntriesAreWellFormed(t *testing.T) {
	data, err := json.Marshal(Catalog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "null") {
		t.Fatalf("a catalog list is null: %s", data)
	}
	seen := map[string]bool{}
	for _, entry := range Catalog {
		if seen[entry.ID] || !ValidSlug(entry.ID) || entry.Name == "" || len(entry.Reads) == 0 {
			t.Errorf("%s: id, name or reads", entry.ID)
		}
		seen[entry.ID] = true
		if !entry.allows(entry.Mode) || slices.ContainsFunc(entry.Modes, func(mode string) bool { return !slices.Contains(connectModes, mode) }) {
			t.Errorf("%s: modes %s %v", entry.ID, entry.Mode, entry.Modes)
		}
		if (len(entry.Servers) == 0) == (entry.Setup == "") {
			t.Errorf("%s: servers or a setup form, one of them", entry.ID)
		}
		if entry.OAuthApp != "" && oauthAppByID(entry.OAuthApp) == nil {
			t.Errorf("%s: unknown OAuth app %s", entry.ID, entry.OAuthApp)
		}
		for _, server := range entry.Servers {
			if !strings.HasPrefix(server.URL, "https://") || (len(entry.Servers) > 1 && server.Name == "") {
				t.Errorf("%s: server %v", entry.ID, server)
			}
		}
		if CatalogEntryOf(strings.ToUpper(entry.Name)) != &Catalog[slices.IndexFunc(Catalog, func(e CatalogEntry) bool { return e.ID == entry.ID })] {
			t.Errorf("%s: not found by its name", entry.ID)
		}
	}
}
