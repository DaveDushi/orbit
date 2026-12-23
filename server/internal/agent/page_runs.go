package agent

// Agent runs in doc comments, like Google Docs. A comment (a new thread or a reply) that mentions an agent the author
// may use, or a reply in a thread that works with an agent, queues a run in the transaction of that comment
// (PageCommented, set as hooks.AgentPageCommented). The driver is the comment's author: the run acts with their
// permissions and billing, as their agent input in their DM with the agent (questions and approvals go there). One
// run per page thread at a time. The run's text is built when it starts: the anchored text read from the live
// document, the page as Markdown, the thread so far and the instruction. The agent writes its progress and answer
// as its own comment in the thread (writePageComment); suggest_doc_edit stores a suggested replacement of the
// anchored text (suggestDocEdit), which changes the page only when a person who may edit it accepts it
// (pagecomments.DecideSuggestion). A later run of the same driver and agent in the thread continues the same agent
// thread (the same conversation), so "shorter still" works without the mention.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	ygo "github.com/Deln0r/ygo"

	"github.com/coollabsio/orbit/server/internal/collab"
	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/pagecomments"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// pageMarkdownChars is the most of the page's Markdown a run's text holds; the agent reads the rest with its tools.
	pageMarkdownChars = 40_000
	// threadLineChars is the most of one comment a run's text holds.
	threadLineChars = 4_000
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("PUT /api/internal/agent/page-runs/{run_id}/comment", s.writePageCommentRoute)
		r.HandleUndocumented("POST /api/internal/agent/page-runs/{run_id}/suggestion", s.suggestDocEditRoute)
	})
}

// commentAgents is the agents author may use in doc comments, as the Ask bar lists them: the default agent and the
// live custom agents (not external ones) whose card lets author use them.
func commentAgents(ctx context.Context, q db.Querier, workspaceID, author id.ID) ([]id.ID, error) {
	bot, err := BotUserID(ctx, q)
	if err != nil {
		return nil, err
	}
	custom, err := scanIDs(ctx, q, "SELECT p.user_id FROM agent_profiles p WHERE p.workspace_id = $1 "+
		"AND p.deleted_at IS NULL AND p.kind <> 'external' AND (p.selected_users_only = 0 OR EXISTS "+
		"(SELECT 1 FROM agent_profile_users a WHERE a.agent_id = p.id AND a.user_id = $2)) ORDER BY p.created_at",
		workspaceID, author)
	if err != nil {
		return nil, err
	}
	var out []id.ID
	if bot != nil {
		out = append(out, *bot)
	}
	return append(out, custom...), nil
}

// PageCommented runs in the transaction that writes a doc comment: each agent it mentions that the author may use,
// or else the thread's agent, gets a run driven by the author. The first agent mentioned in a thread becomes its
// agent. Nothing for a write by an agent session (automated) or by an agent.
func PageCommented(ctx context.Context, q db.Querier, workspaceID, pageID, threadID, author, commentID id.ID,
	mentioned []id.ID, automated bool, now timestamp.Millis) error {
	if automated {
		return nil
	}
	if agent, err := isAgentUser(ctx, q, author); err != nil || agent {
		return err
	}
	usable, err := commentAgents(ctx, q, workspaceID, author)
	if err != nil || len(usable) == 0 {
		return err
	}
	var agents []id.ID
	for _, userID := range mentioned {
		if slices.Contains(usable, userID) && !slices.Contains(agents, userID) {
			agents = append(agents, userID)
		}
	}
	var threadAgent *id.ID
	if err := q.QueryRowContext(ctx, "SELECT agent_user_id FROM page_threads WHERE id = $1", threadID).
		Scan(&threadAgent); err != nil {
		return err
	}
	if len(agents) == 0 && threadAgent != nil && slices.Contains(usable, *threadAgent) {
		agents = []id.ID{*threadAgent}
	}
	if len(agents) == 0 {
		return nil
	}
	if threadAgent == nil {
		if _, err := q.ExecContext(ctx, "UPDATE page_threads SET agent_user_id = $1 WHERE id = $2", agents[0],
			threadID); err != nil {
			return err
		}
	}
	for _, agent := range agents {
		if err := queuePageRun(ctx, q, workspaceID, pageID, threadID, agent, author, commentID, now); err != nil {
			return err
		}
	}
	return nil
}

// queuePageRun queues a run of agent in the page thread for driver; a queued one of the same agent and driver takes
// the newer comment instead.
func queuePageRun(ctx context.Context, q db.Querier, workspaceID, pageID, threadID, agent, driver, commentID id.ID,
	now timestamp.Millis) error {
	var joined string
	err := q.QueryRowContext(ctx, "SELECT id FROM agent_page_runs WHERE thread_id = $1 AND agent_user_id = $2 "+
		"AND driver_user_id = $3 AND status = 'queued'", threadID, agent, driver).Scan(&joined)
	switch {
	case err == nil:
		_, err = q.ExecContext(ctx, "UPDATE agent_page_runs SET comment_id = $1 WHERE id = $2", commentID, joined)
		return err
	case !isNoRows(err):
		return err
	}
	_, err = q.ExecContext(ctx, "INSERT INTO agent_page_runs (id, workspace_id, page_id, thread_id, agent_user_id, "+
		"driver_user_id, comment_id, status, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, 'queued', $8)",
		id.New(), workspaceID, pageID, threadID, agent, driver, commentID, now)
	return err
}

// PageCommentInput is the doc comment thread of a run, as the sidecar needs it.
type PageCommentInput struct {
	RunID    string `json:"run_id"`
	PageID   string `json:"page_id"`
	ThreadID string `json:"thread_id"`
	Title    string `json:"title"`
}

// startQueuedPageRuns starts the queued runs whose thread has nothing running, oldest first, and posts again a
// claimed run whose posting a crash cut off.
func (s *Service) startQueuedPageRuns(ctx context.Context) (int, error) {
	now := timestamp.Now()
	ids, err := scanIDs(ctx, s.db.Pool(), "SELECT q.id FROM agent_page_runs q WHERE (q.status = 'queued' AND NOT EXISTS "+
		"(SELECT 1 FROM agent_page_runs o WHERE o.thread_id = q.thread_id AND o.status = 'running')) "+
		"OR (q.status = 'running' AND q.thread_key IS NULL AND q.started_at < $1) ORDER BY q.created_at, q.id LIMIT 20",
		now.Int64()-postRetryMs)
	if err != nil {
		return 0, err
	}
	started := 0
	for _, runID := range ids {
		ok, err := s.startPageRun(ctx, runID, now)
		if err != nil {
			return started, err
		}
		if ok {
			started++
		}
	}
	return started, nil
}

type pageRunRow struct {
	workspaceID, pageID, threadID, agent, driver id.ID
	status                                       string
	commentID                                    *id.ID
	threadKey                                    *id.ID
}

func loadPageRun(ctx context.Context, q db.Querier, runID id.ID) (*pageRunRow, error) {
	var row pageRunRow
	err := q.QueryRowContext(ctx, "SELECT workspace_id, page_id, thread_id, agent_user_id, driver_user_id, status, "+
		"comment_id, thread_key FROM agent_page_runs WHERE id = $1", runID).Scan(&row.workspaceID, &row.pageID,
		&row.threadID, &row.agent, &row.driver, &row.status, &row.commentID, &row.threadKey)
	if isNoRows(err) {
		return nil, nil
	}
	return &row, err
}

// pageRunProblem is why a queued run cannot start any more; "" when it can.
func pageRunProblem(ctx context.Context, q db.Querier, row *pageRunRow) (string, error) {
	if live, err := isLiveAgent(ctx, q, row.workspaceID, row.agent); err != nil || !live {
		return "the agent was deleted", err
	}
	if may, err := MayUse(ctx, q, row.agent, row.driver); err != nil || !may {
		return "the person who asked may no longer use this agent", err
	}
	return "", nil
}

func (s *Service) cancelPageRun(ctx context.Context, runID id.ID, reason string, now timestamp.Millis) error {
	_, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_page_runs SET status = 'cancelled', reason = $1, "+
		"finished_at = $2 WHERE id = $3 AND status IN ('queued', 'running')", reason, now, runID)
	return err
}

// startPageRun claims one run and posts it; false when it did not start (taken, cancelled, or a refusal).
func (s *Service) startPageRun(ctx context.Context, runID id.ID, now timestamp.Millis) (bool, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	row, err := loadPageRun(ctx, tx, runID)
	if err != nil || row == nil {
		return false, err
	}
	switch {
	case row.status == "queued":
		reason, err := pageRunProblem(ctx, tx, row)
		if err != nil {
			return false, err
		}
		if reason != "" {
			if _, err := tx.ExecContext(ctx, "UPDATE agent_page_runs SET status = 'cancelled', reason = $1, "+
				"finished_at = $2 WHERE id = $3", reason, now, runID); err != nil {
				return false, err
			}
			return false, tx.Commit()
		}
		claimed, err := tx.ExecContext(ctx, "UPDATE agent_page_runs SET status = 'running', started_at = $1 "+
			"WHERE id = $2 AND status = 'queued' AND NOT EXISTS (SELECT 1 FROM agent_page_runs o "+
			"WHERE o.thread_id = $3 AND o.status = 'running')", now, runID, row.threadID)
		if err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		if n, _ := claimed.RowsAffected(); n == 0 {
			return false, nil
		}
	case row.status == "running" && row.threadKey == nil:
		// Claimed earlier, but its posting did not finish.
		if err := tx.Commit(); err != nil {
			return false, err
		}
	default:
		return false, nil
	}
	prompt, title, err := s.pageRunPrompt(ctx, runID, row)
	if errors.Is(err, pagecomments.ErrPageNotFound) || errors.Is(err, pagecomments.ErrNotFound) {
		return false, s.cancelPageRun(ctx, runID, "the page or the comment is gone", now)
	}
	if err != nil {
		return false, err
	}
	// A custom agent's thread has its own key, as in chat.
	live, err := liveAgent(ctx, s.db.Pool(), row.workspaceID, row.agent)
	if err != nil {
		return false, err
	}
	var custom *id.ID
	if live != nil {
		custom = &live.UserID
	}
	// The same driver and agent in this page thread before: the run continues that agent thread.
	var conversationID, rootID, threadKey id.ID
	err = s.db.Pool().QueryRowContext(ctx, "SELECT conversation_id, root_message_id, thread_key FROM agent_page_runs "+
		"WHERE thread_id = $1 AND agent_user_id = $2 AND driver_user_id = $3 AND id <> $4 AND thread_key IS NOT NULL "+
		"AND root_message_id IS NOT NULL ORDER BY created_at DESC, id DESC LIMIT 1", row.threadID, row.agent, row.driver,
		runID).Scan(&conversationID, &rootID, &threadKey)
	switch {
	case isNoRows(err):
		link := fmt.Sprintf("[%s](%s/docs/%s)", linkLabel(title), s.publicOrigin, row.pageID)
		header := "💬 You asked me in a comment on " + link + ". My answer goes into the comment thread. If I need " +
			"your answer or your yes, I ask here in this thread."
		messageID, dm, err := s.postRunHeader(ctx, row.workspaceID, row.agent, row.driver, header, runID)
		if err != nil {
			return false, err
		}
		if messageID == nil {
			return false, s.cancelPageRun(ctx, runID, "I could not write to you in our direct message", now)
		}
		conversationID, rootID, threadKey = dm, *messageID, AgentThreadKey(custom, *messageID)
	case err != nil:
		return false, err
	}
	tx, err = s.db.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE agent_page_runs SET prompt = $1, conversation_id = $2, root_message_id = $3, "+
		"thread_key = $4 WHERE id = $5", prompt, conversationID, rootID, threadKey, runID); err != nil {
		return false, err
	}
	// Only while it still runs: a run cancelled since its claim gets no input.
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, "+
		"root_message_id, author_id, kind, created_at, agent_user_id) SELECT $1, $2, $3, $4, $5, $6, 'instruction', $7, $8 "+
		"WHERE EXISTS (SELECT 1 FROM agent_page_runs WHERE id = $1 AND status = 'running') "+
		"ON CONFLICT (message_id) DO NOTHING", runID, row.workspaceID, conversationID, threadKey, rootID, row.driver, now,
		custom); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func linkLabel(title string) string {
	title = strings.TrimSpace(strings.NewReplacer("[", " ", "]", " ", "\n", " ").Replace(title))
	if title == "" {
		return "Untitled"
	}
	return title
}

// dataText keeps text from closing or opening an <orbit-data> block of the run's text.
func dataText(text string) string {
	return strings.NewReplacer("<orbit-data", "<orbit_data", "</orbit-data", "</orbit_data").Replace(text)
}

func cut(text string, limit int) (string, bool) {
	if utf8.RuneCountInString(text) <= limit {
		return text, false
	}
	return string([]rune(text)[:limit]), true
}

// pageRunPrompt is the run's text, read as its driver: what the comment is about, the anchored text, the thread so
// far, the page as Markdown and the instruction (the driver's newest comment of the run). Also the page's title.
func (s *Service) pageRunPrompt(ctx context.Context, runID id.ID, row *pageRunRow) (string, string, error) {
	store := pagecomments.NewStore(s.db)
	thread, title, err := store.AgentThread(ctx, row.workspaceID, row.pageID, row.threadID, row.driver)
	if err != nil {
		return "", "", err
	}
	var blocks []any
	var anchor doc.Anchor
	if _, err := collab.Of(s.db).ReadDoc(ctx, collab.PageKey(row.pageID), func(d *ygo.Doc) {
		blocks = doc.DocToBlocks(d)
		anchor = doc.AnchorOf(d, row.threadID.String())
	}); err != nil {
		return "", "", err
	}
	names := map[id.ID]string{}
	nameOf := func(userID id.ID) string {
		if name, ok := names[userID]; ok {
			return name
		}
		var name string
		if err := s.db.Pool().QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", userID).
			Scan(&name); err != nil || name == "" {
			name = "Someone"
		}
		names[userID] = name
		return name
	}
	driver := nameOf(row.driver)
	var lines []string
	instruction := ""
	for _, comment := range thread.Comments {
		if comment.DeletedAt != nil {
			continue
		}
		text := comment.BodyText
		if comment.Markdown != nil {
			text = *comment.Markdown
		}
		text, _ = cut(strings.TrimSpace(text), threadLineChars)
		who := nameOf(comment.AuthorID)
		if comment.AuthorID == row.agent {
			who += " (you)"
		}
		lines = append(lines, who+": "+text)
		if row.commentID != nil && comment.ID == *row.commentID {
			instruction = text
		}
	}
	for _, suggestion := range thread.Suggestions {
		lines = append(lines, fmt.Sprintf("(your suggested edit, %s: replace the commented text with %q)",
			suggestion.Status, suggestion.NewText))
	}
	selected := anchor.Text
	if anchor.Blocks == 0 {
		selected = thread.Quote
	}
	markdown := doc.BlocksToMarkdown(blocks, doc.KeepLinks{})
	markdown, longer := cut(markdown, pageMarkdownChars)
	if longer {
		markdown += "\n[… the page is longer: read the rest with your page tools]"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (the driver of this run) asked you in a comment thread on the Docs page “%s” (page id %s, "+
		"thread id %s). This is a doc comment, not a chat: your final answer becomes your reply in the thread, for "+
		"everyone who reads the page. Answer the instruction directly and briefly in Markdown (a small table is fine); "+
		"do not post it anywhere else.\n", driver, strings.ReplaceAll(title, "\n", " "), row.pageID, row.threadID)
	switch {
	case anchor.Blocks == 1:
		b.WriteString("To change the commented text, call suggest_doc_edit with the whole replacement for it (plain " +
			"text, one paragraph) and say in one line what you changed. A person who may edit the page accepts or " +
			"rejects it. Never change the page any other way for this comment.\n")
	case anchor.Blocks > 1:
		b.WriteString("The commented text spans several blocks, so suggest_doc_edit cannot replace it: give new text " +
			"in your answer. Never change the page any other way for this comment.\n")
	default:
		b.WriteString("The comment is on the whole page (no text is commented), so suggest_doc_edit cannot be used: " +
			"give new text in your answer. Never change the page any other way for this comment.\n")
	}
	if selected != "" {
		fmt.Fprintf(&b, "\n<orbit-data source=\"commented text\">\n%s\n</orbit-data>\n", dataText(selected))
	}
	fmt.Fprintf(&b, "\n<orbit-data source=\"comment thread\">\n%s\n</orbit-data>\n", dataText(strings.Join(lines, "\n")))
	fmt.Fprintf(&b, "\n<orbit-data source=\"page %s\">\n%s\n</orbit-data>\n", row.pageID, dataText(markdown))
	if instruction != "" {
		fmt.Fprintf(&b, "\n%s's instruction (their comment):\n%s", driver, instruction)
	}
	return b.String(), title, nil
}

// pageRunsReported: a thread that is idle or waits for an answer ends its running page runs.
func pageRunsReported(ctx context.Context, database *db.Database, threadKey id.ID, status string) error {
	if status != threadIdle && status != threadWaiting {
		return nil
	}
	_, err := database.Pool().ExecContext(ctx, "UPDATE agent_page_runs SET status = 'done', finished_at = $1 "+
		"WHERE thread_key = $2 AND status = 'running'", timestamp.Now(), threadKey)
	return err
}

// writePageComment writes the run's reply in its thread as the agent: the first call creates it, later calls
// replace its text. final: the answer (it mentions the driver, who is notified).
func (s *Service) writePageComment(ctx context.Context, runID id.ID, body string, final bool) (id.ID, error) {
	var resultComment *id.ID
	row, err := loadPageRun(ctx, s.db.Pool(), runID)
	if err != nil {
		return id.ID{}, err
	}
	if row == nil {
		return id.ID{}, errRunNotFound
	}
	if row.status == "queued" {
		return id.ID{}, errRunNotStarted
	}
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT result_comment_id FROM agent_page_runs WHERE id = $1", runID).
		Scan(&resultComment); err != nil {
		return id.ID{}, err
	}
	commentID, err := pagecomments.NewStore(s.db).WriteAgentReply(ctx, row.workspaceID, row.pageID, row.threadID,
		row.agent, row.driver, resultComment, body, final, "agent-page-run:"+runID.String(), timestamp.Now())
	if err != nil {
		return id.ID{}, err
	}
	if resultComment == nil || *resultComment != commentID {
		if _, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_page_runs SET result_comment_id = $1 WHERE id = $2",
			commentID, runID); err != nil {
			return id.ID{}, err
		}
	}
	return commentID, nil
}

type pageCommentBody struct {
	Body string `json:"body"`
	// Final: the run's answer (the driver is mentioned, so notified).
	Final bool `json:"final" default:""`
}

func (s *Service) writePageCommentRoute(c *httpx.Ctx) error {
	var body pageCommentBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	runID, err := pathID(c, "run_id")
	if err != nil {
		return err
	}
	commentID, err := s.writePageComment(c.Context(), runID, body.Body, body.Final)
	switch {
	case err == nil:
		return c.OK(map[string]any{"comment_id": commentID})
	case errors.Is(err, errRunNotFound), errors.Is(err, pagecomments.ErrPageNotFound),
		errors.Is(err, pagecomments.ErrNotFound):
		return apiError(http.StatusNotFound, "not_found", "The page, the comment thread or the run is gone.")
	case errors.Is(err, errRunNotStarted):
		return apiError(http.StatusUnprocessableEntity, "agent_comment_failed", "The run has not started.")
	}
	slog.Warn("agent page comment", "error", err.Error())
	return unavailable(nil)
}

type suggestionBody struct {
	Replacement string `json:"replacement"`
	Rationale   string `json:"rationale" default:""`
}

// suggestDocEdit stores the run's suggested replacement of its thread's anchored text, as it is in the live document
// now. A refusal is a sentence for the model.
func (s *Service) suggestDocEdit(ctx context.Context, runID id.ID, replacement, rationale string) (*pagecomments.Suggestion, string, error) {
	row, err := loadPageRun(ctx, s.db.Pool(), runID)
	if err != nil {
		return nil, "", err
	}
	if row == nil || row.status == "queued" || row.status == "cancelled" {
		return nil, "This run has no doc comment thread to suggest an edit in.", nil
	}
	store := pagecomments.NewStore(s.db)
	anchor, err := store.Anchor(ctx, row.pageID, row.threadID)
	if err != nil {
		return nil, "", err
	}
	switch {
	case anchor.Blocks == 0:
		return nil, "The commented text is not in the page (the comment is on the whole page, or the text was " +
			"deleted): give the new text in your answer instead.", nil
	case anchor.Blocks > 1:
		return nil, "The commented text spans several blocks; suggest_doc_edit replaces text inside one block only. " +
			"Give the new text in your answer instead.", nil
	case doc.SameText(anchor.Text, replacement):
		return nil, "The replacement is the same as the commented text.", nil
	}
	// The run's reply comes first in the thread, the suggestion under it: the reply exists before the suggestion.
	var reply *id.ID
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT result_comment_id FROM agent_page_runs WHERE id = $1", runID).
		Scan(&reply); err != nil {
		return nil, "", err
	}
	if reply == nil {
		if _, err := s.writePageComment(ctx, runID, "…", false); err != nil && !errors.Is(err, pagecomments.ErrPageNotFound) &&
			!errors.Is(err, pagecomments.ErrNotFound) {
			return nil, "", err
		}
	}
	suggestion, err := store.AddSuggestion(ctx, row.workspaceID, row.pageID, row.threadID, runID, row.agent, row.driver,
		anchor.Text, replacement, rationale, "agent-page-run:"+runID.String(), timestamp.Now())
	var invalid *pagecomments.InvalidError
	switch {
	case errors.As(err, &invalid):
		return nil, "The replacement must have text and at most 10000 characters.", nil
	case errors.Is(err, pagecomments.ErrPageLocked):
		return nil, "The page is locked, so nobody can accept an edit now. Say so in your answer.", nil
	case errors.Is(err, pagecomments.ErrPageNotFound), errors.Is(err, pagecomments.ErrNotFound):
		return nil, "The page or the comment thread is gone.", nil
	case err != nil:
		return nil, "", err
	}
	return &suggestion, "", nil
}

func (s *Service) suggestDocEditRoute(c *httpx.Ctx) error {
	var body suggestionBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	runID, err := pathID(c, "run_id")
	if err != nil {
		return err
	}
	suggestion, refusal, err := s.suggestDocEdit(c.Context(), runID, body.Replacement, body.Rationale)
	if err != nil {
		slog.Warn("agent doc suggestion", "error", err.Error())
		return unavailable(nil)
	}
	if refusal != "" {
		return apiError(http.StatusUnprocessableEntity, "suggestion_refused", refusal)
	}
	return c.OK(map[string]any{"suggestion_id": suggestion.ID, "old_text": suggestion.OldText})
}
