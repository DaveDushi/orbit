package app

// Fork (S5b drive): file previews (previews/mod.rs): the file.preview job (one at a time on all servers), the
// backfill of older chat files queued at every start, and ORBIT_MEDIA_* (an unknown key or a bad value stops the
// server, as Rust's AppError::Config).

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/previews"
)

func init() {
	register(func(m *Mount) error {
		settings, err := previews.SettingsFromEnv()
		if err != nil {
			return err
		}
		if driveService == nil {
			return nil
		}
		service := previews.NewService(m.DB, m.Uploads, driveService, settings)
		if err := m.Job(previews.JobKind(), service.PreviewHandler); err != nil {
			return err
		}
		if err := m.Job(previews.BackfillKind(), service.BackfillHandler); err != nil {
			return err
		}
		m.Startup("file preview backfill", func(ctx context.Context) error {
			return previews.QueueBackfill(ctx, m.DB, m.Jobs)
		})
		return nil
	})
}
