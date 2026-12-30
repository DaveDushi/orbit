package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/huddles"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/previews"
	"github.com/coollabsio/orbit/server/internal/push"
)

// Fork: huddles, audio calls with optional video and screen share through Cloudflare Realtime (.ai/huddles.md):
// the routes, the push notification of a new huddle, and the loop that removes participants without a heartbeat.
func init() {
	register(func(m *Mount) error {
		var appKey *[32]byte
		if m.Config.AppKey != nil {
			appKey = (*[32]byte)(m.Config.AppKey)
		}
		store := huddles.NewStore(m.DB, chat.NewStore(m.DB), huddles.NewClient(), appKey)
		notifications := push.Of(m.DB)
		store.OnStarted = func(started huddles.Started) {
			notifications.HuddleStarted(started.WorkspaceID, started.ConversationID, started.StarterID)
		}
		store.OnRing = func(rung huddles.Rung) {
			notifications.HuddleRing(push.HuddleCall{WorkspaceID: rung.WorkspaceID, ConversationID: rung.ConversationID,
				HuddleID: rung.HuddleID, FromUserID: rung.FromUserID, UserIDs: rung.UserIDs, Until: rung.Until,
				Took: func(userID id.ID) {
					if err := store.RingSeen(context.Background(), rung.WorkspaceID, userID, rung.HuddleID); err != nil &&
						!errors.Is(err, huddles.ErrNotFound) {
						slog.Warn("huddle ring reached an iPhone", "error", err.Error())
					}
				}})
		}
		// A ring that ends while it rings ends the call on the person's iPhones (CallKit).
		store.OnRingStopped = func(stop huddles.RingStop) {
			notifications.HuddleRingStopped(push.RingStop{WorkspaceID: stop.WorkspaceID, ConversationID: stop.ConversationID,
				HuddleID: stop.HuddleID, UserID: stop.UserID, Reason: stop.Reason, ExceptToken: stop.ExceptToken})
			// An answered or declined ring clears its notification on the person's iPhones (fork_cleared.go).
			if stop.Reason != "ended" {
				notifications.BadgeChanged(stop.UserID)
			}
		}
		// Huddle notes (.ai/huddle-notes.md): this server's whisper.cpp, the agent's run, the transcript link and the
		// copy in Drive › Meetings.
		speech, err := previews.SettingsFromEnv()
		if err != nil {
			return err
		}
		store.SetNotes(huddles.Notes{Speech: speech, SpeechReady: previews.VoiceSettingsReady(speech),
			AgentEnabled: func() bool { return agentService != nil && agentService.Enabled() },
			PublicOrigin: m.Config.HTTP.PublicOrigin, Drive: drive.NewService(m.DB, m.ObjectStorage.Storage())})
		if !previews.VoiceSettingsReady(speech) {
			slog.Info("huddle notes are off: no speech model (ORBIT_MEDIA_WHISPER, ORBIT_MEDIA_WHISPER_MODEL)")
		}
		chat.OnAgentAnswer = func(ctx context.Context, workspaceID, messageID id.ID, body string) {
			store.AgentAnswered(ctx, workspaceID, messageID, body)
		}
		// The agent that listens in huddles (.ai/huddle-voice.md): Cloudflare's adapters reach this server on the
		// public app host (ORBIT_HUDDLE_VOICE_ORIGIN for a test instance behind a tunnel); the gate is the
		// workspace's decision model.
		origin := os.Getenv("ORBIT_HUDDLE_VOICE_ORIGIN")
		if origin == "" {
			origin = m.Config.HTTP.AppOrigin()
		}
		// A test instance's fake Workers AI (scripts/huddles/voice-e2e.ts); production leaves it unset.
		voiceAI := huddles.NewAIClient()
		if base := os.Getenv("ORBIT_HUDDLE_VOICE_AI_BASE"); base != "" {
			voiceAI.Base = strings.TrimRight(base, "/")
		}
		store.SetVoice(huddles.Voice{AI: voiceAI, Origin: origin, Decide: func(ctx context.Context, workspaceID, userID id.ID,
			d agent.Decision, state string) (json.RawMessage, error) {
			if agentService == nil {
				return nil, agent.ErrNoDecider
			}
			result, err := agentService.Decide(ctx, workspaceID, userID, d, state)
			if err != nil {
				return nil, err
			}
			return result.Answer, nil
		}, Answer: func(ctx context.Context, workspaceID, userID, agentUserID id.ID, system, prompt string) (string, int64, error) {
			if agentService == nil {
				return "", 0, agent.ErrNoDecider
			}
			answer, err := agentService.AnswerInHuddle(ctx, workspaceID, userID, agentUserID, system, prompt)
			if answer == nil {
				return "", 0, err
			}
			return answer.Text, answer.CostMicros, err
		}})
		if origin == "" {
			slog.Info("the agent in huddles is off: no public app address (ORBIT_PUBLIC_APP_URL)")
		}
		huddles.Register(m.Router, m.Auth, store)
		m.Service("huddle sweep", store.RunSweeper)
		m.Service("huddle voice", store.RunVoice)
		return nil
	})
}
