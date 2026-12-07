package mcp

// Fork (S5 drive): the drive_* tools (mcp_drive.rs). The logic is drive.Service.RunTool; this file maps its outcome
// to a tool result: data as one text block in <orbit-data> (no structuredContent), a failure as a refusal. A
// service account has no membership: Drive acts as the connected member only.
//
// Needs from S8: (1) tools_fork.json in the tool list, with the drive:read / drive:write scopes of drive.ToolScopes;
// (2) result() passes a driveToolResult through unchanged (see the type).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// DriveTools is the server's Drive; app/mount_s5_drive.go sets it. Nil: the tools answer "Drive is unavailable".
var DriveTools *drive.Service

// driveToolResult is a complete tools/call result (CallToolResult::success with one text block).
type driveToolResult json.RawMessage

func (r driveToolResult) MarshalJSON() ([]byte, error) { return r, nil }

func init() {
	for name := range drive.ToolScopes {
		register(name, driveTool(name))
	}
}

func driveTool(name string) handler {
	return func(ctx context.Context, api *tokenapi.Authorized, args map[string]json.RawMessage) (any, error) {
		principal := api.Principal()
		if principal.ServiceAccount != nil {
			return nil, refusal("Resource is not available")
		}
		if DriveTools == nil {
			return nil, refusal("Drive is unavailable")
		}
		outcome, err := DriveTools.RunTool(ctx, principal.WorkspaceID, principal.CreatorID, name, args)
		var invalid *drive.ErrInvalidToolArguments
		if errors.As(err, &invalid) {
			return nil, invalidParams(invalid.Message)
		}
		if err != nil {
			return nil, err
		}
		if outcome.Failed != "" {
			return nil, refusal(outcome.Failed)
		}
		text, err := jsonx.Marshal(drive.UntrustedText(outcome.Label, outcome.Value))
		if err != nil {
			return nil, err
		}
		if outcome.Image != nil {
			// drive_read of an image: the facts, then the image itself.
			image, err := jsonx.Marshal(map[string]string{"type": "image",
				"data": base64.StdEncoding.EncodeToString(outcome.Image), "mimeType": outcome.ImageMime})
			if err != nil {
				return nil, err
			}
			return driveToolResult(fmt.Sprintf(`{"content":[{"type":"text","text":%s},%s],"isError":false}`, text,
				image)), nil
		}
		return driveToolResult(fmt.Sprintf(`{"content":[{"type":"text","text":%s}],"isError":false}`, text)), nil
	}
}
