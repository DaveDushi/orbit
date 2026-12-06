package agent

// The agent's long-term memory (Rust agent/memory.rs): per workspace and agent a team memory, and per person a
// private one. Each is a log of one-line memories (positions 0, 1, 2, …) and a binary tree of one-line summaries over
// aligned blocks that is only a cache of the log. A run reads the "wake view": recent memories word for word, older
// ones as coarser summaries. Design: .ai/agent-design.md, "Memory".

import (
	"context"
	"database/sql"
	"errors"
	"math/bits"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	memoryMaxBytes    = 280
	memoryMaxCount    = 20_000
	memoryClaimMs     = 10 * 60 * 1_000
	memoryMaxWake     = 80_000
	memoryMaxWakeLine = 400
)

var (
	errMemoryNotFound  = errors.New("not found")
	errMemoryForbidden = errors.New("forbidden")
	errMemoryFull      = errors.New("the memory is full")
)

// memoryPlace is whose memory a request is about: one agent's (nil: the default agent) in one workspace.
type memoryPlace struct {
	workspaceID id.ID
	agent       *id.ID
}

type block struct{ lo, size uint64 }

// tiles splits [0, total) into aligned power-of-two blocks, oldest first (Rust tiles).
func tiles(total uint64, alpha float64) []block {
	var found []block
	start := uint64(1)
	if total > 1 {
		start = 1 << bits.Len64(total-1)
	}
	todo := []block{{0, start}}
	for len(todo) > 0 {
		b := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if b.lo >= total {
			continue
		}
		tooBig := float64(b.size) > alpha*float64(total-b.lo)
		if b.size > 1 && (b.lo+b.size > total || tooBig) {
			half := b.size / 2
			todo = append(todo, block{b.lo + half, half}, block{b.lo, half})
		} else {
			found = append(found, b)
		}
	}
	return found
}

// cover is the blocks of a wake view with at most lines lines (at least one), oldest first (Rust cover).
func cover(total, lines uint64) []block {
	lines = max(lines, 1)
	if total <= lines {
		out := make([]block, total)
		for p := range total {
			out[p] = block{p, 1}
		}
		return out
	}
	low, high := 0.0, 1.0
	fewest := uint64(bits.OnesCount64(total))
	for uint64(len(tiles(total, high))) > max(lines, fewest) {
		high *= 2
	}
	for range 50 {
		middle := low/2 + high/2
		if uint64(len(tiles(total, middle))) > lines {
			low = middle
		} else {
			high = middle
		}
	}
	blocks := tiles(total, high)
	for uint64(len(blocks)) < lines {
		index := -1
		for i := len(blocks) - 1; i >= 0; i-- {
			if blocks[i].size > 1 {
				index = i
				break
			}
		}
		if index < 0 {
			break
		}
		b := blocks[index]
		blocks = slices.Replace(blocks, index, index+1, block{b.lo, b.size / 2}, block{b.lo + b.size/2, b.size / 2})
	}
	return blocks
}

// summaryState is what the store knows about one block's summary: written (empty when every memory under it is
// deleted) or claimed until a time.
type summaryState struct {
	written bool
	empty   bool
	until   int64
}

type dueBlock struct {
	lo, size uint64
	empty    bool
}

// dueBlocks is the blocks that are due, smallest first, then oldest (Rust due).
func dueBlocks(total uint64, summaries map[block]summaryState, deleted map[uint64]bool, now int64) []dueBlock {
	half := func(lo, size uint64) (exists, empty bool) {
		if size == 1 {
			return true, deleted[lo]
		}
		state, ok := summaries[block{lo, size}]
		if ok && state.written {
			return true, state.empty
		}
		return false, false
	}
	var found []dueBlock
	for size := uint64(2); size <= total; size *= 2 {
		for index := range total / size {
			lo := index * size
			if state, ok := summaries[block{lo, size}]; ok && (state.written || state.until > now) {
				continue
			}
			firstExists, firstEmpty := half(lo, size/2)
			secondExists, secondEmpty := half(lo+size/2, size/2)
			if firstExists && secondExists {
				found = append(found, dueBlock{lo, size, firstEmpty && secondEmpty})
			}
		}
	}
	return found
}

// parseBlock is #lo-hi (inclusive) as a block; only an aligned power of two of at least two memories.
func parseBlock(value string) (block, bool) {
	loText, hiText, ok := strings.Cut(strings.TrimLeft(value, "#"), "-")
	if !ok {
		return block{}, false
	}
	lo, err1 := parseU64(loText)
	hi, err2 := parseU64(hiText)
	if err1 != nil || err2 != nil || hi < lo || hi-lo == ^uint64(0) {
		return block{}, false
	}
	size := hi - lo + 1
	if size < 2 || size&(size-1) != 0 || lo%size != 0 {
		return block{}, false
	}
	return block{lo, size}, true
}

// MemoryLine is one line of memory: a memory (lo == hi) or the summary of #lo-hi.
type MemoryLine struct {
	Lo         uint64            `json:"lo"`
	Hi         uint64            `json:"hi"`
	Body       string            `json:"body"`
	AuthorName *string           `json:"author_name"`
	CreatedAt  *timestamp.Millis `json:"created_at"`
}

func (l MemoryLine) render() string {
	if l.Lo == l.Hi {
		date := ""
		if l.CreatedAt != nil {
			date = l.CreatedAt.String()[:10]
		}
		author := "someone"
		if l.AuthorName != nil {
			author = *l.AuthorName
		}
		return "#" + u64Text(l.Lo) + " (" + date + ", " + author + ") " + l.Body
	}
	return "#" + u64Text(l.Lo) + "-" + u64Text(l.Hi) + " " + l.Body
}

func checkLine(body string) (string, error) {
	body = strings.TrimSpace(body)
	switch {
	case body == "":
		return "", errInvalid("A memory needs text.")
	case strings.ContainsAny(body, "\n\r"):
		return "", errInvalid("A memory is one line: join the lines, or note them one by one.")
	case len(body) > memoryMaxBytes:
		return "", errInvalid("A memory has at most 280 bytes (accented letters count 2): make it shorter.")
	}
	return body, nil
}

// MemorySource is where a memory came from: a chat thread or a DM's main list.
type MemorySource struct {
	ConversationID *id.ID `json:"conversation_id"`
	RootMessageID  *id.ID `json:"root_message_id"`
}

// MemoryDue is a block the caller is asked to summarize. Only the holder of claim can save it.
type MemoryDue struct {
	Lo        uint64       `json:"lo"`
	Hi        uint64       `json:"hi"`
	Claim     string       `json:"claim"`
	Halves    []MemoryLine `json:"halves"`
	Remaining int          `json:"remaining"`
}

type memoryNoted struct {
	Position uint64     `json:"position"`
	Due      *MemoryDue `json:"due"`
}

type memorySummarized struct {
	Saved bool       `json:"saved"`
	Due   *MemoryDue `json:"due"`
}

type memoryWake struct {
	Total uint64       `json:"total"`
	Lines []MemoryLine `json:"lines"`
	Text  string       `json:"text"`
}

type memoryItem struct {
	Position   uint64           `json:"position"`
	Body       string           `json:"body"`
	AuthorID   *string          `json:"author_id"`
	AuthorName *string          `json:"author_name"`
	CreatedAt  timestamp.Millis `json:"created_at"`
	Source     *MemorySource    `json:"source"`
}

type memoryPage struct {
	Items      []memoryItem `json:"items"`
	NextBefore *uint64      `json:"next_before"`
	CanDelete  bool         `json:"can_delete"`
}

// findScope is the scope's id and size; "" when nothing was noted in it yet.
func findScope(ctx context.Context, q db.Querier, place memoryPlace, owner *id.ID) (string, uint64, error) {
	var (
		scopeID string
		size    int64
	)
	err := q.QueryRowContext(ctx, "SELECT id, size FROM agent_memory_scopes WHERE workspace_id = $1 "+
		"AND owner_user_id IS NOT DISTINCT FROM $2 AND agent_user_id IS NOT DISTINCT FROM $3",
		place.workspaceID, owner, place.agent).Scan(&scopeID, &size)
	if isNoRows(err) {
		return "", 0, nil
	}
	return scopeID, uint64(max(size, 0)), err
}

// memoryMember is the caller as a member, and the scope's owner (nil for the team memory). Outsiders: not found.
func memoryMember(ctx context.Context, q db.Querier, workspaceID, userID id.ID, private bool) (*policy.Actor, *id.ID, error) {
	actor, err := access.Actor(ctx, q, workspaceID, userID)
	if err != nil {
		return nil, nil, err
	}
	if actor == nil {
		return nil, nil, errMemoryNotFound
	}
	if private {
		return actor, &userID, nil
	}
	return actor, nil, nil
}

// canDeleteMemory is Rust Actor::can_delete_agent_memory.
func canDeleteMemory(actor *policy.Actor, owner *id.ID) bool {
	if owner != nil {
		return actor.UserID == *owner
	}
	return actor.Can(policy.AgentMemoryManage)
}

func treeState(ctx context.Context, q db.Querier, scopeID string) (map[block]summaryState, map[uint64]bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT lo, size, body, claimed_until FROM agent_memory_summaries WHERE scope_id = $1", scopeID)
	if err != nil {
		return nil, nil, err
	}
	summaries := map[block]summaryState{}
	for rows.Next() {
		var (
			lo, size int64
			body     sql.NullString
			until    sql.NullInt64
		)
		if err := rows.Scan(&lo, &size, &body, &until); err != nil {
			rows.Close()
			return nil, nil, err
		}
		key := block{uint64(max(lo, 0)), uint64(max(size, 0))}
		if body.Valid {
			summaries[key] = summaryState{written: true, empty: body.String == ""}
		} else {
			summaries[key] = summaryState{until: until.Int64}
		}
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	deleted := map[uint64]bool{}
	rows, err = q.QueryContext(ctx, "SELECT position FROM agent_memories WHERE scope_id = $1 AND deleted_at IS NOT NULL", scopeID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var position int64
		if err := rows.Scan(&position); err != nil {
			return nil, nil, err
		}
		deleted[uint64(max(position, 0))] = true
	}
	return summaries, deleted, rows.Err()
}

// claimNext claims the next due block for userID, after giving fully deleted blocks their empty summary.
func claimNext(ctx context.Context, q db.Querier, scopeID string, total uint64, userID id.ID) (*MemoryDue, error) {
	now := timestamp.Now().Int64()
	for {
		summaries, deleted, err := treeState(ctx, q, scopeID)
		if err != nil {
			return nil, err
		}
		blocks := dueBlocks(total, summaries, deleted, now)
		emptied := false
		for _, b := range blocks {
			if b.empty {
				empty := ""
				if err := upsertSummary(ctx, q, scopeID, b.lo, b.size, &empty, nil, nil, now); err != nil {
					return nil, err
				}
				emptied = true
			}
		}
		if emptied {
			continue // parents of these blocks may be due now
		}
		if len(blocks) == 0 {
			return nil, nil
		}
		b := blocks[0]
		claim := identity.GenerateOpaqueToken()
		if err := upsertSummary(ctx, q, scopeID, b.lo, b.size, nil, &claim, &userID, now); err != nil {
			return nil, err
		}
		half := b.size / 2
		halves, err := newMemoryReader(scopeID).halves(ctx, q, []block{{b.lo, half}, {b.lo + half, half}})
		if err != nil {
			return nil, err
		}
		return &MemoryDue{Lo: b.lo, Hi: b.lo + b.size - 1, Claim: claim, Halves: halves, Remaining: len(blocks) - 1}, nil
	}
}

func upsertSummary(ctx context.Context, q db.Querier, scopeID string, lo, size uint64, body, claim *string,
	author *id.ID, now int64) error {
	var claimedUntil *int64
	if claim != nil {
		until := now + memoryClaimMs
		claimedUntil = &until
	}
	_, err := q.ExecContext(ctx, "INSERT INTO agent_memory_summaries (scope_id, lo, size, body, claim, claimed_until, "+
		"author_id, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (scope_id, lo, size) DO UPDATE "+
		"SET body = $4, claim = $5, claimed_until = $6, author_id = $7, created_at = $8",
		scopeID, int64(lo), int64(size), body, claim, claimedUntil, author, now)
	return err
}

// memoryReader reads memories and summaries of one scope, with a cache.
type memoryReader struct {
	scopeID string
	// nil value: deleted or missing.
	memories map[uint64]*MemoryLine
	// nil value: no written summary.
	summaries map[block]*string
}

func newMemoryReader(scopeID string) *memoryReader {
	return &memoryReader{scopeID: scopeID, memories: map[uint64]*MemoryLine{}, summaries: map[block]*string{}}
}

func (r *memoryReader) loadSummaries(ctx context.Context, q db.Querier, blocks []block) error {
	var missing []block
	for _, b := range blocks {
		if _, ok := r.summaries[b]; b.size > 1 && !ok {
			missing = append(missing, b)
		}
	}
	for chunk := range slices.Chunk(missing, 100) {
		query := db.NewSqlBuilder("SELECT lo, size, body FROM agent_memory_summaries WHERE body IS NOT NULL AND scope_id = ")
		query.PushBind(r.scopeID).Push(" AND (")
		for i, b := range chunk {
			if i == 0 {
				query.Push("(lo = ")
			} else {
				query.Push(" OR (lo = ")
			}
			query.PushBind(int64(b.lo)).Push(" AND size = ").PushBind(int64(b.size)).Push(")")
		}
		query.Push(")")
		for _, b := range chunk {
			r.summaries[b] = nil
		}
		rows, err := q.QueryContext(ctx, query.SQL(), query.Args()...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				lo, size int64
				body     string
			)
			if err := rows.Scan(&lo, &size, &body); err != nil {
				rows.Close()
				return err
			}
			r.summaries[block{uint64(lo), uint64(size)}] = &body
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (r *memoryReader) loadMemories(ctx context.Context, q db.Querier, positions []uint64) error {
	var missing []uint64
	for _, p := range positions {
		if _, ok := r.memories[p]; !ok {
			missing = append(missing, p)
		}
	}
	for chunk := range slices.Chunk(missing, 200) {
		query := db.NewSqlBuilder("SELECT m.position, m.body, m.deleted_at, m.created_at, u.display_name " +
			"FROM agent_memories m LEFT JOIN users u ON u.id = m.author_id WHERE m.scope_id = ")
		query.PushBind(r.scopeID).Push(" AND m.position IN (")
		list := query.Separated(", ")
		for _, p := range chunk {
			list.PushBind(int64(p))
		}
		query.Push(")")
		for _, p := range chunk {
			r.memories[p] = nil
		}
		rows, err := q.QueryContext(ctx, query.SQL(), query.Args()...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				position, createdAt int64
				body                string
				deletedAt           sql.NullInt64
				name                sql.NullString
			)
			if err := rows.Scan(&position, &body, &deletedAt, &createdAt, &name); err != nil {
				rows.Close()
				return err
			}
			if deletedAt.Valid {
				continue
			}
			at := timestamp.Millis(createdAt)
			r.memories[uint64(position)] = &MemoryLine{Lo: uint64(position), Hi: uint64(position), Body: body,
				AuthorName: nullString(name), CreatedAt: &at}
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

// lines is the lines for blocks, oldest first. A block without a summary shows as its halves; a deleted memory and
// an empty summary show as nothing.
func (r *memoryReader) lines(ctx context.Context, q db.Querier, blocks []block) ([]MemoryLine, error) {
	blocks = slices.Clone(blocks)
	for {
		if err := r.loadSummaries(ctx, q, blocks); err != nil {
			return nil, err
		}
		split := false
		next := make([]block, 0, len(blocks))
		for _, b := range blocks {
			if summary, ok := r.summaries[b]; b.size > 1 && ok && summary == nil {
				next = append(next, block{b.lo, b.size / 2}, block{b.lo + b.size/2, b.size / 2})
				split = true
			} else {
				next = append(next, b)
			}
		}
		blocks = next
		if !split {
			break
		}
	}
	var positions []uint64
	for _, b := range blocks {
		if b.size == 1 {
			positions = append(positions, b.lo)
		}
	}
	if err := r.loadMemories(ctx, q, positions); err != nil {
		return nil, err
	}
	out := []MemoryLine{}
	for _, b := range blocks {
		if b.size == 1 {
			if line := r.memories[b.lo]; line != nil {
				out = append(out, *line)
			}
			continue
		}
		if body := r.summaries[b]; body != nil && *body != "" {
			out = append(out, MemoryLine{Lo: b.lo, Hi: b.lo + b.size - 1, Body: *body})
		}
	}
	return out, nil
}

// halves is one line per half, with "(deleted)" for empty halves.
func (r *memoryReader) halves(ctx context.Context, q db.Querier, halves []block) ([]MemoryLine, error) {
	found := []MemoryLine{}
	for _, h := range halves {
		lines, err := r.lines(ctx, q, []block{h})
		if err != nil {
			return nil, err
		}
		if len(lines) == 0 {
			found = append(found, MemoryLine{Lo: h.lo, Hi: h.lo + h.size - 1, Body: "(deleted)"})
		} else {
			found = append(found, lines...)
		}
	}
	return found, nil
}

func (s *Service) memoryNote(ctx context.Context, place memoryPlace, userID id.ID, private bool, body string,
	source MemorySource) (*memoryNoted, error) {
	body, err := checkLine(body)
	if err != nil {
		return nil, err
	}
	now := timestamp.Now().Int64()
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, owner, err := memoryMember(ctx, tx, place.workspaceID, userID, private)
	if err != nil {
		return nil, err
	}
	if source.ConversationID != nil {
		var found string
		err := tx.QueryRowContext(ctx, "SELECT id FROM chat_conversations WHERE id = $1 AND workspace_id = $2",
			*source.ConversationID, place.workspaceID).Scan(&found)
		if isNoRows(err) {
			return nil, errInvalid("The source conversation is unknown.")
		}
		if err != nil {
			return nil, err
		}
	}
	if source.RootMessageID != nil {
		var found string
		err := tx.QueryRowContext(ctx, "SELECT id FROM chat_messages WHERE id = $1 AND conversation_id = $2",
			*source.RootMessageID, source.ConversationID).Scan(&found)
		if isNoRows(err) {
			return nil, errInvalid("The source thread is unknown.")
		}
		if err != nil {
			return nil, err
		}
	}
	scopeID, _, err := findScope(ctx, tx, place, owner)
	if err != nil {
		return nil, err
	}
	if scopeID == "" {
		scopeID = id.New().String()
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_memory_scopes (id, workspace_id, owner_user_id, "+
			"agent_user_id, size, created_at) VALUES ($1, $2, $3, $4, 0, $5)", scopeID, place.workspaceID, owner,
			place.agent, now); err != nil {
			return nil, err
		}
	}
	var size int64
	if err := tx.QueryRowContext(ctx, "UPDATE agent_memory_scopes SET size = size + 1 WHERE id = $1 RETURNING size",
		scopeID).Scan(&size); err != nil {
		return nil, err
	}
	if size > memoryMaxCount {
		return nil, errMemoryFull
	}
	position := size - 1
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_memories (scope_id, position, body, author_id, "+
		"source_conversation_id, source_root_message_id, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
		scopeID, position, body, userID, source.ConversationID, source.RootMessageID, now); err != nil {
		return nil, err
	}
	due, err := claimNext(ctx, tx, scopeID, uint64(size), userID)
	if err != nil {
		return nil, err
	}
	return &memoryNoted{Position: uint64(position), Due: due}, tx.Commit()
}

func (s *Service) memorySummarize(ctx context.Context, place memoryPlace, userID id.ID, private bool, b block, claim,
	body string) (*memorySummarized, error) {
	body, err := checkLine(body)
	if err != nil {
		return nil, err
	}
	now := timestamp.Now().Int64()
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	_, owner, err := memoryMember(ctx, tx, place.workspaceID, userID, private)
	if err != nil {
		return nil, err
	}
	scopeID, total, err := findScope(ctx, tx, place, owner)
	if err != nil {
		return nil, err
	}
	if scopeID == "" {
		return nil, errMemoryNotFound
	}
	result, err := tx.ExecContext(ctx, "UPDATE agent_memory_summaries SET body = $1, claim = NULL, claimed_until = NULL, "+
		"author_id = $2, created_at = $3 WHERE scope_id = $4 AND lo = $5 AND size = $6 AND claim = $7 AND body IS NULL",
		body, userID, now, scopeID, int64(b.lo), int64(b.size), claim)
	if err != nil {
		return nil, err
	}
	saved, _ := result.RowsAffected()
	due, err := claimNext(ctx, tx, scopeID, total, userID)
	if err != nil {
		return nil, err
	}
	return &memorySummarized{Saved: saved == 1, Due: due}, tx.Commit()
}

func (s *Service) memoryWake(ctx context.Context, place memoryPlace, userID id.ID, private bool, bytes uint64) (*memoryWake, error) {
	bytes = min(bytes, memoryMaxWake)
	q := s.db.Pool()
	_, owner, err := memoryMember(ctx, q, place.workspaceID, userID, private)
	if err != nil {
		return nil, err
	}
	scopeID, total, err := findScope(ctx, q, place, owner)
	if err != nil {
		return nil, err
	}
	if scopeID == "" {
		return &memoryWake{Lines: []MemoryLine{}}, nil
	}
	reader := newMemoryReader(scopeID)
	size := func(lines []MemoryLine) uint64 {
		n := uint64(0)
		for _, line := range lines {
			n += uint64(len(line.render())) + 1
		}
		return n
	}
	low, high := uint64(0), min(total, memoryMaxWakeLine)
	best := []MemoryLine{}
	for low < high {
		middle := low + (high-low+1)/2
		lines, err := reader.lines(ctx, q, cover(total, middle))
		if err != nil {
			return nil, err
		}
		if size(lines) <= bytes {
			best, low = lines, middle
		} else {
			high = middle - 1
		}
	}
	rendered := make([]string, len(best))
	for i, line := range best {
		rendered[i] = line.render()
	}
	return &memoryWake{Total: total, Lines: best, Text: strings.Join(rendered, "\n")}, nil
}

func (s *Service) memoryZoom(ctx context.Context, place memoryPlace, userID id.ID, private bool, b block) ([]MemoryLine, error) {
	q := s.db.Pool()
	_, owner, err := memoryMember(ctx, q, place.workspaceID, userID, private)
	if err != nil {
		return nil, err
	}
	scopeID, total, err := findScope(ctx, q, place, owner)
	if err != nil {
		return nil, err
	}
	if scopeID == "" || b.lo+b.size > total {
		return nil, errMemoryNotFound
	}
	half := b.size / 2
	return newMemoryReader(scopeID).halves(ctx, q, []block{{b.lo, half}, {b.lo + half, half}})
}

func (s *Service) memoryList(ctx context.Context, place memoryPlace, userID id.ID, private bool, query string,
	before *uint64, limit uint64) (*memoryPage, error) {
	q := s.db.Pool()
	actor, owner, err := memoryMember(ctx, q, place.workspaceID, userID, private)
	if err != nil {
		return nil, err
	}
	page := &memoryPage{Items: []memoryItem{}, CanDelete: canDeleteMemory(actor, owner)}
	scopeID, _, err := findScope(ctx, q, place, owner)
	if err != nil || scopeID == "" {
		return page, err
	}
	limit = min(max(limit, 1), 100)
	sqlQuery := db.NewSqlBuilder("SELECT m.position, m.body, m.author_id, u.display_name, m.source_conversation_id, " +
		"m.source_root_message_id, m.created_at FROM agent_memories m LEFT JOIN users u ON u.id = m.author_id " +
		"WHERE m.deleted_at IS NULL AND m.scope_id = ")
	sqlQuery.PushBind(scopeID)
	if before != nil {
		sqlQuery.Push(" AND m.position < ").PushBind(int64(min(*before, uint64(1<<63-1))))
	}
	words := strings.Fields(query)
	if len(words) > 8 {
		words = words[:8]
	}
	for _, word := range words {
		escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(word)
		sqlQuery.Push(" AND lower(m.body) LIKE lower(").PushBind("%" + escaped + "%").Push(`) ESCAPE '\'`)
	}
	sqlQuery.Push(" ORDER BY m.position DESC LIMIT ").PushBind(int64(limit + 1))
	rows, err := q.QueryContext(ctx, sqlQuery.SQL(), sqlQuery.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	count := uint64(0)
	for rows.Next() {
		var (
			item                 memoryItem
			position, createdAt  int64
			authorID, name       sql.NullString
			conversation, rootID sql.NullString
		)
		if err := rows.Scan(&position, &item.Body, &authorID, &name, &conversation, &rootID, &createdAt); err != nil {
			return nil, err
		}
		count++
		if count > limit {
			continue
		}
		item.Position, item.AuthorID, item.AuthorName = uint64(position), nullString(authorID), nullString(name)
		item.CreatedAt = timestamp.Millis(createdAt)
		if conversationID, err := id.Parse(conversation.String); err == nil {
			item.Source = &MemorySource{ConversationID: &conversationID}
			if root, err := id.Parse(rootID.String); err == nil {
				item.Source.RootMessageID = &root
			}
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if count > limit && len(page.Items) > 0 {
		last := page.Items[len(page.Items)-1].Position
		page.NextBefore = &last
	}
	return page, nil
}

func (s *Service) memoryDelete(ctx context.Context, place memoryPlace, userID id.ID, private bool, position uint64) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, owner, err := memoryMember(ctx, tx, place.workspaceID, userID, private)
	if err != nil {
		return err
	}
	if !canDeleteMemory(actor, owner) {
		return errMemoryForbidden
	}
	scopeID, _, err := findScope(ctx, tx, place, owner)
	if err != nil {
		return err
	}
	if scopeID == "" {
		return errMemoryNotFound
	}
	signed := int64(min(position, uint64(1<<63-1)))
	result, err := tx.ExecContext(ctx, "UPDATE agent_memories SET body = '', deleted_at = $1, deleted_by = $2 "+
		"WHERE scope_id = $3 AND position = $4 AND deleted_at IS NULL", timestamp.Now(), userID, scopeID, signed)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return errMemoryNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_memory_summaries WHERE scope_id = $1 AND lo <= $2 "+
		"AND lo + size > $2", scopeID, signed); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) memoryForget(ctx context.Context, place memoryPlace, userID id.ID, private bool, b block) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, owner, err := memoryMember(ctx, tx, place.workspaceID, userID, private)
	if err != nil {
		return err
	}
	if !canDeleteMemory(actor, owner) {
		return errMemoryForbidden
	}
	scopeID, _, err := findScope(ctx, tx, place, owner)
	if err != nil {
		return err
	}
	if scopeID == "" {
		return errMemoryNotFound
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM agent_memory_summaries WHERE scope_id = $1 AND lo <= $2 "+
		"AND lo + size >= $3", scopeID, int64(b.lo), int64(b.lo+b.size))
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return errMemoryNotFound
	}
	return tx.Commit()
}

// DropPrivateMemory deletes a person's private memory in a workspace they leave, in the removal's transaction.
func DropPrivateMemory(ctx context.Context, tx *sql.Tx, workspaceID, userID id.ID) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM agent_memory_scopes WHERE workspace_id = $1 AND owner_user_id = $2",
		workspaceID, userID)
	return err
}
