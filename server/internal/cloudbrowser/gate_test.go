package cloudbrowser

import "testing"

// While an agent works, the owner still uses their own tabs: only input to the agent's tab waits for Take over
// (2026-12-24).
func TestOwnerInputWaitsOnlyOnTheAgentsTab(t *testing.T) {
	cases := []struct {
		kind                          string
		agentWorks, taken, onAgentTab bool
		want                          bool
	}{
		{"mouse", false, false, true, true},
		{"mouse", true, false, true, false},
		{"text", true, false, true, false},
		{"mouse", true, true, true, true},
		{"mouse", true, false, false, true},
		{"nav", true, false, false, true},
		{"tab", true, false, true, true},
	}
	for _, c := range cases {
		if got := OwnerInputPasses(c.kind, c.agentWorks, c.taken, c.onAgentTab); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
	for data, want := range map[string][2]bool{
		`{"type":"state","tabs":[{"id":"a","active":true,"agent":true},{"id":"b"}]}`:               {true, true},
		`{"type":"state","tabs":[{"id":"a","active":true,"agent":false},{"id":"b","agent":true}]}`: {false, true},
		`{"type":"state","tabs":[]}`: {false, true},
		`{"type":"control"}`:         {false, false},
		`not json`:                   {false, false},
	} {
		front, ok := frontIsAgentTab([]byte(data))
		if front != want[0] || ok != want[1] {
			t.Errorf("%s: got %v %v, want %v", data, front, ok, want)
		}
	}
}
