package workspaces_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Fork (S4b): Rust tests/member_suspension.rs and tests/workspace_logo_api.rs (the business rules) as Go tests.

func (e *env) suspend(actor client, workspace, membership string, suspended bool) response {
	e.t.Helper()
	return actor.do("POST", "/api/v1/workspaces/"+workspace+"/members/"+membership+"/suspension",
		map[string]any{"suspended": suspended})
}

func (e *env) suspended(userID id.ID) bool {
	e.t.Helper()
	return e.count("SELECT COUNT(*) FROM users WHERE id = $1 AND suspended_at IS NOT NULL", userID) == 1
}

// joined is a person with a membership of role in the workspace and the membership id.
func (e *env) joined(email, workspace, role string) (client, string) {
	e.t.Helper()
	person := e.person(email)
	membershipID := id.New()
	e.exec("INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, 0, 1, 1)", membershipID, workspace, person.userID, role)
	return person, membershipID.String()
}

func TestOnlyOwnersAndAdminsSuspendAndNeverTheOwnerThemselvesOrAnotherWorkspace(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		e := newEnv(t, database)
		admin, adminMembership := e.joined("admin@example.com", e.workspace, "admin")
		otherAdmin, otherAdminMembership := e.joined("admin2@example.com", e.workspace, "admin")
		member, _ := e.joined("member@example.com", e.workspace, "member")
		target, targetMembership := e.joined("target@example.com", e.workspace, "member")
		stranger := e.person("other-owner@example.com")
		second := stranger.do("POST", "/api/v1/workspaces", map[string]any{"name": "Second"})
		if second.status != http.StatusCreated {
			t.Fatalf("second workspace: %d %s", second.status, second.raw)
		}
		secondID := second.obj(t)["id"].(string)
		outsider, outsiderMembership := e.joined("outsider@example.com", secondID, "member")
		owner := e.ownerMembership()
		for name, r := range map[string]response{
			"member":        e.suspend(member, e.workspace, targetMembership, true),
			"admin → owner": e.suspend(admin, e.workspace, owner, true),
			"owner → self":  e.suspend(e.owner, e.workspace, owner, true),
			"admin → self":  e.suspend(admin, e.workspace, adminMembership, true),
			"admin → admin": e.suspend(admin, e.workspace, otherAdminMembership, true),
		} {
			if r.status != http.StatusForbidden {
				t.Errorf("%s: %d %s", name, r.status, r.raw)
			}
		}
		// IDOR: another workspace's membership is not found through this workspace.
		if r := e.suspend(admin, e.workspace, outsiderMembership, true); r.status != http.StatusNotFound {
			t.Errorf("other workspace's membership: %d", r.status)
		}
		if r := e.suspend(admin, secondID, outsiderMembership, true); r.status == http.StatusNoContent {
			t.Error("an admin of another workspace suspended")
		}
		for _, person := range []client{e.owner, admin, otherAdmin, target, outsider} {
			if e.suspended(person.userID) {
				t.Errorf("suspended: %s", person.userID)
			}
		}
		if n := e.count("SELECT COUNT(*) FROM audit_events WHERE action = 'membership.suspension_denied' "+
			"AND actor_id = $1 AND outcome = 'failure'", admin.userID); n != 3 {
			t.Errorf("denied audit rows of the admin: %d", n)
		}
		// The owner may suspend an admin; an admin may suspend a member.
		if r := e.suspend(e.owner, e.workspace, otherAdminMembership, true); r.status != http.StatusNoContent {
			t.Fatalf("owner → admin: %d %s", r.status, r.raw)
		}
		if r := e.suspend(admin, e.workspace, targetMembership, true); r.status != http.StatusNoContent {
			t.Fatalf("admin → member: %d %s", r.status, r.raw)
		}
		if !e.suspended(otherAdmin.userID) || !e.suspended(target.userID) {
			t.Fatal("not suspended")
		}
		// Someone who is also in another workspace is not locked out by this one.
		shared, sharedMembership := e.joined("shared@example.com", e.workspace, "member")
		e.exec("INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, updated_at) "+
			"VALUES ($1, $2, $3, 'member', 0, 1, 1)", id.New(), secondID, shared.userID)
		if r := e.suspend(e.owner, e.workspace, sharedMembership, true); r.status != http.StatusConflict ||
			code(t, r) != "member_elsewhere" {
			t.Errorf("member elsewhere: %d %s", r.status, r.raw)
		}
		// Removing a member lifts this workspace's suspension.
		version := e.count("SELECT version FROM memberships WHERE id = $1", targetMembership)
		removed := e.owner.do("DELETE", e.base+"/members/"+targetMembership+"?expected_version="+
			strconv.FormatInt(version, 10), nil)
		if removed.status != http.StatusNoContent && removed.status != http.StatusOK {
			t.Fatalf("remove: %d %s", removed.status, removed.raw)
		}
		if e.suspended(target.userID) {
			t.Error("removal kept this workspace's suspension")
		}
	})
}

// png is a PNG signature padded to size bytes, its last byte n (so two logos differ).
func png(n byte, size int) []byte {
	image := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, size-8)...)
	image[size-1] = n
	return image
}

func (e *env) uploadLogo(actor client, image []byte) response {
	e.t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, _ := writer.CreateFormFile("file", "logo.png")
	part.Write(image)
	writer.Close()
	request := httptest.NewRequest("PUT", e.base+"/logo", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+actor.token)
	recorder := httptest.NewRecorder()
	e.router.ServeHTTP(recorder, request)
	return response{status: recorder.Code, header: recorder.Header(), raw: recorder.Body.Bytes()}
}

func TestOnlyOwnersAndAdminsSetOrRemoveTheLogoAndEveryMemberSeesIt(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		e := newEnv(t, database)
		member, _ := e.joined("member@example.com", e.workspace, "member")
		guest, _ := e.joined("guest@example.com", e.workspace, "guest")
		admin, _ := e.joined("admin@example.com", e.workspace, "admin")
		for _, person := range []client{member, guest} {
			if r := e.uploadLogo(person, png(1, 64)); r.status != http.StatusForbidden ||
				code(t, r) != "workspace_action_forbidden" {
				t.Errorf("upload: %d %s", r.status, r.raw)
			}
			if r := person.do("DELETE", e.base+"/logo", nil); r.status != http.StatusForbidden {
				t.Errorf("remove: %d", r.status)
			}
		}
		set := e.uploadLogo(admin, png(1, 64))
		if set.status != http.StatusOK {
			t.Fatalf("admin upload: %d %s", set.status, set.raw)
		}
		if url, _ := set.obj(t)["logo_url"].(string); len(url) < len(e.base+"/logo?v=") || url[:len(e.base+"/logo?v=")] != e.base+"/logo?v=" {
			t.Errorf("logo_url: %v", set.obj(t)["logo_url"])
		}
		for _, person := range []client{e.owner, member, guest} {
			if r := person.do("GET", e.base+"/logo", nil); r.status != http.StatusOK || !bytes.Equal(r.raw, png(1, 64)) {
				t.Errorf("read: %d", r.status)
			}
		}
		if r := e.uploadLogo(e.owner, png(2, 80)); r.status != http.StatusOK {
			t.Fatalf("replace: %d %s", r.status, r.raw)
		}
		if r := member.do("GET", e.base+"/logo", nil); !bytes.Equal(r.raw, png(2, 80)) {
			t.Error("member reads the old logo")
		}
		if n := e.count("SELECT COUNT(*) FROM workspace_logos WHERE workspace_id = $1", e.workspace); n != 1 {
			t.Errorf("logo rows: %d", n)
		}
		// A member of another workspace cannot read, replace or remove it.
		stranger := e.person("stranger@example.com")
		if r := stranger.do("GET", e.base+"/logo", nil); r.status != http.StatusNotFound {
			t.Errorf("stranger read: %d", r.status)
		}
		if r := e.uploadLogo(stranger, png(3, 64)); r.status == http.StatusOK {
			t.Error("stranger replaced the logo")
		}
		if r := stranger.do("DELETE", e.base+"/logo", nil); r.status == http.StatusOK {
			t.Error("stranger removed the logo")
		}
		if r := e.owner.do("DELETE", e.base+"/logo", nil); r.status != http.StatusOK || r.obj(t)["logo_url"] != nil {
			t.Errorf("owner remove: %d %s", r.status, r.raw)
		}
	})
}
