package export

// Fork (S4b): Drive file blocks in exported Markdown, as the exporter may see them (Rust export/mod.rs
// Resolver::drive_file).

import (
	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// DriveKey is a driveFile block's reference: the Drive's workspace id and the node id, as stored.
type DriveKey struct{ WorkspaceID, NodeID string }

// DriveFile is what the exporter may see of a referenced Drive file: its name and folder when available.
type DriveFile struct {
	State    doc.DriveFileState
	Name     string
	ParentID *id.ID
}

func (r *resolver) DriveFile(workspaceID, nodeID string) doc.DriveFileLink {
	file, ok := r.source.DriveFiles[DriveKey{workspaceID, nodeID}]
	if !ok || file.State != doc.DriveFileAvailable {
		return doc.DriveFileLink{State: file.State} // zero value: locked
	}
	path := "/drive"
	if file.ParentID != nil {
		path += "/" + file.ParentID.String()
	}
	return doc.DriveFileLink{State: doc.DriveFileAvailable, Link: doc.PageLink{Title: file.Name, Href: r.absolute(path)}}
}
