package scheduled

// Saved scripts (Rust scheduled/scripts.rs): JavaScript that an agent saved for a person, which the agent's code
// mode runs in a sandbox and which calls only that agent's own tools. A routine can run one on each run; its writes
// need the creator's yes to that exact code (the routine keeps the approved code_hash).

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	descriptionMaxChars = 500
	maxScriptsPerUser   = 50
)

// CodeHash is the SHA-256 of the code, in hex: what a routine's write approval is bound to.
func CodeHash(code string) string { return agent.Hash(code) }

// ScriptRecord is a saved script as the web app reads it.
type ScriptRecord struct {
	ID          string      `json:"id"`
	WorkspaceID string      `json:"workspace_id"`
	OwnerID     string      `json:"owner_id"`
	OwnerName   string      `json:"owner_name"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Code        string      `json:"code"`
	CodeHash    string      `json:"code_hash"`
	CreatedAt   int64       `json:"created_at"`
	UpdatedAt   int64       `json:"updated_at"`
	Routines    []ScriptUse `json:"routines"`
	CanEdit     bool        `json:"can_edit"`
	CanDelete   bool        `json:"can_delete"`
}

// ScriptUse is a routine that runs a script, and whether its creator approved this exact code.
type ScriptUse struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Approved bool   `json:"approved"`
}

// SaveScript is a script to save under its name.
type SaveScript struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Code        string  `json:"code"`
}

// ScriptChange is a new name, description or code.
type ScriptChange struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Code        *string `json:"code"`
}

const scriptSelect = "SELECT s.id, s.workspace_id, s.owner_id, u.display_name AS owner_name, s.name, s.description, " +
	"s.code, s.code_hash, s.created_at, s.updated_at FROM agent_scripts s JOIN users u ON u.id = s.owner_id"

func cleanScriptName(name string) (string, error) {
	return cleanText(oneLine(name), 80, "Give the script a name.", "The name can have at most 80 characters.")
}

func cleanDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > descriptionMaxChars {
		return "", invalid("The description can have at most 500 characters.")
	}
	return description, nil
}

func cleanCode(code string) (string, error) {
	// Kept as written (its hash is what the creator approves), only without trailing blank space.
	code = strings.TrimRight(code, " \t\r\n\v\f")
	if strings.TrimSpace(code) == "" {
		return "", invalid("The script has no code.")
	}
	if utf8.RuneCountInString(code) > agent.ScriptMaxChars {
		return "", invalid("A script can have at most 20,000 characters.")
	}
	return code, nil
}

func scanScript(ctx context.Context, q db.Querier, row interface{ Scan(...any) error }, actor *policy.Actor) (*ScriptRecord, error) {
	var r ScriptRecord
	if err := row.Scan(&r.ID, &r.WorkspaceID, &r.OwnerID, &r.OwnerName, &r.Name, &r.Description, &r.Code, &r.CodeHash,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	return &r, completeScript(ctx, q, &r, actor)
}

func completeScript(ctx context.Context, q db.Querier, r *ScriptRecord, actor *policy.Actor) error {
	rows, err := q.QueryContext(ctx, "SELECT id, name, script_approved_hash FROM agent_routines WHERE script_id = $1 "+
		"ORDER BY created_at, id", r.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	r.Routines = []ScriptUse{}
	for rows.Next() {
		var use ScriptUse
		var approved sql.NullString
		if err := rows.Scan(&use.ID, &use.Name, &approved); err != nil {
			return err
		}
		use.Approved = approved.Valid && approved.String == r.CodeHash
		r.Routines = append(r.Routines, use)
	}
	r.CanEdit, r.CanDelete = canEditRoutine(actor, r.OwnerID), canStopRoutine(actor, r.OwnerID)
	return rows.Err()
}

// loadScript is a script the caller may see: their own, or any for those who manage routines.
func loadScript(ctx context.Context, q db.Querier, workspaceID, scriptID id.ID, actor *policy.Actor) (*ScriptRecord, error) {
	script, err := scanScript(ctx, q, q.QueryRowContext(ctx, scriptSelect+" WHERE s.id = $1 AND s.workspace_id = $2",
		scriptID, workspaceID), actor)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !script.CanDelete {
		return nil, ErrNotFound
	}
	return script, nil
}

// ownScript is the caller's own script (the only ones a routine of theirs may run): its name, code and hash.
func ownScript(ctx context.Context, q db.Querier, workspaceID, userID, scriptID id.ID) (string, string, string, error) {
	var name, code, hash string
	err := q.QueryRowContext(ctx, "SELECT name, code, code_hash FROM agent_scripts WHERE id = $1 AND workspace_id = $2 "+
		"AND owner_id = $3", scriptID, workspaceID, userID).Scan(&name, &code, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", invalid("Pick one of your saved scripts.")
	}
	return name, code, hash, err
}

// Repaired is a script that the agent repaired in a routine run: the script now, and the version that failed.
type Repaired struct {
	RunID        string        `json:"run_id"`
	RoutineName  string        `json:"routine_name"`
	Script       *ScriptRecord `json:"script"`
	PreviousHash string        `json:"previous_hash"`
}

// ListScripts is own scripts; every script of the workspace for those who manage routines.
func (s *Store) ListScripts(ctx context.Context, workspaceID, userID id.ID) ([]*ScriptRecord, error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	all := int64(0)
	if actor.Can(policy.RoutinesManage) {
		all = 1
	}
	rows, err := pool.QueryContext(ctx, scriptSelect+" WHERE s.workspace_id = $1 AND ($2 = 1 OR s.owner_id = $3) "+
		"ORDER BY lower(s.name), s.id", workspaceID, all, userID)
	if err != nil {
		return nil, err
	}
	var list []*ScriptRecord
	for rows.Next() {
		var r ScriptRecord
		if err := rows.Scan(&r.ID, &r.WorkspaceID, &r.OwnerID, &r.OwnerName, &r.Name, &r.Description, &r.Code, &r.CodeHash,
			&r.CreatedAt, &r.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, &r)
	}
	rows.Close()
	scripts := []*ScriptRecord{}
	for _, script := range list {
		if err := completeScript(ctx, pool, script, actor); err != nil {
			return nil, err
		}
		scripts = append(scripts, script)
	}
	return scripts, nil
}

// SaveScriptAs saves the caller's script under its name: a new one, or new code for the one of that name.
func (s *Store) SaveScriptAs(ctx context.Context, workspaceID, userID id.ID, input SaveScript, now int64) (*ScriptRecord, error) {
	name, err := cleanScriptName(input.Name)
	if err != nil {
		return nil, err
	}
	description := ""
	if input.Description != nil {
		if description, err = cleanDescription(*input.Description); err != nil {
			return nil, err
		}
	}
	code, err := cleanCode(input.Code)
	if err != nil {
		return nil, err
	}
	hash := CodeHash(code)
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	var existing string
	err = tx.QueryRowContext(ctx, "SELECT id FROM agent_scripts WHERE workspace_id = $1 AND owner_id = $2 "+
		"AND lower(name) = lower($3)", workspaceID, userID, name).Scan(&existing)
	var scriptID id.ID
	switch {
	case err == nil:
		// An empty description keeps the old one.
		if _, err := tx.ExecContext(ctx, "UPDATE agent_scripts SET name = $1, description = CASE WHEN $2 = '' THEN "+
			"description ELSE $2 END, code = $3, code_hash = $4, updated_at = $5 WHERE id = $6", name, description, code, hash,
			now, existing); err != nil {
			return nil, err
		}
		if scriptID, err = id.Parse(existing); err != nil {
			return nil, ErrNotFound
		}
	case errors.Is(err, sql.ErrNoRows):
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_scripts WHERE workspace_id = $1 AND owner_id = $2",
			workspaceID, userID).Scan(&count); err != nil {
			return nil, err
		}
		if count >= maxScriptsPerUser {
			return nil, limit("You have 50 scripts in this workspace. Delete one first.")
		}
		scriptID = id.New()
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_scripts (id, workspace_id, owner_id, name, description, code, "+
			"code_hash, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)", scriptID, workspaceID, userID,
			name, description, code, hash, now); err != nil {
			return nil, err
		}
	default:
		return nil, err
	}
	script, err := loadScript(ctx, tx, workspaceID, scriptID, actor)
	if err != nil {
		return nil, err
	}
	return script, tx.Commit()
}

// UpdateScript is a new name, description or code, by the script's owner.
func (s *Store) UpdateScript(ctx context.Context, workspaceID, userID, scriptID id.ID, change ScriptChange, now int64) (
	*ScriptRecord, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	current, err := loadScript(ctx, tx, workspaceID, scriptID, actor)
	if err != nil {
		return nil, err
	}
	if !current.CanEdit {
		return nil, forbidden("Only the person whose script it is can change it.")
	}
	name, description, code := current.Name, current.Description, current.Code
	if change.Name != nil {
		if name, err = cleanScriptName(*change.Name); err != nil {
			return nil, err
		}
	}
	var taken string
	err = tx.QueryRowContext(ctx, "SELECT id FROM agent_scripts WHERE workspace_id = $1 AND owner_id = $2 "+
		"AND lower(name) = lower($3) AND id <> $4", workspaceID, userID, name, scriptID.String()).Scan(&taken)
	if err == nil {
		return nil, invalid("You have another script with this name.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if change.Description != nil {
		if description, err = cleanDescription(*change.Description); err != nil {
			return nil, err
		}
	}
	if change.Code != nil {
		if code, err = cleanCode(*change.Code); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_scripts SET name = $1, description = $2, code = $3, code_hash = $4, "+
		"updated_at = $5 WHERE id = $6", name, description, code, CodeHash(code), now, scriptID); err != nil {
		return nil, err
	}
	script, err := loadScript(ctx, tx, workspaceID, scriptID, actor)
	if err != nil {
		return nil, err
	}
	return script, tx.Commit()
}

// RepairRunScript is new code for the script of the routine run in this thread, from the agent in that run after the
// script failed. The routine's approval stays on the old code, so the rest of this run becomes a dry run and the
// creator's agent sessions end.
func (s *Store) RepairRunScript(ctx context.Context, workspaceID, userID id.ID, conversation string, root *string,
	code string, now int64) (*Repaired, error) {
	code, err := cleanCode(code)
	if err != nil {
		return nil, err
	}
	hash := CodeHash(code)
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	rootText := ""
	if root != nil {
		rootText = *root
	}
	var runID, scriptText, routineName string
	var test db.Flag
	err = tx.QueryRowContext(ctx, "SELECT r.id, r.test, r.script_id, a.name FROM agent_routine_runs r "+
		"JOIN agent_routines a ON a.id = r.routine_id WHERE r.conversation_id = $1 AND r.message_id = $2 "+
		"AND r.status = 'started' AND r.script_id IS NOT NULL AND a.creator_id = $3 AND a.workspace_id = $4",
		conversation, rootText, userID, workspaceID).Scan(&runID, &test, &scriptText, &routineName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("Only a running routine run of a saved script can repair that script.")
	}
	if err != nil {
		return nil, err
	}
	if test {
		return nil, invalid("A test run changes nothing: say what fails and how to fix it.")
	}
	scriptID, err := id.Parse(scriptText)
	if err != nil {
		return nil, ErrNotFound
	}
	_, _, previous, err := ownScript(ctx, tx, workspaceID, userID, scriptID)
	if err != nil {
		return nil, err
	}
	if previous == hash {
		return nil, invalid("This is the script's code already: change it first.")
	}
	for _, step := range []struct {
		query string
		args  []any
	}{
		{"UPDATE agent_scripts SET code = $1, code_hash = $2, updated_at = $3 WHERE id = $4", []any{code, hash, now, scriptID}},
		{"UPDATE agent_routine_runs SET writes = 'dry', script_hash = $1, script_code = $2 WHERE id = $3",
			[]any{hash, code, runID}},
		// A session issued before was not a dry run: it must not outlive the old code.
		{"DELETE FROM sessions WHERE id IN (SELECT session_id FROM agent_sessions WHERE user_id = $1 AND workspace_id = $2)",
			[]any{userID, workspaceID}},
	} {
		if _, err := tx.ExecContext(ctx, step.query, step.args...); err != nil {
			return nil, err
		}
	}
	script, err := loadScript(ctx, tx, workspaceID, scriptID, actor)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Repaired{RunID: runID, RoutineName: routineName, Script: script, PreviousHash: previous}, nil
}

// DeleteScript deletes a script; routines that ran it go back to their instruction (ON DELETE SET NULL).
func (s *Store) DeleteScript(ctx context.Context, workspaceID, userID, scriptID id.ID) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return err
	}
	if _, err := loadScript(ctx, tx, workspaceID, scriptID, actor); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routines SET script_approved_hash = NULL WHERE script_id = $1", scriptID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_scripts WHERE id = $1", scriptID); err != nil {
		return err
	}
	return tx.Commit()
}
