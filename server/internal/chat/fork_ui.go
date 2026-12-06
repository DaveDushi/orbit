package chat

// Fork: the team agent's card block (`ui`, Rust MessageBlock::Ui). Only the agent posts it, with its answer as the
// message body; a payload cannot (postableTypes leaves it out). The card's checks (check_ui) and clicks come with
// the agent port (S7/S8); here it is stored, read and shown as Rust does.

import (
	"math"

	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// UiBlock is a json-render spec of catalog Version, with its Title.
type UiBlock struct {
	Version uint32
	Title   string
	Spec    any
	// BlockID names the card in a click. Orbit makes one (`ui0`) when it is missing.
	BlockID *string
	// Live: the agent is still writing the card; it grows with each edit and takes no clicks.
	Live bool
}

func (UiBlock) isMessageBlock() {}

func (block UiBlock) marshal() ([]byte, error) {
	return jsonx.Marshal(struct {
		Type    string  `json:"type"`
		Version uint32  `json:"version"`
		Title   string  `json:"title"`
		Spec    any     `json:"spec"`
		BlockID *string `json:"block_id,omitempty"`
		Live    bool    `json:"live,omitempty"`
	}{"ui", block.Version, block.Title, block.Spec, block.BlockID, block.Live})
}

func decodeUiBlock(content any) (MessageBlock, error) {
	var block UiBlock
	err := decodeStruct(content, "struct variant MessageBlock::Ui", []structField{
		{"version", false, func(v any) error {
			version, err := decodeI64(v)
			if err == nil && (version < 0 || version > math.MaxUint32) {
				err = invalidType(v, "u32")
			}
			block.Version = uint32(version)
			return err
		}},
		{"title", false, func(v any) (err error) { block.Title, err = decodeString(v); return }},
		{"spec", false, func(v any) error { block.Spec = v; return nil }},
		{"block_id", true, func(v any) (err error) { block.BlockID, err = decodeOption(v, decodeString); return }},
		{"live", true, func(v any) (err error) { block.Live, err = decodeBool(v); return }},
	})
	return MessageBlock{block}, err
}
