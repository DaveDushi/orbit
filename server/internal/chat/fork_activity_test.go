package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

func decoded(t *testing.T, text string) any {
	t.Helper()
	var value any
	if err := jsonx.Decode([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

const card = `{"type":"ui","version":1,"title":"T","spec":{"root":"t","elements":{"t":{"type":"Text","props":{"text":"hi"},"children":[]}}}}`

func TestAnAgentAnswerKeepsItsActivityBesideItsCard(t *testing.T) {
	activity := `{"type":"agent_activity","status":"done","started_at":1000,"ended_at":43000,"steps":[` +
		`{"tool":"search_tasks","label":"Searching tasks for “onboarding”","detail":"{\"query\":\"onboarding\"}"},` +
		`{"tool":"read_page","label":"Reading a page","count":2,"error":"not found"}],"omitted":3}`
	blocks, err := ParseAgentBlocks(decoded(t, "["+card+","+activity+"]"))
	if err != nil {
		t.Fatal(err)
	}
	stored := blocksToJSON(blocks)
	for _, want := range []string{`"type":"agent_activity"`, `"count":2`, `"error":"not found"`, `"omitted":3`, `"ended_at":43000`} {
		if !strings.Contains(stored, want) {
			t.Errorf("stored %s lacks %s", stored, want)
		}
	}
	// Read back as stored, it is the same block.
	var again []MessageBlock
	if err := json.Unmarshal([]byte(stored), &again); err != nil || blocksToJSON(again) != stored {
		t.Errorf("round trip: %v %s", err, blocksToJSON(again))
	}
	// A working run has no end yet; it names its driver (the apps show Stop to them).
	working, err := ParseAgentBlocks(decoded(t, `[{"type":"agent_activity","status":"working","started_at":1,"steps":[],"driver_id":"0199c3a0-0000-7000-8000-00000000000a"}]`))
	if err != nil || !strings.Contains(blocksToJSON(working), `"driver_id":"0199c3a0-0000-7000-8000-00000000000a"`) {
		t.Errorf("working: %v %s", err, blocksToJSON(working))
	}
}

func TestAnActivityKeepsItsLimits(t *testing.T) {
	for name, blocks := range map[string]string{
		"two activities": `[{"type":"agent_activity","status":"done","started_at":1,"steps":[]},{"type":"agent_activity","status":"done","started_at":1,"steps":[]}]`,
		"two cards":      "[" + card + "," + card + "]",
		"bad status":     `[{"type":"agent_activity","status":"sleeping","started_at":1,"steps":[]}]`,
		"ends early":     `[{"type":"agent_activity","status":"done","started_at":5,"ended_at":4,"steps":[]}]`,
		"empty label":    `[{"type":"agent_activity","status":"done","started_at":1,"steps":[{"tool":"x","label":" "}]}]`,
		"long error":     `[{"type":"agent_activity","status":"done","started_at":1,"steps":[{"tool":"x","label":"y","error":"` + strings.Repeat("e", 301) + `"}]}]`,
		"zero count":     `[{"type":"agent_activity","status":"done","started_at":1,"steps":[{"tool":"x","label":"y","count":0}]}]`,
		"other block":    `[{"type":"divider"}]`,
		"bad driver":     `[{"type":"agent_activity","status":"working","started_at":1,"steps":[],"driver_id":"ann"}]`,
	} {
		if _, err := ParseAgentBlocks(decoded(t, blocks)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	many := make([]string, 101)
	for index := range many {
		many[index] = `{"tool":"x","label":"y"}`
	}
	if _, err := ParseAgentBlocks(decoded(t, `[{"type":"agent_activity","status":"done","started_at":1,"steps":[`+strings.Join(many, ",")+`]}]`)); err == nil {
		t.Error("101 steps: accepted")
	}
}

func TestOnlyTheTeamAgentSendsAnActivity(t *testing.T) {
	if _, err := ParseExternalAgentBlocks(decoded(t, `[{"type":"agent_activity","status":"done","started_at":1,"steps":[]}]`)); err == nil {
		t.Error("an external agent's activity was accepted")
	}
	// A payload's block of a type it may not post is left out, as other unknown blocks.
	if blocks, err := ParseBlocks(decoded(t, `[{"type":"agent_activity","status":"done","started_at":1,"steps":[]}]`)); err != nil || len(blocks) != 0 {
		t.Errorf("a payload's activity: %v %v", blocks, err)
	}
}
