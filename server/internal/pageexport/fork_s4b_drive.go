package pageexport

// Fork (S4b): Rust repositories/page_export.rs load_drive_files.

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/export"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// loadDriveFiles resolves every driveFile block of the exported pages for the exporter.
func (l *Loader) loadDriveFiles(ctx context.Context, actorID id.ID, list []export.Page) (map[export.DriveKey]export.DriveFile, error) {
	files := map[export.DriveKey]export.DriveFile{}
	for _, page := range list {
		for _, ref := range drive.Refs(page.Content) {
			key := export.DriveKey{WorkspaceID: ref.WorkspaceID, NodeID: ref.NodeID}
			if _, done := files[key]; done {
				continue
			}
			state, err := drive.Resolve(ctx, l.db.Pool(), actorID, ref.WorkspaceID, ref.NodeID)
			if err != nil {
				return nil, err
			}
			switch {
			case state.Status == drive.RefAvailable && state.Node != nil:
				files[key] = export.DriveFile{State: doc.DriveFileAvailable, Name: state.Node.Name,
					ParentID: state.Node.ParentID}
			case state.Status == drive.RefUnavailable:
				files[key] = export.DriveFile{State: doc.DriveFileUnavailable}
			default:
				files[key] = export.DriveFile{State: doc.DriveFileLocked}
			}
		}
	}
	return files, nil
}
