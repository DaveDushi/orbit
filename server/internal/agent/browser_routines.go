package agent

// A routine's browser access (desktop 0.1.21, docs/agent-browser.md): the routine's creator lets its runs use their
// Orbit desktop browser without a question, read-only, on a list of sites. The grant is one row per routine
// (agent_routine_browser_grants) that only the creator reads, writes and removes: the browser is theirs, and a
// routine runs as its creator. A routine run's browser call carries {routine: {name, sites}} to the desktop when the
// run is the routine's, its driver is the grant's person and the tool is a read-only one; the desktop still checks
// the site, refuses typing, and lets clicks through only on links, tabs and page controls. Anything else asks as
// usual. Without the driver's open desktop the call says "desktop offline" so the run skips its browser part.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// routineBrowserTools are the steps a routine's grant covers: reading, waiting, tabs, and clicks the desktop lets
// through only on links, tabs and page controls. No typing, no uploads, no JavaScript.
var routineBrowserTools = []string{"browser_open", "browser_navigate", "browser_snapshot", "browser_extract",
	"browser_extract_table", "browser_network_requests", "browser_network_response", "browser_wait_for", "browser_tabs",
	"browser_scroll", "browser_screenshot", "browser_back", "browser_close", "browser_click", "browser_hover",
	"browser_console", "browser_inspect", "browser_performance"}

// maxGrantSites is the most sites one routine's grant names.
const maxGrantSites = 20

// browserDesktopOffline is the answer of a routine run's browser call without the driver's desktop.
const browserDesktopOffline = "desktop offline: the driver's Orbit desktop app is closed (or it is older than 0.1.23 " +
	"and its agent access is off). Do not retry: report \"desktop offline\" for the browser part of this routine " +
	"and do the rest without the browser."

type routineGrant struct {
	RoutineID string
	Name      string
	Sites     []string
}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		path := "/api/v1/workspaces/{workspace_id}/agent-browser/routines/{routine_id}/grant"
		r.HandleUndocumented("GET "+path, s.routineGrantRoute)
		r.HandleUndocumented("PUT "+path, s.saveRoutineGrant)
		r.HandleUndocumented("DELETE "+path, s.deleteRoutineGrant)
	})
}

// runRoutine is the routine of a run (its input) in this conversation, when the driver is its creator; nil otherwise.
func (s *Service) runRoutine(ctx context.Context, driver *Driver, conversation, runID string) (*routineGrant, bool, error) {
	if runID == "" {
		return nil, false, nil
	}
	var routineID, name string
	var sites sql.NullString
	// A follow-up set in one of the routine's runs (agent_followups.routine_id) runs with its access too.
	err := s.db.Pool().QueryRowContext(ctx, "SELECT r.id, r.name, g.sites FROM agent_inputs i "+
		"LEFT JOIN agent_wake_runs w ON w.id = i.message_id LEFT JOIN agent_followups f ON f.id = w.followup_id "+
		"AND f.user_id = $4 JOIN agent_routines r ON r.id = COALESCE(i.routine_id, f.routine_id) "+
		"LEFT JOIN agent_routine_browser_grants g ON g.routine_id = r.id AND g.user_id = $4 "+
		"WHERE i.message_id = $1 AND i.workspace_id = $2 AND i.conversation_id = $3 AND r.creator_id = $4",
		runID, driver.WorkspaceID, conversation, driver.UserID).Scan(&routineID, &name, &sites)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	grant := &routineGrant{RoutineID: routineID, Name: name}
	if !sites.Valid || json.Unmarshal([]byte(sites.String), &grant.Sites) != nil {
		return grant, false, nil
	}
	return grant, true, nil
}

// grantRoutine is the caller's own routine of the path's workspace; a routine of someone else is not found.
func (s *Service) grantRoutine(c *httpx.Ctx) (id.ID, id.ID, id.ID, string, error) {
	user, err := s.person(c)
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, "", err
	}
	workspace, err1 := id.Parse(c.Path("workspace_id"))
	routine, err2 := id.Parse(c.Path("routine_id"))
	if err1 != nil || err2 != nil {
		return id.ID{}, id.ID{}, id.ID{}, "", notFound()
	}
	var name string
	err = s.db.Pool().QueryRowContext(c.Context(), "SELECT name FROM agent_routines WHERE id = $1 AND workspace_id = $2 "+
		"AND creator_id = $3", routine, workspace, user).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, id.ID{}, id.ID{}, "", notFound()
	}
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, "", unavailable(err)
	}
	return user, workspace, routine, name, nil
}

func (s *Service) routineGrantRoute(c *httpx.Ctx) error {
	user, _, routine, _, err := s.grantRoutine(c)
	if err != nil {
		return err
	}
	var sites string
	var created int64
	err = s.db.Pool().QueryRowContext(c.Context(), "SELECT sites, created_at FROM agent_routine_browser_grants "+
		"WHERE routine_id = $1 AND user_id = $2", routine, user).Scan(&sites, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return c.OK(map[string]any{"grant": nil})
	}
	if err != nil {
		return unavailable(err)
	}
	list := []string{}
	_ = json.Unmarshal([]byte(sites), &list)
	return c.OK(map[string]any{"grant": map[string]any{"sites": list, "created_at": created}})
}

func (s *Service) saveRoutineGrant(c *httpx.Ctx) error {
	user, workspace, routine, name, err := s.grantRoutine(c)
	if err != nil {
		return err
	}
	var body struct {
		Sites []string `json:"sites"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	sites, problem := grantSites(body.Sites, s.publicOrigin)
	if problem != "" {
		return apiError(http.StatusUnprocessableEntity, "invalid_sites", problem)
	}
	encoded, _ := json.Marshal(sites)
	// one atomic upsert of the caller's own routine's row
	if _, err := s.db.Pool().ExecContext(c.Context(), "INSERT INTO agent_routine_browser_grants (routine_id, workspace_id, "+
		"user_id, sites, created_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (routine_id) DO UPDATE SET "+
		"user_id = excluded.user_id, sites = excluded.sites, created_at = excluded.created_at",
		routine, workspace, user, string(encoded), timestamp.Now()); err != nil {
		return unavailable(err)
	}
	s.auditGrant(c.Context(), workspace, user, routine, name, "agent_browser.routine_grant", sites)
	return c.OK(map[string]any{"grant": map[string]any{"sites": sites}})
}

func (s *Service) deleteRoutineGrant(c *httpx.Ctx) error {
	user, workspace, routine, name, err := s.grantRoutine(c)
	if err != nil {
		return err
	}
	if _, err := s.db.Pool().ExecContext(c.Context(), "DELETE FROM agent_routine_browser_grants WHERE routine_id = $1",
		routine); err != nil {
		return unavailable(err)
	}
	s.auditGrant(c.Context(), workspace, user, routine, name, "agent_browser.routine_revoke", nil)
	return c.NoContent()
}

// grantSites are the sites of a grant: hosts as BrowserSite makes them, without duplicates, never Orbit's own.
func grantSites(raw []string, orbitOrigin string) ([]string, string) {
	sites := []string{}
	orbit := BrowserSite(orbitOrigin)
	for _, entry := range raw {
		entry = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(entry), "https://"), "http://"))
		if entry == "" {
			continue
		}
		site := BrowserSite("https://" + entry)
		if site == "" || len(site) > 253 || strings.ContainsAny(site, " /") {
			return nil, "Give sites such as sellercentral.amazon.com, one per line."
		}
		if orbit != "" && (site == orbit || strings.HasSuffix(site, "."+orbit)) {
			return nil, "Orbit itself is never a browser site."
		}
		if !slices.Contains(sites, site) {
			sites = append(sites, site)
		}
	}
	if len(sites) == 0 || len(sites) > maxGrantSites {
		return nil, "Give 1 to 20 sites."
	}
	return sites, ""
}

func (s *Service) auditGrant(ctx context.Context, workspace, user, routine id.ID, name, action string, sites []string) {
	metadata := map[string]any{"routine_id": routine.String(), "routine": name}
	if sites != nil {
		metadata["sites"] = sites
	}
	err := func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspace.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, workspace, audit.Entry{ActorID: &user, Action: action, Outcome: audit.Success,
			ResourceType: "agent_routine", ResourceID: &routine, Metadata: metadata, Now: timestamp.Now()}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent browser grant audit", "error", err.Error())
	}
}
