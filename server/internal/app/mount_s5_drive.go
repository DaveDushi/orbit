package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/coollabsio/orbit/server/internal/drive"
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
