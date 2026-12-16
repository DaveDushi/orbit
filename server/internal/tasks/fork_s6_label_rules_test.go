package tasks

import "testing"

// Fork (S6): the owner switch's name match.
func TestOwnerLabelsNameAMemberByHandleOrNameInAnyCase(t *testing.T) {
	for label, want := range map[string]string{"owner:raymond": "raymond", "Owner: David-S ": "David-S", "owner:": "",
		"bug": "", "own": ""} {
		if got, _ := ownerName(label); got != want {
			t.Errorf("ownerName(%q) = %q, want %q", label, got, want)
		}
	}
	if !namesMember("RAYMOND", "raymond@example.com", "Ray Mond") || !namesMember("david-s", "ds@example.com", "David S") ||
		!namesMember("erol", "e.k@example.com", "Erol") || namesMember("david", "ds@example.com", "David S") {
		t.Error("namesMember does not match by handle or name in any case")
	}
}
