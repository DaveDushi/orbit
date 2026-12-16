package app

import (
	"context"
	"strings"

	"github.com/coollabsio/orbit/server/internal/instance"
	"github.com/coollabsio/orbit/server/internal/mailcfrules"
	"github.com/coollabsio/orbit/server/internal/mailer"
	"github.com/coollabsio/orbit/server/internal/mailroutes"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/push"
)

// The mail routes (D7a) and the jobs of the mail store: ingest, send sweep, send policy, purge. The store and the
// transport parts come from D7b's MailTransport, so both mounts share them.
func init() {
	register(func(m *Mount) error { // Fork: on since the mail trial (2026-12-10).
		t, err := MailTransport(m)
		if err != nil {
			return err
		}
		contentOrigin := m.Config.MailContentOrigin()
		// Fork: Cloudflare routing rules that Orbit manages (after address changes, and every 10 minutes).
		rules := mailcfrules.New(t.Mail)
		mailroutes.Register(m.Router, &mailroutes.State{
			Auth:     m.Auth,
			Mail:     t.Mail,
			Instance: instance.NewStore(m.DB),
			Settings: mailroutes.MailSettings{
				Enabled: m.Config.Mail.Enabled, Mode: m.Config.Mail.Mode, Hostname: t.Hostname,
			},
			PublicOrigin:  strings.TrimRight(m.Config.HTTP.PublicOrigin, "/"),
			HooksOrigin:   m.Config.HTTP.HooksOrigin(),
			Mailer:        mailer.New(m.DB, m.Config.AppKey, m.Config.HTTP.PublicOrigin, m.Config.Instance.SMTP),
			ContentOrigin: contentOrigin,
			ImageProxy:    t.ImageProxy,
			Listener:      t.Status,
			DNS:           t.DNS,
			Inbound:       t.ProviderIntake,
			Certificates:  t.Certificates,
			Rules:         rules,
		})
		mail := t.Mail
		// Fork: new mail notifies the mailbox's readers (docs/mail-notifications.md).
		mail.OnDelivered(push.Of(m.DB).MailDelivered)
		now := func(ctx context.Context) (timestamp.Millis, error) {
			now, err := mail.DatabaseNow(ctx)
			if err != nil {
				return 0, jobs.Retryable(err.Error())
			}
			return now, nil
		}
		retryable := func(err error) error {
			if err != nil {
				return jobs.Retryable(err.Error())
			}
			return nil
		}
		if err := m.Job(mailstore.MailIngestKind(), func(ctx context.Context, job jobs.JobContext) error {
			return mailstore.RunIngestJob(ctx, mail, job.Job.Payload, job.Claim.Attempt, job.Job.MaxAttempts)
		}); err != nil {
			return err
		}
		if err := m.Job(mailstore.MailSendSweepKind(), func(ctx context.Context, _ jobs.JobContext) error {
			at, err := now(ctx)
			if err != nil {
				return err
			}
			if _, err := mail.SweepReleases(ctx, at); err != nil {
				return retryable(err)
			}
			_, err = mail.SweepDeliveries(ctx, at)
			return retryable(err)
		}); err != nil {
			return err
		}
		if err := m.Job(mailstore.SendPolicyKind(), func(ctx context.Context, _ jobs.JobContext) error {
			at, err := now(ctx)
			if err != nil {
				return err
			}
			_, err = mail.RunSendPolicy(ctx, at)
			return retryable(err)
		}); err != nil {
			return err
		}
		if err := m.Job(mailcfrules.SyncKind(), rules.RunJob); err != nil {
			return err
		}
		return m.Job(mailstore.MailPurgeKind(), func(ctx context.Context, _ jobs.JobContext) error {
			at := timestamp.Now()
			if _, err := mail.Purge(ctx, at); err != nil {
				return retryable(err)
			}
			_, err := mail.PurgeRejected(ctx, at)
			return retryable(err)
		})
	})
}
