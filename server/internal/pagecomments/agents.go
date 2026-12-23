package pagecomments

// Agents in doc comments (agent/page_runs.go). A comment that mentions an agent starts an agent run for its author
// (hooks.AgentPageCommented); the agent answers with its own comment in the thread (WriteAgentReply) and may suggest
// a replacement for the anchored text (AddSuggestion). A suggestion changes the doc only when a person who may edit
// the page accepts it (DecideSuggestion), while the anchored text in the live document is still the text the agent
// saw; their editor then makes the edit, so it is one undoable change of the collaborative document.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	ygo "github.com/Deln0r/ygo"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/collab"
	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// Characters of an agent reply's Markdown that are kept.
	maxMarkdownChars = 20_000
	// Characters of a suggested replacement.
	maxSuggestionChars = 10_000
	maxRationaleChars  = 1_000
)

// Suggestion is an agent's suggested replacement of a thread's anchored text (PageThreadSuggestion).
type Suggestion struct {
	ID          id.ID `json:"id"`
	ThreadID    id.ID `json:"thread_id"`
	AgentUserID id.ID `json:"agent_user_id"`
	// The anchored text when the agent suggested the edit; Accept works only while the document still has it.
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
	// Why, in the agent's words; null when it gave none.
	Rationale *string `json:"rationale"`
	// pending, accepted, rejected, stale (the anchored text changed before Accept) or replaced (a newer suggestion
	// of the thread took its place).
	Status    string            `json:"status" enum:"pending,accepted,rejected,stale,replaced"`
	DecidedBy *id.ID            `json:"decided_by"`
	DecidedAt *timestamp.Millis `json:"decided_at"`
	CreatedAt timestamp.Millis  `json:"created_at"`
}

var (
	// ErrSuggestionDecided: the suggestion is not pending any more.
	ErrSuggestionDecided = errors.New("suggestion was already decided")
	// ErrSuggestionStale: the anchored text changed since the suggestion (it is now stale).
	ErrSuggestionStale = errors.New("the commented text changed since the suggestion")
	// ErrPageLocked: the page is locked, so nobody may change its content.
	ErrPageLocked = errors.New("page is locked")
	// ErrNoAnchor: the thread's text is not in the document (deleted), or spans several blocks.
	ErrNoAnchor = errors.New("the thread has no usable anchor")
)

// agentHook lets the agent start a run for the comment's author; never for a write by an agent session.
func agentHook(ctx context.Context, tx *sql.Tx, page visiblePageRef, threadID, authorID, commentID id.ID, body Body,
	now timestamp.Millis) error {
	return hooks.AgentPageCommented(ctx, tx, page.workspaceID, page.id, threadID, authorID, commentID, body.mentions,
		agentctx.Of(ctx) != nil, now)
}

func suggestionsOf(ctx context.Context, tx *sql.Tx, pageID id.ID, only *id.ID) (map[id.ID][]Suggestion, error) {
	query := "SELECT id, thread_id, agent_user_id, old_text, new_text, rationale, status, decided_by, decided_at, " +
		"created_at FROM page_thread_suggestions WHERE page_id = $1"
	args := []any{pageID}
	if only != nil {
		query += " AND thread_id = $2"
		args = append(args, *only)
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY created_at, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[id.ID][]Suggestion{}
	for rows.Next() {
		var item Suggestion
		var decidedAt *int64
		var createdAt int64
		if err := rows.Scan(&item.ID, &item.ThreadID, &item.AgentUserID, &item.OldText, &item.NewText, &item.Rationale,
			&item.Status, &item.DecidedBy, &decidedAt, &createdAt); err != nil {
			return nil, ErrCorrupt
		}
		item.DecidedAt, item.CreatedAt = millisPtr(decidedAt), timestamp.Millis(createdAt)
		out[item.ThreadID] = append(out[item.ThreadID], item)
	}
	return out, rows.Err()
}

// Anchor reads the thread's anchor from the page's live collaborative document; found is false when the page has no
// collaborative document or the thread no marked text. Call it outside a transaction (it holds the page's room).
func (s *Store) Anchor(ctx context.Context, pageID, threadID id.ID) (doc.Anchor, error) {
	var anchor doc.Anchor
	_, err := collab.Of(s.db).ReadDoc(ctx, collab.PageKey(pageID), func(d *ygo.Doc) {
		anchor = doc.AnchorOf(d, threadID.String())
	})
	return anchor, err
}

// DecideSuggestion accepts or rejects a pending suggestion of the thread; only a person who may edit the page (sees
// it, and it is not locked) may. Accept checks the anchored text in the live document first: when it changed, the
// suggestion becomes stale and ErrSuggestionStale is returned. An accepted suggestion resolves the thread; the
// caller's editor then makes the edit.
func (s *Store) DecideSuggestion(ctx context.Context, workspaceID, pageID, threadID, suggestionID, actorID id.ID,
	accept bool, requestID string, now timestamp.Millis) (Thread, error) {
	// Visibility first (an unknown or hidden page answers as before), then the live document, outside the write.
	if err := s.readable(ctx, workspaceID, pageID, threadID, actorID); err != nil {
		return Thread{}, err
	}
	var anchor doc.Anchor
	if accept {
		var err error
		if anchor, err = s.Anchor(ctx, pageID, threadID); err != nil {
			return Thread{}, err
		}
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return Thread{}, err
	}
	defer tx.Rollback()
	page, err := visiblePage(ctx, tx, workspaceID, pageID, actorID)
	if err != nil {
		return Thread{}, err
	}
	if _, err := requireThread(ctx, tx, pageID, threadID); err != nil {
		return Thread{}, err
	}
	var locked db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT locked_at IS NOT NULL FROM pages WHERE id = $1", pageID).
		Scan(&locked); err != nil {
		return Thread{}, err
	}
	if locked {
		return Thread{}, ErrPageLocked
	}
	var status, oldText string
	err = tx.QueryRowContext(ctx, "SELECT status, old_text FROM page_thread_suggestions WHERE id = $1 "+
		"AND thread_id = $2 AND page_id = $3", suggestionID, threadID, pageID).Scan(&status, &oldText)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, ErrNotFound
	}
	if err != nil {
		return Thread{}, err
	}
	if status != "pending" {
		return Thread{}, ErrSuggestionDecided
	}
	next, action := "rejected", "page.suggestion_rejected"
	if accept {
		next, action = "accepted", "page.suggestion_accepted"
		if anchor.Blocks != 1 || !doc.SameText(anchor.Text, oldText) {
			next, action = "stale", "page.suggestion_stale"
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE page_thread_suggestions SET status = $1, decided_by = $2, decided_at = $3 "+
		"WHERE id = $4 AND status = 'pending'", next, actorID, int64(now), suggestionID); err != nil {
		return Thread{}, err
	}
	if next == "accepted" {
		if _, err := tx.ExecContext(ctx, "UPDATE page_threads SET resolved_at = CASE WHEN $1 > created_at "+
			"THEN $1 ELSE created_at END, resolved_by = $2 WHERE id = $3 AND resolved_at IS NULL", int64(now), actorID,
			threadID); err != nil {
			return Thread{}, err
		}
	}
	if err := touchThread(ctx, tx, threadID, now); err != nil {
		return Thread{}, err
	}
	if err := record(ctx, tx, page, actorID, action, "page_thread_suggestion", suggestionID, requestID, now); err != nil {
		return Thread{}, err
	}
	thread, err := loadThread(ctx, tx, pageID, threadID)
	if err != nil {
		return Thread{}, err
	}
	if err := tx.Commit(); err != nil {
		return Thread{}, err
	}
	if next == "stale" {
		return thread, ErrSuggestionStale
	}
	return thread, nil
}

// readable checks in a read transaction that actorID sees the page and the thread is on it.
func (s *Store) readable(ctx context.Context, workspaceID, pageID, threadID, actorID id.ID) error {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := visiblePage(ctx, tx, workspaceID, pageID, actorID); err != nil {
		return err
	}
	if _, err := requireThread(ctx, tx, pageID, threadID); err != nil {
		return err
	}
	return tx.Commit()
}

// AgentThread is the thread as the driver of an agent run sees it (ErrPageNotFound when they no longer see the page),
// with the page's title.
func (s *Store) AgentThread(ctx context.Context, workspaceID, pageID, threadID, driverID id.ID) (Thread, string, error) {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return Thread{}, "", err
	}
	defer tx.Rollback()
	if _, err := visiblePage(ctx, tx, workspaceID, pageID, driverID); err != nil {
		return Thread{}, "", err
	}
	thread, err := loadThread(ctx, tx, pageID, threadID)
	if err != nil {
		return Thread{}, "", err
	}
	var title string
	if err := tx.QueryRowContext(ctx, "SELECT title FROM pages WHERE id = $1", pageID).Scan(&title); err != nil {
		return Thread{}, "", err
	}
	return thread, title, tx.Commit()
}

// WriteAgentReply writes an agent run's reply in the thread as the agent: a new comment, or the text of commentID
// (the run's earlier progress) when it is still there. markdown is kept as the agent wrote it, and as plain lines in
// the body. final: the run's answer, which mentions the driver (their notification, like any reply to them). The
// driver must still see the page.
func (s *Store) WriteAgentReply(ctx context.Context, workspaceID, pageID, threadID, agentID, driverID id.ID,
	commentID *id.ID, markdown string, final bool, requestID string, now timestamp.Millis) (id.ID, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return id.ID{}, err
	}
	defer tx.Rollback()
	page, err := visiblePage(ctx, tx, workspaceID, pageID, driverID)
	if err != nil {
		return id.ID{}, err
	}
	if _, err := requireThread(ctx, tx, pageID, threadID); err != nil {
		return id.ID{}, err
	}
	markdown = firstChars(strings.TrimSpace(markdown), maxMarkdownChars)
	if markdown == "" {
		markdown = "…"
	}
	var mention *agentMention
	if final {
		var name string
		if err := tx.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", driverID).Scan(&name); err != nil {
			return id.ID{}, err
		}
		mention = &agentMention{userID: driverID, name: name}
	}
	body := agentBody(markdown, mention)
	existing := false
	if commentID != nil {
		var live db.Flag
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM page_comments WHERE id = $1 AND thread_id = $2 "+
			"AND author_id = $3 AND deleted_at IS NULL)", *commentID, threadID, agentID).Scan(&live); err != nil {
			return id.ID{}, err
		}
		existing = bool(live)
	}
	var written id.ID
	action := "page.comment_updated"
	if existing {
		written = *commentID
		if _, err := tx.ExecContext(ctx, "UPDATE page_comments SET body_json = $1, body_text = $2, markdown = $3, "+
			"version = version + 1, updated_at = $4 WHERE id = $5", string(doc.Marshal(body.blocks)), body.text,
			markdown, int64(now), written); err != nil {
			return id.ID{}, err
		}
		if err := replaceMentions(ctx, tx, page, threadID, written, agentID, body, now); err != nil {
			return id.ID{}, err
		}
	} else {
		action = "page.comment_created"
		if written, err = insertComment(ctx, tx, page, threadID, agentID, body, now); err != nil {
			return id.ID{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE page_comments SET markdown = $1 WHERE id = $2", markdown,
			written); err != nil {
			return id.ID{}, err
		}
	}
	if err := touchThread(ctx, tx, threadID, now); err != nil {
		return id.ID{}, err
	}
	if err := record(ctx, tx, page, agentID, action, "page_comment", written, requestID, now); err != nil {
		return id.ID{}, err
	}
	return written, tx.Commit()
}

type agentMention struct {
	userID id.ID
	name   string
}

// agentBody is an agent reply's comment body: one paragraph per non-empty line of its Markdown (at most maxBlocks;
// the rest joins the last), the mention first.
func agentBody(markdown string, mention *agentMention) Body {
	var lines []string
	for _, line := range strings.Split(markdown, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > maxBlocks {
		lines = append(lines[:maxBlocks-1], strings.Join(lines[maxBlocks-1:], " "))
	}
	blocks := make([]any, 0, len(lines))
	var text []string
	var mentions []id.ID
	for index, line := range lines {
		content := []any{}
		plain := line
		if index == 0 && mention != nil {
			name := firstChars(mention.name, maxMentionNameChars)
			content = append(content, map[string]any{"type": "mention",
				"props": map[string]any{"userId": mention.userID.String(), "name": name}},
				map[string]any{"type": "text", "text": " ", "styles": map[string]any{}})
			plain = "@" + name + " " + line
			mentions = append(mentions, mention.userID)
		}
		content = append(content, map[string]any{"type": "text", "text": line, "styles": map[string]any{}})
		blocks = append(blocks, map[string]any{"type": "paragraph", "props": map[string]any{}, "content": content,
			"children": []any{}})
		text = append(text, plain)
	}
	joined := strings.Join(text, "\n")
	if utf8.RuneCountInString(joined) > maxTextChars {
		joined = firstChars(joined, maxTextChars)
	}
	return Body{blocks: blocks, text: joined, mentions: mentions}
}

// AddSuggestion stores an agent run's suggested replacement of the thread's anchored text oldText (read from the live
// document by the caller); the thread's pending suggestion, if any, is replaced. The driver must still see the page.
func (s *Store) AddSuggestion(ctx context.Context, workspaceID, pageID, threadID, runID, agentID, driverID id.ID,
	oldText, newText, rationale string, requestID string, now timestamp.Millis) (Suggestion, error) {
	if strings.TrimSpace(newText) == "" || utf8.RuneCountInString(newText) > maxSuggestionChars {
		return Suggestion{}, &InvalidError{Field: "replacement"}
	}
	var why *string
	if rationale = firstChars(strings.TrimSpace(rationale), maxRationaleChars); rationale != "" {
		why = &rationale
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return Suggestion{}, err
	}
	defer tx.Rollback()
	page, err := visiblePage(ctx, tx, workspaceID, pageID, driverID)
	if err != nil {
		return Suggestion{}, err
	}
	if _, err := requireThread(ctx, tx, pageID, threadID); err != nil {
		return Suggestion{}, err
	}
	var locked db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT locked_at IS NOT NULL FROM pages WHERE id = $1", pageID).
		Scan(&locked); err != nil {
		return Suggestion{}, err
	}
	if locked {
		return Suggestion{}, ErrPageLocked
	}
	if _, err := tx.ExecContext(ctx, "UPDATE page_thread_suggestions SET status = 'replaced', decided_at = $1 "+
		"WHERE thread_id = $2 AND status = 'pending'", int64(now), threadID); err != nil {
		return Suggestion{}, err
	}
	suggestionID := id.New()
	if _, err := tx.ExecContext(ctx, "INSERT INTO page_thread_suggestions (id, workspace_id, page_id, thread_id, run_id, "+
		"agent_user_id, old_text, new_text, rationale, status, created_at) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'pending', $10)", suggestionID, workspaceID, pageID, threadID,
		runID, agentID, oldText, newText, why, int64(now)); err != nil {
		return Suggestion{}, err
	}
	if err := touchThread(ctx, tx, threadID, now); err != nil {
		return Suggestion{}, err
	}
	if err := record(ctx, tx, page, agentID, "page.suggestion_created", "page_thread_suggestion", suggestionID,
		requestID, now); err != nil {
		return Suggestion{}, err
	}
	suggestions, err := suggestionsOf(ctx, tx, pageID, &threadID)
	if err != nil {
		return Suggestion{}, err
	}
	for _, item := range suggestions[threadID] {
		if item.ID == suggestionID {
			return item, tx.Commit()
		}
	}
	return Suggestion{}, ErrCorrupt
}
