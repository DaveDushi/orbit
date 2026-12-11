package chat

// Fork: the answer to the team agent's approval question (`agent_approval`). The question is the agent's message
// with the nonce `approve:<id>`; the apps show Allow · Always allow · Deny under it. When its driver answers (a
// button, or a typed "yes" or "no" in the thread), Orbit writes this block on the question in the transaction of the
// reply, and the apps show the answer instead of the buttons on every device. Only Orbit writes it: checkBlock and
// ParseAgentBlocks refuse it in what an agent or an integration sends.

import (
	"context"
	"database/sql"
	"slices"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// ApprovalAnswers: allowed once, allowed always (a rule), denied, or expired (nobody answered in time).
var ApprovalAnswers = []string{"allowed", "always", "denied", "expired"}

// ApprovalBlock is the answer on a question. ByID and ByName are who answered (none when it expired); At is Unix
// milliseconds.
type ApprovalBlock struct {
	ApprovalID string
	Answer     string
	ByID       *string
	ByName     *string
	At         int64
}

func (ApprovalBlock) isMessageBlock() {}

func (block ApprovalBlock) marshal() ([]byte, error) {
	return jsonx.Marshal(struct {
		Type       string  `json:"type"`
		ApprovalID string  `json:"approval_id"`
		Answer     string  `json:"answer"`
		ByID       *string `json:"by_id"`
		ByName     *string `json:"by_name"`
		At         int64   `json:"at"`
	}{"agent_approval", block.ApprovalID, block.Answer, block.ByID, block.ByName, block.At})
}

func decodeApprovalBlock(content any) (MessageBlock, error) {
	var block ApprovalBlock
	err := decodeStruct(content, "struct variant MessageBlock::AgentApproval", []structField{
		{"approval_id", false, func(v any) (err error) { block.ApprovalID, err = decodeString(v); return }},
		{"answer", false, func(v any) (err error) { block.Answer, err = decodeString(v); return }},
		{"by_id", true, func(v any) (err error) { block.ByID, err = decodeOption(v, decodeString); return }},
		{"by_name", true, func(v any) (err error) { block.ByName, err = decodeOption(v, decodeString); return }},
		{"at", false, func(v any) (err error) { block.At, err = decodeI64(v); return }},
	})
	return MessageBlock{block}, err
}

// ApprovalOf is the answer on a message's blocks, if it has one.
func ApprovalOf(blocks *[]MessageBlock) *ApprovalBlock {
	if blocks == nil {
		return nil
	}
	for _, block := range *blocks {
		if answer, ok := block.Value.(ApprovalBlock); ok {
			return &answer
		}
	}
	return nil
}

// ApprovalAnswer is a button's answer (allow, always or deny) to the question ApprovalID, sent with its reply. A
// button refuses what a typed reply ignores: a question that has its answer, or that expired.
type ApprovalAnswer struct {
	ApprovalID string
	Answer     string
	// Recipients: Always allow on an email's question, for these of its recipients (nil: all it offers).
	Recipients []string
}

// AnsweredQuestion is a question that a reply answered: its message, its new body and its answer.
type AnsweredQuestion struct {
	MessageID id.ID
	Body      string
	Answer    ApprovalBlock
}

// AnswerApproval finds the agent's open questions that a person's message answers (the agent package sets it).
// SendMessage calls it in its transaction, before RecordAgentInput, and writes each answer on its question. An error
// (a ConflictError for a button on an answered question) refuses the reply.
var AnswerApproval = func(ctx context.Context, tx *sql.Tx, input AgentInput) ([]AnsweredQuestion, error) {
	return nil, nil
}

// markAnswered writes each answer on its question (any earlier answer replaced) and queues their updates. The
// question keeps its other blocks, its edit time and its mentions.
func (s *Store) markAnswered(ctx context.Context, tx *sql.Tx, e *events, answered []AnsweredQuestion) error {
	for _, question := range answered {
		message, err := s.loadMessage(ctx, tx, question.MessageID)
		if err != nil {
			return err
		}
		if message == nil {
			return ErrNotFound
		}
		blocks := []MessageBlock{}
		if message.Blocks != nil {
			blocks = slices.DeleteFunc(slices.Clone(*message.Blocks), func(block MessageBlock) bool {
				_, old := block.Value.(ApprovalBlock)
				return old
			})
		}
		blocks = append(blocks, MessageBlock{question.Answer})
		changes, _, err := s.rewriteMessage(ctx, tx, message, question.Body, blocks, nil)
		if err != nil {
			return err
		}
		e.list = append(e.list, changes.list...)
	}
	return nil
}
