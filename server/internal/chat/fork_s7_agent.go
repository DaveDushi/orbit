package chat

// Fork (S7): what the team agent (package agent) needs from chat: posting and editing as its bot user with the
// events published as the chat routes do, the checks of its `ui` card (Rust repositories/chat/ui.rs), and the hook
// that queues a person's message for an agent in the send transaction (Rust agent::inputs::record).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/attachments"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// AgentInput is a sent message as RecordAgentInput gets it.
type AgentInput struct {
	WorkspaceID    id.ID
	ConversationID id.ID
	IsDm           bool
	Message        *MessageRecord
	// PageContext is the Ask bar's page (JSON, already cleaned); nil when none.
	PageContext []byte
	// TypedByPerson: a person typed it in the app (no agent token).
	TypedByPerson bool
}

// RecordAgentInput queues a sent message for an agent when it is for one (Rust agent::inputs::record). SendMessage
// calls it in its transaction after the message row is written (needs S4: the call in messages.go). It never fails
// for a reason of its own. The agent package sets it in its mount.
var RecordAgentInput = func(ctx context.Context, tx *sql.Tx, input AgentInput) error { return nil }

// AgentChat posts and edits as agents' bot users, publishing the events as the chat routes do.
type AgentChat struct{ h *routes }

// NewAgentChat is the agent's view of chat on store's database.
func NewAgentChat(store *Store) *AgentChat {
	return &AgentChat{h: &routes{store: store, hub: live.Of(store.db)}}
}

// Store is the chat store.
func (a *AgentChat) Store() *Store { return a.h.store }

// Online is who is online in the workspace now (for @here).
func (a *AgentChat) Online(workspaceID id.ID) []id.ID { return a.h.hub.Online(workspaceID) }

// IsUnavailable: err is a database or service error, not a refusal of the chat rules.
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	var (
		forbiddenErr *ForbiddenError
		conflictErr  *ConflictError
		invalidErr   *InvalidError
		tooLongErr   *TooLongError
		blocksErr    *BlocksError
	)
	return !(errors.Is(err, ErrNotFound) || errors.As(err, &forbiddenErr) || errors.As(err, &conflictErr) ||
		errors.As(err, &invalidErr) || errors.As(err, &tooLongErr) || errors.As(err, &blocksErr))
}

// Send sends a message as actorID and publishes its events. notify sends the push of a new message.
func (a *AgentChat) Send(ctx context.Context, workspaceID, actorID id.ID, input SendInput, notify bool) (*MessageRecord, error) {
	if input.Online == nil {
		input.Online = a.Online(workspaceID)
	}
	written, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[MessageRecord], error) {
		return a.h.store.SendMessage(ctx, workspaceID, actorID, input)
	})
	if err != nil {
		return nil, err
	}
	if notify {
		PushChatMessage(a.h.store.db, &written.Value)
	}
	return &written.Value, nil
}

// OpenDm opens (or finds) actorID's DM with userIDs and returns its id.
func (a *AgentChat) OpenDm(ctx context.Context, workspaceID, actorID id.ID, userIDs []id.ID) (id.ID, error) {
	written, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[ConversationRecord], error) {
		return a.h.store.OpenDm(ctx, workspaceID, actorID, userIDs)
	})
	if err != nil {
		return id.ID{}, err
	}
	return written.Value.ID, nil
}

// EditAgentMessage is EditMessage for an agent's own message, with its card: blocks nil keeps none (as the Rust
// edit with `None`). notify sends the push of a new message (the run's answer).
func (a *AgentChat) EditAgentMessage(ctx context.Context, workspaceID, actorID, messageID id.ID, body string,
	blocks []MessageBlock, notify bool) error {
	store := a.h.store
	written, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[MessageRecord], error) {
		maxChars, err := store.MessageMaxChars(ctx)
		if err != nil {
			return nil, err
		}
		body, err := cleanBody(body, false, maxChars)
		if err != nil {
			return nil, err
		}
		now := timestamp.Now()
		tx, err := store.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		access, message, err := store.loadMessageAccess(ctx, tx, workspaceID, actorID, messageID)
		if err != nil {
			return nil, err
		}
		if message.Deleted || message.Kind != KindMessage {
			return nil, ErrNotFound
		}
		if message.Bot != nil {
			return nil, forbidden("Messages from integrations cannot be edited.")
		}
		if !access.actor.CanEditChatMessage(message.AuthorID) {
			return nil, forbidden("Only the author can edit a message.")
		}
		if message.Forwarded != nil {
			return nil, forbidden("A forwarded message cannot be edited.")
		}
		if _, err := access.requireMember(); err != nil {
			return nil, err
		}
		if err := access.requireOpen(); err != nil {
			return nil, err
		}
		e, next, err := store.rewriteMessage(ctx, tx, message, body, blocks, &now)
		if err != nil {
			return nil, err
		}
		return finish(ctx, tx, e, *next)
	})
	if err != nil {
		return err
	}
	if notify {
		PushChatMessage(store.db, &written.Value)
	}
	return nil
}

// The limits of an agent card (Rust ui.rs).
const (
	uiVersion          = 1
	uiMaxElements      = 200
	uiMaxDepth         = 8
	uiMaxStringChars   = 2000
	uiMaxArrayItems    = 200
	uiMaxPropsDepth    = 5
	uiMaxFormFields    = 10
	uiMaxParamsBytes   = 2048
	uiElementIDMaxChar = 64
	uiTitleMaxChars    = 150
)

var uiComponents = map[string]struct {
	props    []string
	children bool
}{
	"Card":     {[]string{"title", "description"}, true},
	"Stack":    {[]string{"direction"}, true},
	"Details":  {[]string{"summary"}, true},
	"Text":     {[]string{"text", "tone"}, false},
	"Table":    {[]string{"columns", "rows"}, false},
	"Chart":    {[]string{"kind", "title", "x_label", "y_label", "series"}, false},
	"TaskList": {[]string{"tasks"}, false},
	"Form":     {[]string{"fields", "submit_label"}, false},
	"Button":   {[]string{"label", "style", "action", "params"}, false},
}

func uiFail(at, problem string) error { return &BlocksError{Detail: at + ": " + problem} }

// ParseAgentBlocks reads the blocks of an agent's answer: at most one `ui` card, checked (Rust parse_agent_blocks).
// The error is a *BlocksError.
func ParseAgentBlocks(value any) ([]MessageBlock, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, &BlocksError{Detail: "blocks: must be an array"}
	}
	if len(items) > 1 {
		return nil, &BlocksError{Detail: "blocks: an answer can have one card"}
	}
	blocks := make([]MessageBlock, 0, len(items))
	for index, item := range items {
		at := fmt.Sprintf("blocks[%d]", index)
		object, _ := item.(map[string]any)
		if kind, _ := object["type"].(string); kind != "ui" {
			return nil, uiFail(at, "must be a ui block")
		}
		rest := make(map[string]any, len(object))
		for key, v := range object {
			if key != "type" {
				rest[key] = v
			}
		}
		block, err := decodeUiBlock(rest)
		if err != nil {
			return nil, uiFail(at, err.Error())
		}
		ui := block.Value.(UiBlock)
		if err := checkUI(ui.Version, ui.Title, ui.Spec, at); err != nil {
			return nil, err
		}
		if ui.BlockID == nil || strings.TrimSpace(*ui.BlockID) == "" || utf8.RuneCountInString(*ui.BlockID) > uiElementIDMaxChar {
			blockID := fmt.Sprintf("ui%d", index)
			ui.BlockID = &blockID
		}
		blocks = append(blocks, MessageBlock{ui})
	}
	if err := CheckMessageBlocks(blocks); err != nil {
		return nil, err
	}
	return blocks, nil
}

func checkUI(version uint32, title string, spec any, at string) error {
	if version != uiVersion {
		return uiFail(at+".version", "must be 1")
	}
	if strings.TrimSpace(title) == "" || utf8.RuneCountInString(title) > uiTitleMaxChars {
		return uiFail(at+".title", "must be 1 to 150 characters")
	}
	at += ".spec"
	object, ok := spec.(map[string]any)
	if !ok {
		return uiFail(at, "must be an object")
	}
	for key := range object {
		if key != "root" && key != "elements" {
			return uiFail(at, fmt.Sprintf("unknown key `%s`", key))
		}
	}
	root, ok := object["root"].(string)
	if !ok {
		return uiFail(at+".root", "must be an element id")
	}
	elements, ok := object["elements"].(map[string]any)
	if !ok {
		return uiFail(at+".elements", "must be an object")
	}
	if len(elements) == 0 || len(elements) > uiMaxElements {
		return uiFail(at+".elements", "must have 1 to 200 elements")
	}
	for elementID, element := range elements {
		if err := checkElement(elementID, element, at+".elements."+elementID); err != nil {
			return err
		}
	}
	type item struct {
		id    string
		depth int
	}
	seen := map[string]bool{}
	stack := []item{{root, 1}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		element, ok := elements[top.id]
		if !ok {
			return uiFail(at, fmt.Sprintf("element `%s` does not exist", top.id))
		}
		if seen[top.id] {
			return uiFail(at, fmt.Sprintf("element `%s` is used more than once", top.id))
		}
		seen[top.id] = true
		if top.depth > uiMaxDepth {
			return uiFail(at, "elements can be nested at most 8 levels deep")
		}
		object, _ := element.(map[string]any)
		children, _ := object["children"].([]any)
		for _, child := range children {
			if childID, ok := child.(string); ok {
				stack = append(stack, item{childID, top.depth + 1})
			}
		}
	}
	for elementID := range elements {
		if !seen[elementID] {
			return uiFail(at, fmt.Sprintf("element `%s` is not in the tree", elementID))
		}
	}
	return nil
}

func checkElement(elementID string, value any, at string) error {
	if elementID == "" || utf8.RuneCountInString(elementID) > uiElementIDMaxChar {
		return uiFail(at, "the element id must be 1 to 64 characters")
	}
	element, ok := value.(map[string]any)
	if !ok {
		return uiFail(at, "must be an object")
	}
	for key := range element {
		if key != "type" && key != "props" && key != "children" {
			return uiFail(at, fmt.Sprintf("unknown key `%s`", key))
		}
	}
	kind, _ := element["type"].(string)
	component, ok := uiComponents[kind]
	if !ok {
		return uiFail(at+".type", "is not a known component")
	}
	if children, present := element["children"]; present {
		list, isList := children.([]any)
		switch {
		case isList && len(list) == 0:
		case isList && component.children:
			for _, child := range list {
				if _, ok := child.(string); !ok {
					return uiFail(at+".children", "must be element ids")
				}
			}
		default:
			return uiFail(at+".children", kind+" cannot have children")
		}
	}
	props := map[string]any{}
	if raw, present := element["props"]; present {
		if props, ok = raw.(map[string]any); !ok {
			return uiFail(at+".props", "must be an object")
		}
	}
	for key, prop := range props {
		allowed := false
		for _, name := range component.props {
			allowed = allowed || name == key
		}
		if !allowed {
			return uiFail(at+".props", fmt.Sprintf("%s has no prop `%s`", kind, key))
		}
		if err := checkUIValue(prop, 1, at+".props."+key); err != nil {
			return err
		}
	}
	switch kind {
	case "Button":
		if action, _ := props["action"].(string); action != "reply" && action != "open_task" {
			return uiFail(at+".props.action", "must be reply or open_task")
		}
		switch params := props["params"].(type) {
		case nil:
		case map[string]any:
			encoded, err := jsonx.Marshal(params)
			if err != nil || len(encoded) > uiMaxParamsBytes {
				return uiFail(at+".props.params", "must be an object of at most 2 KiB")
			}
		default:
			return uiFail(at+".props.params", "must be an object of at most 2 KiB")
		}
	case "Form":
		fields, ok := props["fields"].([]any)
		if !ok {
			return uiFail(at+".props.fields", "must be a list")
		}
		if len(fields) == 0 || len(fields) > uiMaxFormFields {
			return uiFail(at+".props.fields", "must have 1 to 10 fields")
		}
		names := map[string]bool{}
		for _, field := range fields {
			object, _ := field.(map[string]any)
			name, _ := object["name"].(string)
			if name == "" || names[name] {
				return uiFail(at+".props.fields", "each field needs its own name")
			}
			names[name] = true
		}
	}
	return nil
}

func checkUIValue(value any, depth int, at string) error {
	if depth > uiMaxPropsDepth {
		return uiFail(at, "is nested too deep")
	}
	switch v := value.(type) {
	case string:
		if utf8.RuneCountInString(v) > uiMaxStringChars {
			return uiFail(at, "must be at most 2000 characters")
		}
	case []any:
		if len(v) > uiMaxArrayItems {
			return uiFail(at, "can have at most 200 items")
		}
		for _, item := range v {
			if err := checkUIValue(item, depth+1, at); err != nil {
				return err
			}
		}
	case map[string]any:
		for key := range v {
			if strings.HasPrefix(key, "$") {
				return uiFail(at, "keys must not start with $")
			}
		}
		for key, item := range v {
			if err := checkUIValue(item, depth+1, at+"."+key); err != nil {
				return err
			}
		}
	}
	return nil
}

// Errors of UploadAgentFile.
var (
	ErrAgentFileTooLarge = errors.New("the file is larger than chat uploads may be")
	ErrAgentFileRefused  = errors.New("the file could not be staged for the agent's message")
)

// UploadAgentFile stages one multipart `file` field of r as actorID's (an agent's) chat upload, for file_ids of its
// next message (Rust agent::routes::upload_file). Returns the file's id.
func (a *AgentChat) UploadAgentFile(ctx context.Context, r *http.Request, workspaceID, actorID id.ID) (id.ID, error) {
	store := a.h.store
	if err := store.AuthorizeUpload(ctx, workspaceID, actorID); err != nil {
		return id.ID{}, ErrAgentFileRefused
	}
	staged, err := attachments.StageSingleFile(ctx, store.uploads, r, workspaceID, actorID)
	switch {
	case errors.Is(err, attachments.ErrUploadTooLarge):
		return id.ID{}, ErrAgentFileTooLarge
	case err != nil:
		return id.ID{}, ErrAgentFileRefused
	}
	defer staged.Discard(ctx)
	file, err := store.FinalizeFile(ctx, workspaceID, actorID, staged.Upload, nil, nil)
	if err != nil {
		slog.Warn("agent file", "error", err.Error())
		return id.ID{}, ErrAgentFileRefused
	}
	staged.Complete()
	return file.ID, nil
}
