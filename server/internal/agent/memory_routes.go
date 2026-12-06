package agent

// /api/v1/workspaces/{workspace_id}/agent-memory/{team|private}/…: the agent's memory for the web app and for the
// sidecar (the driver's agent session, through the scope layer) (Rust agent/memory_routes.rs). People pick an
// agent's memory with ?agent=<its bot user id> (absent: the default agent); an agent session always gets its own
// agent's, and naming another one is refused. Not in the OpenAPI contract.

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		const base = "/api/v1/workspaces/{workspace_id}/agent-memory/{scope}"
		r.HandleUndocumented("GET "+base, s.memoryListRoute)
		r.HandleUndocumented("POST "+base, s.memoryNoteRoute)
		r.HandleUndocumented("GET "+base+"/wake", s.memoryWakeRoute)
		r.HandleUndocumented("POST "+base+"/summaries", s.memorySummarizeRoute)
		r.HandleUndocumented("GET "+base+"/summaries/{block}", s.memoryZoomRoute)
		r.HandleUndocumented("DELETE "+base+"/summaries/{block}", s.memoryForgetRoute)
		r.HandleUndocumented("DELETE "+base+"/memories/{position}", s.memoryDeleteRoute)
	})
}

func parseU64(text string) (uint64, error) { return strconv.ParseUint(text, 10, 64) }

func u64Text(value uint64) string { return strconv.FormatUint(value, 10) }

// memoryFailure is the problem of a memory error.
func memoryFailure(err error) error {
	var invalidErr errInvalid
	switch {
	case errors.Is(err, errMemoryNotFound):
		return notFound()
	case errors.Is(err, errMemoryForbidden):
		return apiError(http.StatusForbidden, "forbidden", "You cannot delete from this memory.")
	case errors.As(err, &invalidErr):
		return invalid(string(invalidErr))
	case errors.Is(err, errMemoryFull):
		return apiError(http.StatusConflict, "agent_memory_full", "This memory is full. Delete old memories first.")
	}
	return unavailable(err)
}

// queryValue is a query parameter (the last one of a name); Rust's queries ignore unknown parameters.
func queryValue(c *httpx.Ctx, name string) (string, bool) {
	values, ok := httpx.ParseQuery(c.R.URL.RawQuery)[name]
	if !ok || len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true
}

func badQuery() error {
	return httpx.NewError(http.StatusBadRequest, "invalid_query", "Invalid query", "The query is not valid.")
}

// memoryContext is the caller, the place (workspace and agent) and the scope (private or team).
func (s *Service) memoryContext(c *httpx.Ctx) (id.ID, memoryPlace, bool, error) {
	session, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, memoryPlace{}, false, err
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return id.ID{}, memoryPlace{}, false, err
	}
	var private bool
	switch c.Path("scope") {
	case "team":
	case "private":
		private = true
	default:
		return id.ID{}, memoryPlace{}, false, notFound()
	}
	agent, err := s.memoryAgent(c, workspaceID)
	if err != nil {
		return id.ID{}, memoryPlace{}, false, err
	}
	return session.User.ID, memoryPlace{workspaceID: workspaceID, agent: agent}, private, nil
}

// memoryAgent is the agent whose memory this is: nil for the default agent. An agent session gets its own agent and
// nothing else; a person gets the agent they name, when it is one of the workspace's.
func (s *Service) memoryAgent(c *httpx.Ctx, workspaceID id.ID) (*id.ID, error) {
	ctx := c.Context()
	asked, askedSet := queryValue(c, "agent")
	var named *id.ID
	if askedSet && asked != "" && asked != "default" {
		agent, err := id.Parse(asked)
		if err != nil {
			return nil, notFound()
		}
		donna, err := BotUserID(ctx, s.db.Pool())
		if err != nil {
			return nil, unavailable(err)
		}
		if donna == nil || *donna != agent {
			named = &agent
		}
	}
	if session := agentctx.Of(ctx); session != nil {
		var own *id.ID
		if parsed, err := id.Parse(session.AgentUserID); err == nil {
			own = &parsed
		}
		if askedSet && !sameID(named, own) {
			return nil, apiError(http.StatusForbidden, "agent_memory_other_agent",
				"An agent reads and writes only its own memory.")
		}
		return own, nil
	}
	if named != nil {
		var found string
		err := s.db.Pool().QueryRowContext(ctx, "SELECT id FROM agent_profiles WHERE workspace_id = $1 AND user_id = $2",
			workspaceID, *named).Scan(&found)
		if isNoRows(err) {
			return nil, notFound()
		}
		if err != nil {
			return nil, unavailable(err)
		}
	}
	return named, nil
}

func sameID(a, b *id.ID) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func (s *Service) memoryListRoute(c *httpx.Ctx) error {
	userID, place, private, err := s.memoryContext(c)
	if err != nil {
		return err
	}
	query, _ := queryValue(c, "query")
	var before *uint64
	if text, ok := queryValue(c, "before"); ok {
		value, err := parseU64(text)
		if err != nil {
			return badQuery()
		}
		before = &value
	}
	limit := uint64(50)
	if text, ok := queryValue(c, "limit"); ok {
		if limit, err = parseU64(text); err != nil {
			return badQuery()
		}
	}
	page, err := s.memoryList(c.Context(), place, userID, private, query, before, limit)
	if err != nil {
		return memoryFailure(err)
	}
	return c.OK(page)
}

type noteBody struct {
	Body   string       `json:"body"`
	Source MemorySource `json:"source" default:""`
}

func (s *Service) memoryNoteRoute(c *httpx.Ctx) error {
	var body noteBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, place, private, err := s.memoryContext(c)
	if err != nil {
		return err
	}
	noted, err := s.memoryNote(c.Context(), place, userID, private, body.Body, body.Source)
	if err != nil {
		return memoryFailure(err)
	}
	return c.OK(noted)
}

type summaryBody struct {
	Block string `json:"block"`
	Claim string `json:"claim"`
	Body  string `json:"body"`
}

func (s *Service) memorySummarizeRoute(c *httpx.Ctx) error {
	var body summaryBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, place, private, err := s.memoryContext(c)
	if err != nil {
		return err
	}
	b, ok := parseBlock(body.Block)
	if !ok {
		return invalid("Name the block as it was given, for example 4-7.")
	}
	summarized, err := s.memorySummarize(c.Context(), place, userID, private, b, body.Claim, body.Body)
	if err != nil {
		return memoryFailure(err)
	}
	return c.OK(summarized)
}

func (s *Service) memoryWakeRoute(c *httpx.Ctx) error {
	userID, place, private, err := s.memoryContext(c)
	if err != nil {
		return err
	}
	bytes := uint64(8_000)
	if text, ok := queryValue(c, "bytes"); ok {
		if bytes, err = parseU64(text); err != nil {
			return badQuery()
		}
	}
	wake, err := s.memoryWake(c.Context(), place, userID, private, bytes)
	if err != nil {
		return memoryFailure(err)
	}
	return c.OK(wake)
}

func (s *Service) memoryZoomRoute(c *httpx.Ctx) error {
	userID, place, private, err := s.memoryContext(c)
	if err != nil {
		return err
	}
	b, ok := parseBlock(c.Path("block"))
	if !ok {
		return notFound()
	}
	lines, err := s.memoryZoom(c.Context(), place, userID, private, b)
	if err != nil {
		return memoryFailure(err)
	}
	return c.OK(map[string]any{"lines": lines})
}

func (s *Service) memoryForgetRoute(c *httpx.Ctx) error {
	userID, place, private, err := s.memoryContext(c)
	if err != nil {
		return err
	}
	b, ok := parseBlock(c.Path("block"))
	if !ok {
		return notFound()
	}
	if err := s.memoryForget(c.Context(), place, userID, private, b); err != nil {
		return memoryFailure(err)
	}
	return c.NoContent()
}

func (s *Service) memoryDeleteRoute(c *httpx.Ctx) error {
	position, err := parseU64(c.Path("position"))
	if err != nil {
		return badQuery()
	}
	userID, place, private, err := s.memoryContext(c)
	if err != nil {
		return err
	}
	if err := s.memoryDelete(c.Context(), place, userID, private, position); err != nil {
		return memoryFailure(err)
	}
	return c.NoContent()
}
