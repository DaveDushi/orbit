// Package siri (Fork) serves the iPhone app's Siri extension (.ai/carplay.md): the people and channels a spoken name
// can mean, and the unread messages that Siri reads out. The extension sends and marks read through the chat routes
// (open DM, send, read), so only these two reads are new. Both act as the signed-in person: a name finds only people
// of the workspace the caller can message and channels the caller is a member of, and the unread list holds only
// the caller's conversations. No message text goes to the log.
package siri

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/push"
	"github.com/coollabsio/orbit/server/internal/session"
)

const (
	// The most candidates Siri gets for one name: it reads them out to choose from.
	maxRecipients = 8
	// The longest spoken name taken, in characters.
	maxNameChars = 100
	// The unread messages Siri gets by default and at most.
	defaultUnread, maxUnread = 10, 25
	// Conversations with unread messages that one list looks into, and messages it takes from each.
	maxUnreadConversations, perConversation = 30, 10
)

type routes struct {
	auth     *session.Authenticator
	database *db.Database
	chat     *chat.Store
}

// Register adds the Siri routes.
func Register(r *httpx.Router, auth *session.Authenticator, database *db.Database) {
	h := &routes{auth: auth, database: database, chat: chat.NewStore(database)}
	const ws = "/api/v1/workspaces/{workspace_id}"
	r.Handle("GET "+ws+"/siri/recipients", h.recipients)
	r.Handle("GET "+ws+"/siri/unread", h.unread)
}

func notFound() error {
	return httpx.NewError(http.StatusNotFound, "not_found", "Not found", "The workspace was not found.")
}

// enter is the signed-in member of the workspace in the path; 404 for a workspace the caller is not in.
func (h *routes) enter(c *httpx.Ctx) (id.ID, *policy.Actor, error) {
	s, err := h.auth.Require(c)
	if err != nil {
		return id.ID{}, nil, err
	}
	workspaceID, err := id.Parse(c.Path("workspace_id"))
	if err != nil {
		return id.ID{}, nil, notFound()
	}
	actor, err := access.ChatActor(c.Context(), h.database.Pool(), workspaceID, s.User.ID)
	if err != nil {
		return id.ID{}, nil, httpx.Internal(err)
	}
	if actor == nil {
		return id.ID{}, nil, notFound()
	}
	return workspaceID, actor, nil
}

// Recipient is a person or a channel a spoken name can mean.
type Recipient struct {
	// "person" (ID is the user) or "channel" (ID is the conversation).
	Kind string `json:"kind"`
	ID   id.ID  `json:"id"`
	Name string `json:"name"`
	// The person's picture, as a path of the app; nil without one, and for a channel.
	AvatarURL *string `json:"avatar_url"`
	score     int
}

type recipientList struct {
	Items []Recipient `json:"items"`
}

// recipients is GET /siri/recipients?name=…: the best matches first.
func (h *routes) recipients(c *httpx.Ctx) error {
	workspaceID, actor, err := h.enter(c)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(c.R.URL.Query().Get("name"))
	if name == "" || utf8.RuneCountInString(name) > maxNameChars {
		return httpx.NewError(http.StatusUnprocessableEntity, "invalid_name", "Invalid name",
			"Give the spoken name, in at most 100 characters.")
	}
	candidates, err := h.candidates(c.Context(), workspaceID, actor)
	if err != nil {
		return httpx.Internal(err)
	}
	return c.OK(recipientList{Items: Best(name, candidates, maxRecipients)})
}

// candidates is everyone and every channel the caller can send to by voice: the workspace's active people (a guest
// only when they share a conversation with the caller, and for a guest caller only such people) and the channels
// the caller is a member of.
func (h *routes) candidates(ctx context.Context, workspaceID id.ID, actor *policy.Actor) ([]Recipient, error) {
	pool := h.database.Pool()
	shared := "EXISTS (SELECT 1 FROM chat_members mine JOIN chat_members theirs " +
		"ON theirs.conversation_id = mine.conversation_id " +
		"WHERE mine.workspace_id = $1 AND mine.user_id = $2 AND theirs.user_id = u.id)"
	people := "SELECT u.id, u.display_name, avatars.updated_at FROM memberships m JOIN users u ON u.id = m.user_id " +
		"LEFT JOIN user_avatars avatars ON avatars.user_id = u.id " +
		"WHERE m.workspace_id = $1 AND m.user_id <> $2 AND u.suspended_at IS NULL " +
		"AND lower(u.email) NOT LIKE '%.invalid' AND "
	if actor.IsGuest() {
		people += shared
	} else {
		people += "(m.role <> 'guest' OR " + shared + ")"
	}
	var list []Recipient
	rows, err := pool.QueryContext(ctx, people, workspaceID, actor.UserID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var userID id.ID
		var name string
		var avatarUpdatedAt *int64
		if err := rows.Scan(&userID, &name, &avatarUpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, Recipient{Kind: "person", ID: userID, Name: name, AvatarURL: avatarURL(userID, avatarUpdatedAt)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = pool.QueryContext(ctx, "SELECT c.id, c.name FROM chat_members cm "+
		"JOIN chat_conversations c ON c.id = cm.conversation_id "+
		"WHERE cm.workspace_id = $1 AND cm.user_id = $2 AND c.kind <> 'dm' AND c.archived_at IS NULL",
		workspaceID, actor.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Recipient
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		r.Kind = "channel"
		list = append(list, r)
	}
	return list, rows.Err()
}

func avatarURL(userID id.ID, updatedAt *int64) *string {
	if updatedAt == nil {
		return nil
	}
	url := "/api/v1/users/" + userID.String() + "/avatar?v=" + strconv.FormatInt(*updatedAt, 10)
	return &url
}

// Best is the candidates that the spoken name can mean, the best first, at most limit: an exact name, then all
// spoken words as whole words of the name ("Rachel" for "Rachel Green"), then as word starts ("Rach G"), then a
// part of the name. People come before channels of the same score.
func Best(spoken string, candidates []Recipient, limit int) []Recipient {
	found := []Recipient{}
	for _, candidate := range candidates {
		if candidate.score = Score(spoken, candidate.Name); candidate.score > 0 {
			found = append(found, candidate)
		}
	}
	slices.SortStableFunc(found, func(a, b Recipient) int {
		return cmp.Or(b.score-a.score, cmp.Compare(kindOrder(a.Kind), kindOrder(b.Kind)),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	// Only the best kind of match: "Rachel" means Rachel Green, not also "Rachelle" by part of the name.
	for i := range found {
		if found[i].score < found[0].score {
			found = found[:i]
			break
		}
	}
	return found[:min(len(found), limit)]
}

func kindOrder(kind string) int {
	if kind == "person" {
		return 0
	}
	return 1
}

// Score is how well the spoken name matches name; 0 for no match. Case, accents, punctuation and spaces do not
// count: "design team" matches the channel "design-team", "jose" matches "José".
func Score(spoken, name string) int {
	query, words := Words(spoken), Words(name)
	if len(query) == 0 || len(words) == 0 {
		return 0
	}
	joinedQuery, joinedName := strings.Join(query, ""), strings.Join(words, "")
	switch {
	case joinedQuery == joinedName:
		return 100
	case everyWord(query, words, func(q, w string) bool { return q == w }):
		return 80
	case everyWord(query, words, strings.HasPrefix):
		return 60
	case utf8.RuneCountInString(joinedQuery) >= 3 && strings.Contains(joinedName, joinedQuery):
		return 30
	}
	return 0
}

// everyWord: each spoken word matches a different word of the name, in order.
func everyWord(query, words []string, match func(word, spoken string) bool) bool {
	next := 0
	for _, q := range query {
		found := false
		for next < len(words) {
			w := words[next]
			next++
			if match(w, q) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

var plain = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// Words is the name in lowercase words without accents; any other character than a letter or a digit splits.
func Words(name string) []string {
	folded, _, err := transform.String(plain, name)
	if err != nil {
		folded = name
	}
	return strings.FieldsFunc(strings.ToLower(folded), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// Sender is who wrote an unread message.
type Sender struct {
	// The user, or the integration of a bot message.
	ID        id.ID   `json:"id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url"`
}

// Unread is one unread message as Siri reads it out.
type Unread struct {
	ID             id.ID `json:"id"`
	ConversationID id.ID `json:"conversation_id"`
	// The channel's name, or the other members of a group DM; nil for a DM with one person.
	GroupName *string          `json:"group_name"`
	Sender    Sender           `json:"sender"`
	Text      string           `json:"text"`
	CreatedAt timestamp.Millis `json:"created_at"`
}

type unreadList struct {
	Items []Unread `json:"items"`
}

// unread is GET /siri/unread?limit=…: the caller's newest unread messages of the main lists, newest first, from the
// conversations they did not mute. Siri marks them read with POST /chat/conversations/{id}/read.
func (h *routes) unread(c *httpx.Ctx) error {
	workspaceID, actor, err := h.enter(c)
	if err != nil {
		return err
	}
	limit := defaultUnread
	if raw := c.R.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			return httpx.NewError(http.StatusUnprocessableEntity, "invalid_limit", "Invalid limit",
				"The limit is a number from 1 to 25.")
		}
		limit = min(parsed, maxUnread)
	}
	items, err := h.unreadItems(c.Context(), workspaceID, actor, limit)
	if err != nil {
		return httpx.Internal(err)
	}
	return c.OK(unreadList{Items: items})
}

func (h *routes) unreadItems(ctx context.Context, workspaceID id.ID, actor *policy.Actor, limit int) ([]Unread, error) {
	states, err := h.chat.ListStates(ctx, workspaceID, actor.UserID)
	if err != nil {
		return nil, err
	}
	states = slices.DeleteFunc(states, func(s chat.ConversationStateRecord) bool {
		return s.UnreadCount == 0 || s.Notify == chat.NotifyMuted
	})
	// UUIDv7: the newest read cursor first is close to the newest conversation first.
	slices.SortFunc(states, func(a, b chat.ConversationStateRecord) int {
		return cmp.Compare(cursorKey(b.LastReadMessageID), cursorKey(a.LastReadMessageID))
	})
	notices := push.Of(h.database)
	known := map[id.ID]Sender{}
	items := []Unread{}
	for _, state := range states[:min(len(states), maxUnreadConversations)] {
		take := uint64(min(state.UnreadCount, perConversation))
		page, err := h.chat.ListMessages(ctx, workspaceID, actor.UserID, state.ConversationID,
			chat.MessageCursor{After: state.LastReadMessageID, Limit: &take})
		if errors.Is(err, chat.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var group *string
		looked := false
		for i := range page.Items {
			message := &page.Items[i]
			if message.Deleted || message.AuthorID == actor.UserID && message.Bot == nil {
				continue
			}
			text, err := notices.Readable(ctx, message, workspaceID.String(), !actor.IsGuest())
			if err != nil {
				return nil, err
			}
			if text == "" {
				continue
			}
			if !looked {
				if group, err = h.groupName(ctx, state.ConversationID, actor.UserID); err != nil {
					return nil, err
				}
				looked = true
			}
			sender, err := h.sender(ctx, message, known)
			if err != nil {
				return nil, err
			}
			items = append(items, Unread{ID: message.ID, ConversationID: message.ConversationID, GroupName: group,
				Sender: sender, Text: text, CreatedAt: message.CreatedAt})
		}
	}
	slices.SortFunc(items, func(a, b Unread) int { return cmp.Compare(b.ID.String(), a.ID.String()) })
	return items[:min(len(items), limit)], nil
}

func cursorKey(cursor *id.ID) string {
	if cursor == nil {
		return ""
	}
	return cursor.String()
}

// groupName is the channel's name, or the names of the other members of a group DM; nil for a DM with one person.
func (h *routes) groupName(ctx context.Context, conversationID, actorID id.ID) (*string, error) {
	pool := h.database.Pool()
	var kind, name string
	if err := pool.QueryRowContext(ctx, "SELECT kind, name FROM chat_conversations WHERE id = $1", conversationID).
		Scan(&kind, &name); err != nil {
		return nil, err
	}
	if kind != "dm" {
		return &name, nil
	}
	rows, err := pool.QueryContext(ctx, "SELECT u.display_name FROM chat_members cm JOIN users u ON u.id = cm.user_id "+
		"WHERE cm.conversation_id = $1 AND cm.user_id <> $2 ORDER BY u.display_name", conversationID, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var others []string
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return nil, err
		}
		others = append(others, other)
	}
	if err := rows.Err(); err != nil || len(others) < 2 {
		return nil, err
	}
	joined := strings.Join(others, ", ")
	return &joined, nil
}

// sender is the message's author, or its integration; known keeps the people looked up already.
func (h *routes) sender(ctx context.Context, message *chat.MessageRecord, known map[id.ID]Sender) (Sender, error) {
	if message.Bot != nil {
		return Sender{ID: message.Bot.WebhookID, Name: message.Bot.Name}, nil
	}
	if sender, ok := known[message.AuthorID]; ok {
		return sender, nil
	}
	var name string
	var updatedAt *int64
	if err := h.database.Pool().QueryRowContext(ctx, "SELECT u.display_name, avatars.updated_at FROM users u "+
		"LEFT JOIN user_avatars avatars ON avatars.user_id = u.id WHERE u.id = $1", message.AuthorID).
		Scan(&name, &updatedAt); err != nil {
		return Sender{}, err
	}
	sender := Sender{ID: message.AuthorID, Name: name, AvatarURL: avatarURL(message.AuthorID, updatedAt)}
	known[message.AuthorID] = sender
	return sender, nil
}
