package agent

import "testing"

func TestATranscriptNamesAnAgentByItsNameOrHandle(t *testing.T) {
	for _, c := range []struct {
		text, name string
		want       int
	}{{"Hey Donna, can you ship it?", "Donna", 4}, {"donna ship it", "Donna", 0}, {"ask @research-bot later", "Research Bot", 5},
		{"the research bot knows", "Research Bot", 4}, {"Donnas are many", "Donna", -1}, {"Madonna sings", "Donna", -1},
		{"nothing here", "Donna", -1}, {"anything", "  ", -1}, {"Ask Bo.t", "Bo.t", 4}} {
		if got := NameAt(c.text, c.name); got != c.want {
			t.Errorf("%q in %q: %d, want %d", c.name, c.text, got, c.want)
		}
	}
}
