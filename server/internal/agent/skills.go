package agent

// Agent Skills for the workspace's agents (Rust agent/skills.rs). Owners and admins add a skill from GitHub or
// skills.sh, a .zip, or write one in Settings → Agentic → Skills, and turn it on per agent (the default agent and each
// custom agent have their own list). The agent reads its skills through /agent-tools/skills…, only with an agent
// session, and only the skills turned on for its own agent. A skill is text: it gives no permission.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	// MaxSkills is the skills one workspace may have.
	MaxSkills = 100
	// DefaultSkillAgent is the default agent in agent_skill_agents.agent; a custom agent is its bot user id.
	DefaultSkillAgent = "default"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		base := "/api/v1/workspaces/{workspace_id}/agent-skills"
		tools := "/api/v1/workspaces/{workspace_id}/agent-tools/skills"
		r.HandleUndocumented("GET "+base, s.listSkills)
		r.HandleUndocumented("POST "+base, s.createSkill)
		r.HandleUndocumented("POST "+base+"/install", s.installSkill)
		r.HandleUndocumented("POST "+base+"/upload", s.uploadSkill)
		r.HandleUndocumented("GET "+base+"/{skill_id}", s.readSkill)
		r.HandleUndocumented("PATCH "+base+"/{skill_id}", s.updateSkill)
		r.HandleUndocumented("DELETE "+base+"/{skill_id}", s.deleteSkill)
		r.HandleUndocumented("GET "+tools, s.agentSkills)
		r.HandleUndocumented("GET "+tools+"/{name}", s.agentLoadSkill)
		r.HandleUndocumented("GET "+tools+"/{name}/files/{path...}", s.agentSkillFile)
	})
}

func skillInvalid(detail string) error {
	// Rust's problem(…).with_detail: the title is the status's reason phrase.
	return httpx.NewError(http.StatusUnprocessableEntity, "validation_failed", "Unprocessable Entity", detail)
}

func skillsForbidden() error {
	return apiError(http.StatusForbidden, "forbidden", "Only owners and admins can manage skills.")
}

// skillManager is the caller as an owner or admin of the workspace. Members and guests get 403, others 404.
func (s *Service) skillManager(c *httpx.Ctx) (id.ID, id.ID, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	if s.config == nil {
		return id.ID{}, id.ID{}, agentOff()
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	actor, err := access.ChatActor(c.Context(), s.db.Pool(), workspaceID, current.User.ID)
	if err != nil {
		return id.ID{}, id.ID{}, unavailable(err)
	}
	if actor == nil {
		return id.ID{}, id.ID{}, notFound()
	}
	if actor.Role == policy.Guest || !actor.Can(policy.AgentsManage) {
		return id.ID{}, id.ID{}, skillsForbidden()
	}
	return workspaceID, current.User.ID, nil
}

// sessionAgent is the workspace and the agent (default or a custom agent's bot user) of an agent session. People's
// sessions get 403: only the agent reads skills this way.
func (s *Service) sessionAgent(c *httpx.Ctx) (id.ID, string, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, "", err
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return id.ID{}, "", err
	}
	ctx := c.Context()
	var workspaceText string
	var agentUser sql.NullString
	err = s.db.Pool().QueryRowContext(ctx, "SELECT workspace_id, agent_user_id FROM agent_sessions WHERE session_id = $1",
		current.ID).Scan(&workspaceText, &agentUser)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, "", unavailable(err)
	}
	if err != nil || workspaceText != workspaceID.String() {
		return id.ID{}, "", apiError(http.StatusForbidden, "agent_session_required",
			"Only the team agent reads skills this way, in a run of its driver.")
	}
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, current.User.ID)
	if err != nil {
		return id.ID{}, "", unavailable(err)
	}
	if actor == nil {
		return id.ID{}, "", notFound()
	}
	if !agentUser.Valid {
		return workspaceID, DefaultSkillAgent, nil
	}
	// A deleted agent has no skills.
	user, err := id.Parse(agentUser.String)
	if err != nil {
		return id.ID{}, "", notFound()
	}
	live, err := liveAgent(ctx, s.db.Pool(), workspaceID, user)
	if err != nil {
		return id.ID{}, "", unavailable(err)
	}
	if live == nil {
		return id.ID{}, "", notFound()
	}
	return workspaceID, agentUser.String, nil
}

type skillFileView struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type skillView struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Source      string          `json:"source"`
	SourceURL   *string         `json:"source_url"`
	Agents      []string        `json:"agents"`
	Files       []skillFileView `json:"files"`
	HasScripts  bool            `json:"has_scripts"`
	SizeBytes   int64           `json:"size_bytes"`
	CreatedAt   int64           `json:"created_at"`
	UpdatedAt   int64           `json:"updated_at"`
	Body        *string         `json:"body,omitempty"`
}

type agentOption struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func skillViews(ctx context.Context, q db.Querier, workspaceID id.ID, only *id.ID) ([]skillView, error) {
	query := "SELECT id, name, description, body, source, source_url, created_at, updated_at FROM agent_skills " +
		"WHERE workspace_id = $1"
	args := []any{workspaceID}
	if only != nil {
		query += " AND id = $2"
		args = append(args, *only)
	}
	rows, err := q.QueryContext(ctx, query+" ORDER BY name", args...)
	if err != nil {
		return nil, err
	}
	views := []skillView{}
	var bodies []string
	for rows.Next() {
		var view skillView
		var body string
		var sourceURL sql.NullString
		if err := rows.Scan(&view.ID, &view.Name, &view.Description, &body, &view.Source, &sourceURL, &view.CreatedAt,
			&view.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		view.SourceURL = nullString(sourceURL)
		views = append(views, view)
		bodies = append(bodies, body)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for index := range views {
		view := &views[index]
		fileRows, err := q.QueryContext(ctx, "SELECT path, size_bytes FROM agent_skill_files WHERE skill_id = $1 ORDER BY path",
			view.ID)
		if err != nil {
			return nil, err
		}
		view.Files = []skillFileView{}
		size := int64(len(bodies[index]))
		for fileRows.Next() {
			var file skillFileView
			if err := fileRows.Scan(&file.Path, &file.Size); err != nil {
				fileRows.Close()
				return nil, err
			}
			view.HasScripts = view.HasScripts || strings.HasPrefix(file.Path, "scripts/")
			size += file.Size
			view.Files = append(view.Files, file)
		}
		fileRows.Close()
		view.SizeBytes = size
		if view.Agents, err = scanStrings(ctx, q, "SELECT agent FROM agent_skill_agents WHERE skill_id = $1 ORDER BY agent",
			view.ID); err != nil {
			return nil, err
		}
		if only != nil {
			body := bodies[index]
			view.Body = &body
		}
	}
	return views, nil
}

// agentOptions is the agents a skill can be turned on for: the default agent, then the live custom agents.
func agentOptions(ctx context.Context, q db.Querier, workspaceID id.ID) ([]agentOption, error) {
	name, err := botName(ctx, q)
	if err != nil {
		return nil, err
	}
	options := []agentOption{{Key: DefaultSkillAgent, Name: name}}
	rows, err := q.QueryContext(ctx, "SELECT p.user_id, u.display_name FROM agent_profiles p JOIN users u ON u.id = p.user_id "+
		"WHERE p.workspace_id = $1 AND p.deleted_at IS NULL ORDER BY lower(u.display_name), p.id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var option agentOption
		if err := rows.Scan(&option.Key, &option.Name); err != nil {
			return nil, err
		}
		options = append(options, option)
	}
	return options, rows.Err()
}

// sidecarSandbox: whether the sidecar has its media sandbox, where skill scripts run; nil when it is offline.
func (s *Service) sidecarSandbox(ctx context.Context) *bool {
	health := s.callSidecar(ctx, http.MethodGet, "/health", 10*time.Second)
	if health == nil {
		return nil
	}
	value, _ := health["sandbox"].(bool)
	return &value
}

func (s *Service) listSkills(c *httpx.Ctx) error {
	workspaceID, _, err := s.skillManager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	skills, err := skillViews(ctx, s.db.Pool(), workspaceID, nil)
	if err != nil {
		return unavailable(err)
	}
	agents, err := agentOptions(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"skills": skills, "agents": agents, "sandbox": s.sidecarSandbox(ctx),
		"max_skills": MaxSkills})
}

func (s *Service) readSkill(c *httpx.Ctx) error {
	workspaceID, _, err := s.skillManager(c)
	if err != nil {
		return err
	}
	skillID, err := pathID(c, "skill_id")
	if err != nil {
		return err
	}
	return s.oneSkill(c, workspaceID, skillID)
}

func (s *Service) oneSkill(c *httpx.Ctx, workspaceID, skillID id.ID) error {
	views, err := skillViews(c.Context(), s.db.Pool(), workspaceID, &skillID)
	if err != nil {
		return unavailable(err)
	}
	if len(views) == 0 {
		return notFound()
	}
	return c.OK(views[0])
}

// errSkillExists names a taken skill name; the other save errors are profiles'.
type errSkillExists string

func (e errSkillExists) Error() string { return string(e) }

var errSkillLimit = errors.New("skill limit")

func skillSaveFailure(err error) error {
	var exists errSkillExists
	var invalidErr errInvalid
	switch {
	case errors.As(err, &exists):
		return httpx.NewError(http.StatusConflict, "skill_exists", "Conflict",
			"A skill named "+string(exists)+" exists. Delete it first to add it again.")
	case errors.As(err, &invalidErr):
		return skillInvalid(string(invalidErr))
	case errors.Is(err, errSkillLimit):
		return apiError(http.StatusConflict, "limit_reached", "This workspace has 100 skills. Delete one first.")
	case errors.Is(err, errSaveNotFound):
		return notFound()
	case errors.Is(err, errSaveForbidden):
		return skillsForbidden()
	}
	return unavailable(err)
}

func skillNameUsed(ctx context.Context, q db.Querier, workspaceID id.ID, name string, except *id.ID) (bool, error) {
	exceptText := ""
	if except != nil {
		exceptText = except.String()
	}
	var used db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_skills WHERE workspace_id = $1 AND name = $2 "+
		"AND id <> $3)", workspaceID, name, exceptText).Scan(&used)
	return bool(used), err
}

// saveNewSkill stores a new skill, turned on for no agent yet.
func (s *Service) saveNewSkill(ctx context.Context, workspaceID, actor id.ID, p *SkillPackage, source string,
	sourceURL *string, request string) (id.ID, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return id.ID{}, err
	}
	defer tx.Rollback()
	if err := stillManager(ctx, tx, workspaceID, actor); err != nil {
		return id.ID{}, err
	}
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_skills WHERE workspace_id = $1", workspaceID).
		Scan(&count); err != nil {
		return id.ID{}, err
	}
	if count >= MaxSkills {
		return id.ID{}, errSkillLimit
	}
	if used, err := skillNameUsed(ctx, tx, workspaceID, p.Name, nil); err != nil || used {
		if err == nil {
			err = errSkillExists(p.Name)
		}
		return id.ID{}, err
	}
	skillID, now := id.New(), timestamp.Now()
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_skills (id, workspace_id, name, description, body, source, "+
		"source_url, created_by, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)", skillID,
		workspaceID, p.Name, p.Description, p.Body, source, sourceURL, actor, now); err != nil {
		return id.ID{}, err
	}
	for _, file := range p.Files {
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_skill_files (skill_id, path, content, size_bytes) "+
			"VALUES ($1, $2, $3, $4)", skillID, file.Path, file.Content, int64(len(file.Content))); err != nil {
			return id.ID{}, err
		}
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actor, Action: "agent_skill.create",
		Outcome: audit.Success, ResourceType: "agent_skill", ResourceID: &skillID, RequestID: request,
		Metadata: map[string]any{"name": p.Name, "source": source, "source_url": sourceURL, "files": len(p.Files)},
		Now:      now}); err != nil {
		return id.ID{}, err
	}
	return skillID, tx.Commit()
}

// createSkill is a skill written in Settings: name, description and body, no files.
func (s *Service) createSkill(c *httpx.Ctx) error {
	var input struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Body        string `json:"body"`
	}
	if err := c.DecodeJSON(&input); err != nil {
		return err
	}
	workspaceID, actor, err := s.skillManager(c)
	if err != nil {
		return err
	}
	p := &SkillPackage{}
	if p.Name, err = CheckedSkillName(input.Name); err == nil {
		if p.Description, err = CheckedSkillDescription(input.Description); err == nil {
			p.Body, err = CheckedSkillBody(input.Body)
		}
	}
	if err != nil {
		return skillInvalid(err.Error())
	}
	skillID, err := s.saveNewSkill(c.Context(), workspaceID, actor, p, "manual", nil, c.RequestID())
	if err != nil {
		return skillSaveFailure(err)
	}
	return s.oneSkill(c, workspaceID, skillID)
}

// installSkill installs a skill from public GitHub (a skills.sh entry names a GitHub repository).
func (s *Service) installSkill(c *httpx.Ctx) error {
	var input struct {
		Source string `json:"source"`
	}
	if err := c.DecodeJSON(&input); err != nil {
		return err
	}
	workspaceID, actor, err := s.skillManager(c)
	if err != nil {
		return err
	}
	source, err := ParseSkillSource(input.Source)
	if err != nil {
		return skillInvalid(err.Error())
	}
	ctx := c.Context()
	p, err := FetchSkill(ctx, s.outbound, s.skillSources, source)
	if err != nil {
		return httpx.NewError(http.StatusBadGateway, "skill_fetch_failed", "Bad Gateway", err.Error())
	}
	sourceURL := source.URL
	skillID, err := s.saveNewSkill(ctx, workspaceID, actor, p, source.Kind, &sourceURL, c.RequestID())
	if err != nil {
		return skillSaveFailure(err)
	}
	return s.oneSkill(c, workspaceID, skillID)
}

// uploadSkill adds a skill from an uploaded .zip (the multipart field file).
func (s *Service) uploadSkill(c *httpx.Ctx) error {
	boundary, ok := multipartBoundary(c)
	if !ok {
		return nil
	}
	workspaceID, actor, err := s.skillManager(c)
	if err != nil {
		return err
	}
	bad := apiError(http.StatusBadRequest, "invalid_multipart", `Send the .zip as the multipart field "file" (at most 4 MiB).`)
	reader := multipart.NewReader(http.MaxBytesReader(c.W, c.R.Body, MaxSkillZipBytes+64*1024), boundary)
	var zipped []byte
	found := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return bad
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return bad
		}
		if part.FormName() == "file" {
			zipped, found = data, true
		}
	}
	if !found {
		return bad
	}
	p, err := SkillFromZip(zipped)
	if err != nil {
		return skillInvalid(err.Error())
	}
	skillID, err := s.saveNewSkill(c.Context(), workspaceID, actor, p, "zip", nil, c.RequestID())
	if err != nil {
		return skillSaveFailure(err)
	}
	return s.oneSkill(c, workspaceID, skillID)
}

func (s *Service) updateSkill(c *httpx.Ctx) error {
	var input struct {
		Name        *string   `json:"name"`
		Description *string   `json:"description"`
		Body        *string   `json:"body"`
		Agents      *[]string `json:"agents"`
	}
	if err := c.DecodeJSON(&input); err != nil {
		return err
	}
	workspaceID, actor, err := s.skillManager(c)
	if err != nil {
		return err
	}
	skillID, err := pathID(c, "skill_id")
	if err != nil {
		return err
	}
	var name, description, body *string
	check := func(raw *string, checker func(string) (string, error)) (*string, error) {
		if raw == nil {
			return nil, nil
		}
		checked, err := checker(*raw)
		return &checked, err
	}
	if name, err = check(input.Name, CheckedSkillName); err == nil {
		if description, err = check(input.Description, CheckedSkillDescription); err == nil {
			body, err = check(input.Body, CheckedSkillBody)
		}
	}
	if err != nil {
		return skillInvalid(err.Error())
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor); err != nil {
			return err
		}
		var found string
		err = tx.QueryRowContext(ctx, "SELECT id FROM agent_skills WHERE id = $1 AND workspace_id = $2", skillID,
			workspaceID).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return errSaveNotFound
		}
		if err != nil {
			return err
		}
		now := timestamp.Now()
		if name != nil {
			if used, err := skillNameUsed(ctx, tx, workspaceID, *name, &skillID); err != nil || used {
				if err == nil {
					err = errSkillExists(*name)
				}
				return err
			}
		}
		for _, change := range []struct {
			column string
			value  *string
		}{{"name", name}, {"description", description}, {"body", body}} {
			if change.value != nil {
				if _, err := tx.ExecContext(ctx, "UPDATE agent_skills SET "+change.column+" = $1 WHERE id = $2",
					*change.value, skillID); err != nil {
					return err
				}
			}
		}
		if input.Agents != nil {
			options, err := agentOptions(ctx, tx, workspaceID)
			if err != nil {
				return err
			}
			known := make([]string, 0, len(options))
			for _, option := range options {
				known = append(known, option.Key)
			}
			for _, agent := range *input.Agents {
				if !containsString(known, agent) {
					return errInvalid("One of the agents is not an agent of this workspace.")
				}
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM agent_skill_agents WHERE skill_id = $1", skillID); err != nil {
				return err
			}
			for _, key := range known {
				if containsString(*input.Agents, key) {
					if _, err := tx.ExecContext(ctx, "INSERT INTO agent_skill_agents (skill_id, agent) VALUES ($1, $2)",
						skillID, key); err != nil {
						return err
					}
				}
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_skills SET updated_at = $1 WHERE id = $2", now, skillID); err != nil {
			return err
		}
		var agents any
		if input.Agents != nil {
			agents = *input.Agents
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actor, Action: "agent_skill.update",
			Outcome: audit.Success, ResourceType: "agent_skill", ResourceID: &skillID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name, "description": description != nil, "body": body != nil,
				"agents": agents}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return skillSaveFailure(err)
	}
	return s.oneSkill(c, workspaceID, skillID)
}

func (s *Service) deleteSkill(c *httpx.Ctx) error {
	workspaceID, actor, err := s.skillManager(c)
	if err != nil {
		return err
	}
	skillID, err := pathID(c, "skill_id")
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor); err != nil {
			return err
		}
		var name string
		err = tx.QueryRowContext(ctx, "SELECT name FROM agent_skills WHERE id = $1 AND workspace_id = $2", skillID,
			workspaceID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return errSaveNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_skills WHERE id = $1", skillID); err != nil {
			return err
		}
		now := timestamp.Now()
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actor, Action: "agent_skill.delete",
			Outcome: audit.Success, ResourceType: "agent_skill", ResourceID: &skillID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return skillSaveFailure(err)
	}
	return c.NoContent()
}

// ---------------------------------------------------------------------------------------------
// The agent's routes

func skillNotEnabled() error {
	return apiError(http.StatusNotFound, "skill_not_enabled", "This agent has no skill with this name.")
}

// enabledSkill is the skill name if it is turned on for agent: id, name, description, body.
func enabledSkill(ctx context.Context, q db.Querier, workspaceID id.ID, agent, name string) ([4]string, bool, error) {
	var row [4]string
	err := q.QueryRowContext(ctx, "SELECT s.id, s.name, s.description, s.body FROM agent_skills s "+
		"JOIN agent_skill_agents a ON a.skill_id = s.id WHERE s.workspace_id = $1 AND a.agent = $2 AND s.name = $3",
		workspaceID, agent, name).Scan(&row[0], &row[1], &row[2], &row[3])
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	return row, err == nil, err
}

// agentSkills is the session agent's skills: name and description only, for its system prompt.
func (s *Service) agentSkills(c *httpx.Ctx) error {
	workspaceID, agent, err := s.sessionAgent(c)
	if err != nil {
		return err
	}
	rows, err := s.db.Pool().QueryContext(c.Context(), "SELECT s.name, s.description, (SELECT COUNT(*) FROM agent_skill_files f "+
		"WHERE f.skill_id = s.id AND f.path LIKE 'scripts/%') AS scripts FROM agent_skills s "+
		"JOIN agent_skill_agents a ON a.skill_id = s.id WHERE s.workspace_id = $1 AND a.agent = $2 ORDER BY s.name",
		workspaceID, agent)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	skills := []any{}
	for rows.Next() {
		var name, description string
		var scripts int64
		if err := rows.Scan(&name, &description, &scripts); err != nil {
			return unavailable(err)
		}
		skills = append(skills, map[string]any{"name": name, "description": description, "has_scripts": scripts > 0})
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"skills": skills})
}

// agentLoadSkill is one skill of the session's agent: its SKILL.md body and its files.
func (s *Service) agentLoadSkill(c *httpx.Ctx) error {
	workspaceID, agent, err := s.sessionAgent(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	skill, found, err := enabledSkill(ctx, s.db.Pool(), workspaceID, agent, c.Path("name"))
	if err != nil {
		return unavailable(err)
	}
	if !found {
		return skillNotEnabled()
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT path, size_bytes FROM agent_skill_files WHERE skill_id = $1 ORDER BY path",
		skill[0])
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	files := []any{}
	for rows.Next() {
		var path string
		var size int64
		if err := rows.Scan(&path, &size); err != nil {
			return unavailable(err)
		}
		files = append(files, map[string]any{"path": path, "size": size})
	}
	return c.OK(map[string]any{"name": skill[1], "description": skill[2], "body": skill[3], "files": files})
}

// agentSkillFile is one file of a skill of the session's agent: UTF-8 text as text, other bytes as base64.
func (s *Service) agentSkillFile(c *httpx.Ctx) error {
	workspaceID, agent, err := s.sessionAgent(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	skill, found, err := enabledSkill(ctx, s.db.Pool(), workspaceID, agent, c.Path("name"))
	if err != nil {
		return unavailable(err)
	}
	if !found {
		return skillNotEnabled()
	}
	path := c.Path("path")
	var content []byte
	err = s.db.Pool().QueryRowContext(ctx, "SELECT content FROM agent_skill_files WHERE skill_id = $1 AND path = $2",
		skill[0], path).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	if utf8.Valid(content) {
		return c.OK(map[string]any{"path": path, "size": len(content), "text": string(content)})
	}
	return c.OK(map[string]any{"path": path, "size": len(content), "base64": base64.StdEncoding.EncodeToString(content)})
}
