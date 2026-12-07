package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// driveMaintenance is the hourly Drive job (S5, Rust DRIVE_MAINTENANCE): old trash, stale uploads, object deletes.
const driveMaintenance = "drive.maintenance"

// Fork (S5 drive): Orbit Drive, its public links and its hourly job.
func init() {
	register(func(m *Mount) error {
		service := drive.NewService(m.DB, m.ObjectStorage.Storage())
		driveService = service
		drive.Register(m.Router, m.Auth, service)
		drive.RegisterPageFiles(m.Router, m.Auth, service)
		chat.Drive = chatDrive{service}
		// A DM deleted for good purges its Drive folders in its transaction (S4 deleteDm, Rust
		// drive::purge_chat_folders); their objects go with the hourly drive.maintenance.
		chat.SetChatDrivePurge(func(ctx context.Context, tx *sql.Tx, workspaceID, conversationID id.ID,
			now timestamp.Millis) (int64, error) {
			purged, err := drive.PurgeChatFolders(ctx, tx, workspaceID, conversationID, now)
			return int64(purged), err
		})
		mcp.DriveTools = service
		if m.Config.AppKey != nil {
			if err := drive.RegisterShares(m.Router, m.Auth, service, [32]byte(*m.Config.AppKey),
				m.Config.HTTP.PublicOrigin); err != nil {
				return err
			}
		}
		if err := m.Job(maintenanceKind(driveMaintenance), func(ctx context.Context, _ jobs.JobContext) error {
			if err := service.Maintain(ctx, timestamp.Now()); err != nil {
				return jobs.Retryable("Drive maintenance failed: " + err.Error())
			}
			return nil
		}); err != nil {
			return err
		}
		m.Startup("drive maintenance schedule", func(ctx context.Context) error {
			now, err := m.Jobs.DatabaseNow(ctx)
			if err != nil {
				return err
			}
			return jobs.NewScheduler(m.Jobs).Ensure(ctx, jobs.IntervalSchedule(maintenanceKind(driveMaintenance),
				json.RawMessage("{}"), time.Hour, now))
		})
		return nil
	})
}

// driveService is the server's Drive, for the other S5 mounts (page and chat Drive files, MCP).
var driveService *drive.Service

// chatDrive is the Drive of chat (chat.DriveHooks).
type chatDrive struct{ service *drive.Service }

func (d chatDrive) Available(ctx context.Context, workspaceID, actorID id.ID) bool {
	if _, err := d.service.Bucket(workspaceID); err != nil {
		return false
	}
	return d.service.Repository().RequireMember(ctx, workspaceID, actorID) == nil
}

func (d chatDrive) ChatFolder(ctx context.Context, workspaceID, actorID, conversationID id.ID) (any, error) {
	folder, err := d.service.Repository().ChatFolder(ctx, workspaceID, actorID, conversationID, timestamp.Now())
	if err != nil {
		return nil, drive.Problem(err)
	}
	return folder, nil
}

func (d chatDrive) ObjectURL(workspaceID id.ID, key, downloadName string) (string, error) {
	url, err := d.service.ObjectURL(workspaceID, key, downloadName)
	if err != nil {
		return "", drive.Problem(err)
	}
	return url, nil
}
