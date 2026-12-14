package apps

// Apps as bookmarks (docs/apps.md). An app (owners and admins set it up, roles decide who sees it) and each person's
// own bookmarks in a workspace open in the same ways:
//   - the Orbit desktop app (0.1.14+) opens them in its browser panel, with the panel's own sign-ins;
//   - a web browser shows them in Orbit's frame when the site allows framing (X-Frame-Options, CSP
//     frame-ancestors), else in a new tab with a note.
//
// Whether a site allows framing is checked once by the server, in the background (a public address only, like link
// previews), and kept with the app or bookmark until its address changes: `frame` is "allowed", "blocked" or
// "unknown" (not checked yet, or the site did not answer: the frame is tried).
//
// "Sign in with Orbit" in the desktop's browser panel: the panel has no Orbit session, so when an app's sign-in goes
// to /oauth/authorize, the desktop app asks the Orbit page to call POST /api/v1/apps/sign-in with that address: the
// same authorization as /oauth/authorize (no consent page there either) with the page's own session, and the panel
// goes on to the app's registered redirect URI with the code.

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	maxBookmarks = 50
	bookmarkIcon = "link"
	// Frame states of an app or bookmark.
	frameAllowed = "allowed"
	frameBlocked = "blocked"
	frameUnknown = "unknown"
)

// framing is the server's checks in progress, so one site is fetched once at a time.
var framing sync.Map

// FrameAllowed: may a page of orbitOrigin show a page with these response headers in a frame? CSP frame-ancestors
// wins over X-Frame-Options (CSP Level 2); every policy must allow it.
func FrameAllowed(header http.Header, orbitOrigin string) bool {
	orbit, err := parseWebURL(orbitOrigin)
	if err != nil {
		return false
	}
	ancestors := false
	for _, value := range header.Values("Content-Security-Policy") {
		for _, policy := range strings.Split(value, ",") {
			for _, directive := range strings.Split(policy, ";") {
				fields := strings.Fields(strings.ToLower(directive))
				if len(fields) == 0 || fields[0] != "frame-ancestors" {
					continue
				}
				ancestors = true
				if !sourceAllows(fields[1:], orbit) {
					return false
				}
			}
		}
	}
	if ancestors {
		return true
	}
	for _, value := range header.Values("X-Frame-Options") {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "deny", "sameorigin":
			return false
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "allow-from") {
			// Obsolete: browsers that know it allow only the named origin; the others ignore the header.
			return strings.Contains(strings.ToLower(value), orbit.origin())
		}
	}
	return true
}

// sourceAllows: a frame-ancestors source list includes orbit.
func sourceAllows(sources []string, orbit *webURL) bool {
	for _, source := range sources {
		source = strings.Trim(source, "'")
		switch {
		case source == "none" || source == "self":
			continue
		case source == "*":
			return true
		// a scheme source; "http:" also matches https (CSP3 upgrade)
		case source == orbit.scheme+":" || source == "http:" && orbit.scheme == "https":
			return true
		}
		scheme, host, found := strings.Cut(source, "://")
		if !found {
			host, scheme = source, ""
		}
		if scheme != "" && scheme != orbit.scheme {
			continue
		}
		host, _, _ = strings.Cut(host, "/")
		name, port, hasPort := strings.Cut(host, ":")
		if hasPort && port != "*" && port != orbit.portText() {
			continue
		}
		if name == orbit.host || strings.HasPrefix(name, "*.") && strings.HasSuffix(orbit.host, name[1:]) {
			return true
		}
	}
	return false
}

// portText is the port of an origin as written in a source: the default port of its scheme when it has none.
func (u *webURL) portText() string {
	if u.port != "" {
		return u.port
	}
	if u.scheme == "http" {
		return "80"
	}
	return "443"
}

// checkFraming fetches address and tells whether Orbit may frame it; nil when the site did not answer.
func (s *State) checkFraming(ctx context.Context, address string) *bool {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	dial := dialer.DialContext
	if !s.allowHTTP {
		// Only public addresses, as for link previews: never this server's own network.
		dial = files.PublicDialer(dialer)
	}
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: dial, TLSHandshakeTimeout: 5 * time.Second},
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 5 || request.URL.Scheme != "https" && !(s.allowHTTP && request.URL.Scheme == "http") {
				return errors.New("redirect refused")
			}
			return nil
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil
	}
	request.Header.Set("User-Agent", "Orbit (frame check)")
	response, err := client.Do(request)
	if err != nil {
		return nil
	}
	_ = response.Body.Close()
	allowed := FrameAllowed(response.Header, s.origin)
	return &allowed
}

// frameLater checks an app's or bookmark's site in the background, once at a time, and saves the answer while the
// address is still the same.
func (s *State) frameLater(table, rowID, address string) {
	key := table + ":" + rowID
	if _, busy := framing.LoadOrStore(key, true); busy {
		return
	}
	go func() {
		defer framing.Delete(key)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		allowed := s.frameCheck(ctx, address)
		var flag any
		if allowed != nil {
			flag = boolFlag(*allowed)
		}
		// One statement on the row it checked: no other row depends on it.
		if _, err := s.db.Pool().ExecContext(ctx, "UPDATE "+table+" SET frame_allowed = $1, frame_checked_at = $2 "+
			"WHERE id = $3 AND url = $4", flag, int64(timestamp.Now()), rowID, address); err != nil {
			unavailable(err)
		}
	}()
}

func boolFlag(on bool) int64 {
	if on {
		return 1
	}
	return 0
}

// frameState reads the remembered check; checked is false before the first check ended.
func frameState(allowed, checked sql.NullInt64) string {
	_ = checked
	switch {
	case !allowed.Valid:
		return frameUnknown
	case allowed.Int64 == 1:
		return frameAllowed
	}
	return frameBlocked
}

// frames is the framing state of a workspace's apps, by slug; apps not checked yet are checked now in the background.
func (s *State) frames(ctx context.Context, workspaceID id.ID) (map[string]string, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT id, slug, url, frame_allowed, frame_checked_at FROM workspace_apps "+
		"WHERE workspace_id = $1", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := map[string]string{}
	for rows.Next() {
		var appID, slug, address string
		var allowed, checked sql.NullInt64
		if err := rows.Scan(&appID, &slug, &address, &allowed, &checked); err != nil {
			return nil, err
		}
		states[slug] = frameState(allowed, checked)
		if !checked.Valid {
			s.frameLater("workspace_apps", appID, address)
		}
	}
	return states, rows.Err()
}

// ---- each person's own bookmarks

type bookmarkView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Icon  string `json:"icon"`
	URL   string `json:"url"`
	Frame string `json:"frame"`
}

func (s *State) bookmarks(c *httpx.Ctx) error {
	actor, workspaceID, err := s.member(c)
	if err != nil {
		return err
	}
	rows, err := s.db.Pool().QueryContext(c.Context(), "SELECT id, name, icon, url, frame_allowed, frame_checked_at "+
		"FROM personal_bookmarks WHERE workspace_id = $1 AND user_id = $2 ORDER BY created_at, id", workspaceID, actor.UserID)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	items := []bookmarkView{}
	for rows.Next() {
		var item bookmarkView
		var allowed, checked sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &item.Icon, &item.URL, &allowed, &checked); err != nil {
			return unavailable(err)
		}
		item.Frame = frameState(allowed, checked)
		if !checked.Valid {
			s.frameLater("personal_bookmarks", item.ID, item.URL)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"items": items})
}

func (s *State) addBookmark(c *httpx.Ctx) error {
	actor, workspaceID, err := s.member(c)
	if err != nil {
		return err
	}
	var in struct {
		Name string  `json:"name"`
		URL  string  `json:"url"`
		Icon *string `json:"icon"`
	}
	if err := c.DecodeJSON(&in); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return invalid("Give the bookmark a name of at most 80 characters.")
	}
	address, detail := checkAppURL(in.URL, s.origin, s.allowHTTP)
	if detail != "" {
		return invalid(strings.Replace(detail, "An app", "A bookmark", 1))
	}
	icon := bookmarkIcon
	if in.Icon != nil {
		if !containsString(icons, *in.Icon) {
			return invalid("Pick one of the icons.")
		}
		icon = *in.Icon
	}
	ctx := c.Context()
	item := bookmarkView{ID: id.New().String(), Name: name, Icon: icon, URL: address.String(), Frame: frameUnknown}
	full := false
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM personal_bookmarks WHERE workspace_id = $1 AND user_id = $2",
			workspaceID, actor.UserID).Scan(&count); err != nil {
			return err
		}
		if count >= maxBookmarks {
			full = true
			return nil
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO personal_bookmarks (id, workspace_id, user_id, name, icon, url, created_at) "+
			"VALUES ($1, $2, $3, $4, $5, $6, $7)", item.ID, workspaceID, actor.UserID, item.Name, item.Icon, item.URL,
			int64(timestamp.Now())); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	if full {
		return invalid("You have 50 bookmarks in this workspace: remove one first.")
	}
	s.frameLater("personal_bookmarks", item.ID, item.URL)
	return c.Created(item)
}

func (s *State) removeBookmark(c *httpx.Ctx) error {
	actor, workspaceID, err := s.member(c)
	if err != nil {
		return err
	}
	// One statement on the person's own row (someone else's id deletes nothing and answers 404).
	result, err := s.db.Pool().ExecContext(c.Context(), "DELETE FROM personal_bookmarks WHERE id = $1 AND workspace_id = $2 "+
		"AND user_id = $3", c.Path("bookmark_id"), workspaceID, actor.UserID)
	if err != nil {
		return unavailable(err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return notFound()
	}
	return c.NoContent()
}

// bookmarkFrame is the wrapper document of a person's own bookmark (as /apps/{slug}/frame, without sign-in).
func (s *State) bookmarkFrame(c *httpx.Ctx) error {
	actor, workspaceID, err := s.member(c)
	if err != nil {
		return err
	}
	var name, address string
	err = s.db.Pool().QueryRowContext(c.Context(), "SELECT name, url FROM personal_bookmarks WHERE id = $1 AND workspace_id = $2 "+
		"AND user_id = $3", c.Path("bookmark_id"), workspaceID, actor.UserID).Scan(&name, &address)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	return s.writeFrame(c, name, address, nil, false)
}

// ---- "Sign in with Orbit" from the desktop's browser panel

// signInHandOff runs /oauth/authorize for an app client with the caller's own session and answers where the panel
// goes next: the app's redirect URI with a code (or with an OAuth error). The caller is the Orbit page itself.
func (s *State) signInHandOff(c *httpx.Ctx) error {
	sess, err := s.auth.Require(c)
	if err != nil {
		return err
	}
	var agent bool
	if err := s.db.Pool().QueryRowContext(c.Context(), "SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE session_id = $1)",
		sess.ID).Scan(&agent); err != nil {
		return unavailable(err)
	}
	if agent {
		return problem(http.StatusForbidden, "agent_scope", "The agent cannot use this route.")
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := c.DecodeJSON(&in); err != nil {
		return err
	}
	query, ok := s.authorizeQuery(in.URL)
	if !ok || !strings.HasPrefix(deref(formParam(query, "client_id")), ClientPrefix) {
		return invalid("Not a sign-in of an Orbit app.")
	}
	// The same code path as /oauth/authorize, as a top-level request of this session.
	request := c.R.Clone(c.Context())
	request.Header.Del("Sec-Fetch-Dest")
	recorder := httptest.NewRecorder()
	if err := s.Authorize(&httpx.Ctx{W: recorder, R: request, Info: c.Info}, query); err != nil {
		return err
	}
	location := recorder.Header().Get("Location")
	if recorder.Code != http.StatusSeeOther || location == "" || strings.HasPrefix(location, s.origin+"/") ||
		s.appOrigin != "" && strings.HasPrefix(location, s.appOrigin+"/") {
		return problem(http.StatusConflict, "sign_in_failed", "The app's sign-in did not go through.")
	}
	return c.OK(map[string]any{"location": location})
}

// authorizeQuery is the query of an /oauth/authorize address on this server (its public or its app origin).
func (s *State) authorizeQuery(address string) (string, bool) {
	for _, origin := range []string{s.origin, s.appOrigin} {
		if origin == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(address, origin+"/oauth/authorize?"); ok && len(rest) <= 8192 {
			return rest, true
		}
	}
	return "", false
}
