package drive

// Fork: Drive items linked to tasks (tasks/fork_drive_links.go). The task side asks here how its reader reaches a
// linked node, so the Drive rules (trash, chat folders) stay in this package.

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Reach is how a member reaches a node of the workspace.
type Reach struct {
	// Exists: the node is in the workspace (in the trash or not).
	Exists bool
	// Live: neither the node nor a folder above it is in the trash.
	Live bool
	// Visible: the member sees the node in Drive (it is outside the chat folders of conversations they do not
	// read). A trashed node can be visible; open it only when it is also Live.
	Visible bool
	// FolderPath is the path of its folder ("" at the top level, else a/b).
	FolderPath string
	Name       string
	Kind       Kind
}

// ReachOf is how viewer (a member of the workspace; the caller checked) reaches nodeID.
func ReachOf(ctx context.Context, q db.Querier, workspaceID, nodeID, viewer id.ID) (Reach, error) {
	chain, err := Chain(ctx, q, workspaceID, nodeID, nil)
	if err != nil || len(chain) == 0 {
		return Reach{}, err
	}
	node := chain[len(chain)-1]
	reach := Reach{Exists: true, Live: true, Visible: true, Name: node.Name, Kind: node.Kind}
	var last string
	for i, link := range chain {
		if link.Trashed {
			reach.Live = false
		}
		if i < len(chain)-1 {
			if reach.FolderPath != "" {
				reach.FolderPath += "/"
			}
			reach.FolderPath += link.Name
		}
		if link.Scope == nil || *link.Scope == last || !reach.Visible {
			continue
		}
		last = *link.Scope
		if reach.Visible, err = conversationReadable(ctx, q, *link.Scope, viewer); err != nil {
			return Reach{}, err
		}
	}
	return reach, nil
}
