package tokenapi

// Fork: the Drive files of a doc as the reader may see them (Rust token_api.rs doc_links / drive_files,
// DocLinks::drive_file). An external agent gets Drive names only with drive:read; without it every file shows
// locked.

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/drive"
)

type driveKey struct{ workspaceID, nodeID string }

// DriveFile is DocLinks::drive_file: a file the reader may see links to its Drive folder under its name.
func (l docLinks) DriveFile(workspaceID, nodeID string) doc.DriveFileLink {
	state, ok := l.drive[driveKey{workspaceID, nodeID}]
	switch {
	case !ok:
		return doc.DriveFileLink{State: doc.DriveFileLocked}
	case state.Status == drive.RefAvailable && state.Node != nil:
		href := "/drive"
		if state.Node.ParentID != nil {
			href += "/" + state.Node.ParentID.String()
		}
		return doc.DriveFileLink{State: doc.DriveFileAvailable, Link: doc.PageLink{Title: state.Node.Name, Href: href}}
	case state.Status == drive.RefUnavailable:
		return doc.DriveFileLink{State: doc.DriveFileUnavailable}
	}
	return doc.DriveFileLink{State: doc.DriveFileLocked}
}

// driveFiles is what the actor may see of the Drive files of blocks; nil for an agent without drive:read.
func (a *Authorized) driveFiles(ctx context.Context, blocks []any) (map[driveKey]drive.RefState, error) {
	p := a.principal
	if p.Agent != nil && !p.Allows(apitokens.DriveRead) {
		return nil, nil
	}
	refs := drive.Refs(blocks)
	if len(refs) == 0 {
		return nil, nil
	}
	states := map[driveKey]drive.RefState{}
	for _, ref := range refs {
		key := driveKey{ref.WorkspaceID, ref.NodeID}
		if _, done := states[key]; done {
			continue
		}
		state, err := drive.Resolve(ctx, a.api.db.Pool(), p.ActorID, ref.WorkspaceID, ref.NodeID)
		if err != nil {
			return nil, err
		}
		states[key] = state
	}
	return states, nil
}
