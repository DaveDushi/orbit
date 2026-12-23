package chat

// Fork: what the team agent did in a run (`agent_activity`): its steps, its state and its time. The sidecar sends it
// with each edit of its run's message, beside the answer's card, so the apps show the answer alone and the steps in
// one line under it. Only the team agent sends it (ParseAgentBlocks); a payload or an external agent cannot.
// It has no text for previews and search: the message's body is the answer.

import (
	"fmt"
	"slices"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// The activity block's limits: the sidecar shortens to them and leaves out the steps over the count.
const (
	activityMaxSteps     = 100
	activityToolMaxChars = 64
	activityTextMaxChars = 300
)

// ActivityStatuses: the run works, answered, or ended without an answer.
var ActivityStatuses = []string{"working", "done", "failed"}

// ActivityStep is one step: a tool call, or the same call made Count times in a row. Detail is its arguments,
// shortened; Error is why it failed.
type ActivityStep struct {
	Tool   string  `json:"tool"`
	Label  string  `json:"label"`
	Count  *int64  `json:"count,omitempty"`
	Detail *string `json:"detail,omitempty"`
	Error  *string `json:"error,omitempty"`
}

// ActivityBlock is a run's steps. StartedAt and EndedAt are Unix milliseconds; Omitted counts the steps over the
// limit, which the block leaves out. DriverID is the run's driver while it works: the apps show Stop to them (and to
// owners and admins).
type ActivityBlock struct {
	Status    string
	StartedAt int64
	EndedAt   *int64
	Steps     []ActivityStep
	Omitted   *int64
	DriverID  *string
}

func (ActivityBlock) isMessageBlock() {}

func (block ActivityBlock) marshal() ([]byte, error) {
	return jsonx.Marshal(struct {
		Type      string         `json:"type"`
		Status    string         `json:"status"`
		StartedAt int64          `json:"started_at"`
		EndedAt   *int64         `json:"ended_at,omitempty"`
		Steps     []ActivityStep `json:"steps"`
		Omitted   *int64         `json:"omitted,omitempty"`
		DriverID  *string        `json:"driver_id,omitempty"`
	}{"agent_activity", block.Status, block.StartedAt, block.EndedAt, nonNil(block.Steps), block.Omitted, block.DriverID})
}

func decodeActivityStep(value any) (ActivityStep, error) {
	var step ActivityStep
	err := decodeStruct(value, "struct ActivityStep", []structField{
		{"tool", false, func(v any) (err error) { step.Tool, err = decodeString(v); return }},
		{"label", false, func(v any) (err error) { step.Label, err = decodeString(v); return }},
		{"count", true, func(v any) (err error) { step.Count, err = decodeOption(v, decodeI64); return }},
		{"detail", true, func(v any) (err error) { step.Detail, err = decodeOption(v, decodeString); return }},
		{"error", true, func(v any) (err error) { step.Error, err = decodeOption(v, decodeString); return }},
	})
	return step, err
}

func decodeActivityBlock(content any) (MessageBlock, error) {
	var block ActivityBlock
	err := decodeStruct(content, "struct variant MessageBlock::AgentActivity", []structField{
		{"status", false, func(v any) (err error) { block.Status, err = decodeString(v); return }},
		{"started_at", false, func(v any) (err error) { block.StartedAt, err = decodeI64(v); return }},
		{"ended_at", true, func(v any) (err error) { block.EndedAt, err = decodeOption(v, decodeI64); return }},
		{"steps", false, func(v any) (err error) { block.Steps, err = decodeSeq(v, decodeActivityStep); return }},
		{"omitted", true, func(v any) (err error) { block.Omitted, err = decodeOption(v, decodeI64); return }},
		{"driver_id", true, func(v any) (err error) { block.DriverID, err = decodeOption(v, decodeString); return }},
	})
	return MessageBlock{block}, err
}

func checkActivityBlock(block ActivityBlock, at string) error {
	if !slices.Contains(ActivityStatuses, block.Status) {
		return blockFail(at+".status", "must be working, done or failed")
	}
	if block.StartedAt < 0 || block.EndedAt != nil && *block.EndedAt < block.StartedAt {
		return blockFail(at+".ended_at", "must not be before started_at")
	}
	if block.Omitted != nil && *block.Omitted < 0 {
		return blockFail(at+".omitted", "must not be negative")
	}
	if block.DriverID != nil {
		if _, err := id.Parse(*block.DriverID); err != nil {
			return blockFail(at+".driver_id", "must be a user id")
		}
	}
	if len(block.Steps) > activityMaxSteps {
		return blockFail(at+".steps", fmt.Sprintf("must have at most %d steps", activityMaxSteps))
	}
	for index, step := range block.Steps {
		at := fmt.Sprintf("%s.steps[%d]", at, index)
		if err := checkText(step.Tool, activityToolMaxChars, at+".tool"); err != nil {
			return err
		}
		if err := checkText(step.Label, activityTextMaxChars, at+".label"); err != nil {
			return err
		}
		if step.Count != nil && *step.Count < 1 {
			return blockFail(at+".count", "must be at least 1")
		}
		if step.Detail != nil {
			if err := checkText(*step.Detail, activityTextMaxChars, at+".detail"); err != nil {
				return err
			}
		}
		if step.Error != nil {
			if err := checkText(*step.Error, activityTextMaxChars, at+".error"); err != nil {
				return err
			}
		}
	}
	return nil
}
