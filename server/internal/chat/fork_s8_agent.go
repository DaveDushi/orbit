package chat

// Fork (S8): what the external agents (agent/external) need from chat: the card check of the agents' ui blocks
// (repositories/chat/ui.rs: check_ui, parse_agent_blocks, parse_external_agent_blocks), a send as the agent's bot
// user with its events and push, a sent file the bot user may read (sent_file) and the typing signal.
// parse_agent_blocks is also the team agent's gate (S7: use it, do not copy it).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// UIVersion is the version of our catalog (not of the library) that a stored card was made for.
const UIVersion = 1

const (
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

// uiComponents are the component types of catalog version 1, the props each may have, and whether it has
// children.
var uiComponents = []struct {
	name     string
	props    []string
	children bool
}{
	{"Card", []string{"title", "description"}, true},
	{"Stack", []string{"direction"}, true},
	{"Details", []string{"summary"}, true},
	{"Text", []string{"text", "tone"}, false},
	{"Table", []string{"columns", "rows"}, false},
	{"Chart", []string{"kind", "title", "x_label", "y_label", "series"}, false},
	{"TaskList", []string{"tasks"}, false},
	{"Form", []string{"fields", "submit_label"}, false},
	{"Button", []string{"label", "style", "action", "params"}, false},
}

// displayComponents are the components an external agent's card may use: display only.
var displayComponents = []string{"Card", "Stack", "Details", "Text", "Table", "Chart"}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// CheckUI is check_ui: a card's title and spec. at names the block in the error (`blocks[0]`).
func CheckUI(version uint32, title string, spec any, at string) error {
	if version != UIVersion {
		return blockFail(at+".version", "must be 1")
	}
	if strings.TrimSpace(title) == "" || utf8.RuneCountInString(title) > uiTitleMaxChars {
		return blockFail(at+".title", "must be 1 to 150 characters")
	}
	at += ".spec"
	object, ok := spec.(map[string]any)
	if !ok {
		return blockFail(at, "must be an object")
	}
	for _, key := range sortedKeys(object) {
		if key != "root" && key != "elements" {
			return blockFail(at, fmt.Sprintf("unknown key `%s`", key))
		}
	}
	root, ok := object["root"].(string)
	if !ok {
		return blockFail(at+".root", "must be an element id")
	}
	elements, ok := object["elements"].(map[string]any)
	if !ok {
		return blockFail(at+".elements", "must be an object")
	}
	if len(elements) == 0 || len(elements) > uiMaxElements {
		return blockFail(at+".elements", "must have 1 to 200 elements")
	}
	ids := sortedKeys(elements)
	for _, elementID := range ids {
		if err := checkUIElement(elementID, elements[elementID], at+".elements."+elementID); err != nil {
			return err
		}
	}
	// One tree from the root: every element is reached once, at most 8 levels deep.
	type entry struct {
		id    string
		depth int
	}
	seen := map[string]bool{}
	stack := []entry{{root, 1}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		element, ok := elements[top.id]
		if !ok {
			return blockFail(at, fmt.Sprintf("element `%s` does not exist", top.id))
		}
		if seen[top.id] {
			return blockFail(at, fmt.Sprintf("element `%s` is used more than once", top.id))
		}
		seen[top.id] = true
		if top.depth > uiMaxDepth {
			return blockFail(at, "elements can be nested at most 8 levels deep")
		}
		for _, child := range uiChildren(element) {
			stack = append(stack, entry{child, top.depth + 1})
		}
	}
	for _, elementID := range ids {
		if !seen[elementID] {
			return blockFail(at, fmt.Sprintf("element `%s` is not in the tree", elementID))
		}
	}
	return nil
}

func uiChildren(element any) []string {
	object, _ := element.(map[string]any)
	list, _ := object["children"].([]any)
	var out []string
	for _, child := range list {
		if text, ok := child.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func checkUIElement(elementID string, element any, at string) error {
	if elementID == "" || utf8.RuneCountInString(elementID) > uiElementIDMaxChar {
		return blockFail(at, "the element id must be 1 to 64 characters")
	}
	object, ok := element.(map[string]any)
	if !ok {
		return blockFail(at, "must be an object")
	}
	for _, key := range sortedKeys(object) {
		if key != "type" && key != "props" && key != "children" {
			return blockFail(at, fmt.Sprintf("unknown key `%s`", key))
		}
	}
	kind, _ := object["type"].(string)
	index := slices.IndexFunc(uiComponents, func(c struct {
		name     string
		props    []string
		children bool
	}) bool {
		return c.name == kind
	})
	if index < 0 {
		return blockFail(at+".type", "is not a known component")
	}
	component := uiComponents[index]
	if children, present := object["children"]; present {
		list, isList := children.([]any)
		switch {
		case isList && len(list) == 0:
		case isList && component.children:
			for _, child := range list {
				if _, ok := child.(string); !ok {
					return blockFail(at+".children", "must be element ids")
				}
			}
		default:
			return blockFail(at+".children", kind+" cannot have children")
		}
	}
	props := map[string]any{}
	if raw, present := object["props"]; present {
		if props, ok = raw.(map[string]any); !ok {
			return blockFail(at+".props", "must be an object")
		}
	}
	for _, key := range sortedKeys(props) {
		if !slices.Contains(component.props, key) {
			return blockFail(at+".props", fmt.Sprintf("%s has no prop `%s`", kind, key))
		}
		if err := checkUIValue(props[key], 1, at+".props."+key); err != nil {
			return err
		}
	}
	switch kind {
	case "Button":
		action, _ := props["action"].(string)
		if action != "reply" && action != "open_task" {
			return blockFail(at+".props.action", "must be reply or open_task")
		}
		switch params := props["params"].(type) {
		case nil:
		case map[string]any:
			encoded, _ := jsonx.Marshal(params)
			if len(encoded) > uiMaxParamsBytes {
				return blockFail(at+".props.params", "must be an object of at most 2 KiB")
			}
		default:
			return blockFail(at+".props.params", "must be an object of at most 2 KiB")
		}
	case "Form":
		fields, ok := props["fields"].([]any)
		if !ok {
			return blockFail(at+".props.fields", "must be a list")
		}
		if len(fields) == 0 || len(fields) > uiMaxFormFields {
			return blockFail(at+".props.fields", "must have 1 to 10 fields")
		}
		names := map[string]bool{}
		for _, field := range fields {
			object, _ := field.(map[string]any)
			name, _ := object["name"].(string)
			if name == "" || names[name] {
				return blockFail(at+".props.fields", "each field needs its own name")
			}
			names[name] = true
		}
	}
	return nil
}

// checkUIValue: plain JSON within the limits: no `$` keys, short strings and lists, little nesting.
func checkUIValue(value any, depth int, at string) error {
	if depth > uiMaxPropsDepth {
		return blockFail(at, "is nested too deep")
	}
	switch v := value.(type) {
	case string:
		if utf8.RuneCountInString(v) > uiMaxStringChars {
			return blockFail(at, "must be at most 2000 characters")
		}
	case []any:
		if len(v) > uiMaxArrayItems {
			return blockFail(at, "can have at most 200 items")
		}
		for _, item := range v {
			if err := checkUIValue(item, depth+1, at); err != nil {
				return err
			}
		}
	case map[string]any:
		keys := sortedKeys(v)
		for _, key := range keys {
			if strings.HasPrefix(key, "$") {
				return blockFail(at, "keys must not start with $")
			}
		}
		for _, key := range keys {
			if err := checkUIValue(v[key], depth+1, at+"."+key); err != nil {
				return err
			}
		}
	}
	return nil
}

// ParseAgentBlocks is parse_agent_blocks: the blocks the team agent sends with an answer: at most one ui block
// and one agent_activity block (fork_activity.go). value is a decoded JSON value (jsonx.Decode).
func ParseAgentBlocks(value any) ([]MessageBlock, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, &BlocksError{Detail: "blocks: must be an array"}
	}
	blocks := make([]MessageBlock, 0, len(items))
	cards, activities := 0, 0
	for index, item := range items {
		at := fmt.Sprintf("blocks[%d]", index)
		object, _ := item.(map[string]any)
		kind, _ := object["type"].(string)
		if kind != "ui" && kind != "agent_activity" {
			return nil, blockFail(at, "must be a ui or agent_activity block")
		}
		block, err := decodeMessageBlock(item)
		if err != nil {
			return nil, blockFail(at, err.Error())
		}
		if activity, ok := block.Value.(ActivityBlock); ok {
			if activities++; activities > 1 {
				return nil, &BlocksError{Detail: "blocks: an answer can have one activity"}
			}
			if err := checkActivityBlock(activity, at); err != nil {
				return nil, err
			}
			blocks = append(blocks, block)
			continue
		}
		ui, ok := block.Value.(UiBlock)
		if !ok {
			return nil, blockFail(at, "must be a ui block")
		}
		if cards++; cards > 1 {
			return nil, &BlocksError{Detail: "blocks: an answer can have one card"}
		}
		if err := CheckUI(ui.Version, ui.Title, ui.Spec, at); err != nil {
			return nil, err
		}
		if ui.BlockID == nil || strings.TrimSpace(*ui.BlockID) == "" ||
			utf8.RuneCountInString(*ui.BlockID) > uiElementIDMaxChar {
			made := fmt.Sprintf("ui%d", index)
			ui.BlockID = &made
		}
		blocks = append(blocks, MessageBlock{ui})
	}
	if err := CheckMessageBlocks(blocks); err != nil {
		return nil, err
	}
	return blocks, nil
}

// ParseExternalAgentBlocks is parse_external_agent_blocks: ParseAgentBlocks, then ui blocks of display components
// only, and never live.
func ParseExternalAgentBlocks(value any) ([]MessageBlock, error) {
	blocks, err := ParseAgentBlocks(value)
	if err != nil {
		return nil, err
	}
	for index, block := range blocks {
		ui, ok := block.Value.(UiBlock)
		if !ok {
			// The activity is the team agent's own.
			return nil, blockFail(fmt.Sprintf("blocks[%d]", index), "must be a ui block")
		}
		if ui.Live {
			return nil, blockFail(fmt.Sprintf("blocks[%d].live", index), "must be false")
		}
		spec, _ := ui.Spec.(map[string]any)
		elements, _ := spec["elements"].(map[string]any)
		for _, elementID := range sortedKeys(elements) {
			element, _ := elements[elementID].(map[string]any)
			kind, _ := element["type"].(string)
			if !slices.Contains(displayComponents, kind) {
				return nil, blockFail(fmt.Sprintf("blocks[%d].spec.elements.%s.type", index, elementID),
					"must be Card, Stack, Details, Text, Table or Chart")
			}
		}
	}
	return blocks, nil
}

// SendAsAgent posts a message of an external agent's bot user, with its optional card, publishes its events to
// the live sockets and sends its push notifications (external::send: chat.publish + PushService::chat_message).
func (s *Store) SendAsAgent(ctx context.Context, workspaceID, botID id.ID, input SendInput,
	blocks []MessageBlock) (*MessageRecord, error) {
	h := &routes{store: s, hub: live.Of(s.db)}
	input.Online = h.hub.Online(workspaceID)
	if len(blocks) > 0 {
		input.Blocks = &blocks
	}
	written, _, err := publish(ctx, h, workspaceID, botID, func(ctx context.Context) (*Written[MessageRecord], error) {
		return s.SendMessage(ctx, workspaceID, botID, input)
	})
	if err != nil {
		return nil, err
	}
	if !written.Repeat {
		PushChatMessage(s.db, &written.Value)
	}
	return &written.Value, nil
}

// SentFile is a file of a sent message (SentChatFile).
type SentFile struct {
	File           ChatFileRecord
	MessageID      id.ID
	ConversationID id.ID
	StorageKey     string
}

// SentFile is sent_file: a file of a sent, live message that actorID can read, as a member reads it. ErrNotFound
// for every other id.
func (s *Store) SentFile(ctx context.Context, workspaceID, actorID, fileID id.ID) (*SentFile, error) {
	var (
		out                  SentFile
		rawID, rawMessage    string
		rawConversation      string
		width, height        sql.NullInt64
		deleted              db.Flag
		storageKey, fileName string
	)
	err := s.db.Pool().QueryRowContext(ctx,
		"SELECT f.id, f.message_id, f.file_name, f.mime_type, f.size_bytes, f.width, f.height, "+
			"EXISTS (SELECT 1 FROM attachment_blobs bd WHERE bd.id = f.blob_id AND bd.deleted_at IS NOT NULL) AS deleted, "+
			"f.conversation_id, b.storage_key FROM chat_message_files f "+
			"JOIN attachment_blobs b ON b.id = f.blob_id AND b.workspace_id = f.workspace_id "+
			"JOIN workspaces w ON w.id = f.workspace_id AND w.deleted_at IS NULL "+
			"JOIN memberships me ON me.workspace_id = f.workspace_id AND me.user_id = $1 "+
			"JOIN chat_messages m ON m.id = f.message_id AND m.deleted_at IS NULL "+
			"JOIN chat_conversations c ON c.id = f.conversation_id "+
			"WHERE f.id = $2 AND f.workspace_id = $3 AND ((c.kind = 'public' AND me.role <> 'guest') "+
			"OR (EXISTS (SELECT 1 FROM chat_members cm WHERE cm.conversation_id = c.id AND cm.user_id = me.user_id) "+
			"AND "+reachableDm+"))",
		actorID, fileID, workspaceID).Scan(&rawID, &rawMessage, &fileName, &out.File.MimeType, &out.File.SizeBytes,
		&width, &height, &deleted, &rawConversation, &storageKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if out.File.ID, err = id.Parse(rawID); err != nil {
		return nil, err
	}
	if out.MessageID, err = id.Parse(rawMessage); err != nil {
		return nil, err
	}
	if out.ConversationID, err = id.Parse(rawConversation); err != nil {
		return nil, err
	}
	out.File.FileName, out.File.Deleted, out.StorageKey = fileName, bool(deleted), storageKey
	out.File.URL = chatFileURL(workspaceID, out.File.ID)
	if width.Valid {
		out.File.Width = &width.Int64
	}
	if height.Valid {
		out.File.Height = &height.Int64
	}
	return &out, nil
}

// Uploads is the store's upload service (the agents stage their files through it, as a person's chat upload).
func (s *Store) Uploads() *files.UploadService { return s.uploads }

// SignalTyping shows that userID types in the thread of a conversation, to the recipients that
// TypingRecipients gave (the frame of the live socket).
func (s *Store) SignalTyping(workspaceID id.ID, recipients live.Recipients, conversationID id.ID, threadRootID *id.ID,
	userID id.ID) {
	live.Of(s.db).Signal(workspaceID, recipients, LiveTopic, map[string]any{
		"type":            "typing",
		"conversation_id": conversationID,
		"thread_root_id":  threadRootID,
		"user_id":         userID,
	})
}
