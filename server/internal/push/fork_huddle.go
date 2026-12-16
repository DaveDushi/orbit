package push

// Fork: the notification of a new huddle (server/internal/huddles): "X started a huddle in #channel". A DM's
// members get it as a direct message, a channel's as a channel message, so each person's notification settings and
// "do not disturb" hold. A member who muted the conversation gets none. A tap opens the conversation with the
// Join prompt.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// HuddleStarted notifies the other members of the conversation, after the answer of the join went out.
func (s *Service) HuddleStarted(workspaceID, conversationID, starterID id.ID) {
	go func() {
		if err := s.HuddleStartedNow(context.Background(), workspaceID, conversationID, starterID); err != nil {
			slog.Warn("huddle push", "error", err.Error())
		}
	}()
}

// HuddleStartedNow is HuddleStarted, done when it returns.
func (s *Service) HuddleStartedNow(ctx context.Context, workspaceID, conversationID, starterID id.ID) error {
	pool := s.database.Pool()
	var kind, name, starter string
	var avatarUpdatedAt *int64
	err := pool.QueryRowContext(ctx,
		"SELECT chat_conversations.kind, chat_conversations.name, users.display_name, user_avatars.updated_at "+
			"FROM chat_conversations JOIN users ON users.id = $1 "+
			"LEFT JOIN user_avatars ON user_avatars.user_id = users.id "+
			"WHERE chat_conversations.id = $2 AND chat_conversations.workspace_id = $3",
		starterID, conversationID, workspaceID).Scan(&kind, &name, &starter, &avatarUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := pool.QueryContext(ctx, "SELECT user_id FROM chat_members WHERE conversation_id = $1 "+
		"AND user_id <> $2 AND notify <> 'muted'", conversationID, starterID)
	if err != nil {
		return err
	}
	var members []id.ID
	for rows.Next() {
		var userID id.ID
		if err := rows.Scan(&userID); err != nil {
			rows.Close()
			return err
		}
		members = append(members, userID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	pushKind, title := DirectMessages, starter+" started a huddle"
	if kind != "dm" {
		pushKind, title = ChannelMessages, starter+" started a huddle in #"+name
	}
	notice := Notice{Title: title, Body: "Open Orbit to join.",
		URL: "/chat/" + conversationID.String() + "?workspace=" + workspaceID.String() + "&huddle=join",
		Tag: "huddle:" + conversationID.String(), Sound: DirectMessages.sound(), Icon: avatarURL(starterID, avatarUpdatedAt)}
	slots := make(chan struct{}, concurrentMembers)
	var wg sync.WaitGroup
	for _, userID := range members {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := s.Notify(ctx, userID, pushKind, notice); err != nil {
				slog.Warn("huddle push", "error", err.Error())
			}
		})
	}
	wg.Wait()
	return nil
}

// HuddleRing rings the people who were asked into a huddle: "X is calling" on every device, as a direct message, so
// each person's notification switch and "do not disturb" hold. A tap opens Orbit, where the incoming-huddle card
// has Join and Decline.
func (s *Service) HuddleRing(workspaceID, conversationID, fromID id.ID, userIDs []id.ID) {
	go func() {
		if err := s.HuddleRingNow(context.Background(), workspaceID, conversationID, fromID, userIDs); err != nil {
			slog.Warn("huddle ring push", "error", err.Error())
		}
	}()
}

// HuddleRingNow is HuddleRing, done when it returns.
func (s *Service) HuddleRingNow(ctx context.Context, workspaceID, conversationID, fromID id.ID, userIDs []id.ID) error {
	var caller string
	var avatarUpdatedAt *int64
	err := s.database.Pool().QueryRowContext(ctx, "SELECT users.display_name, user_avatars.updated_at FROM users "+
		"LEFT JOIN user_avatars ON user_avatars.user_id = users.id WHERE users.id = $1", fromID).Scan(&caller, &avatarUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, userID := range userIDs {
		// A person from outside the conversation cannot open it: Chat opens, with the card.
		var member db.Flag
		if err := s.database.Pool().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_members "+
			"WHERE conversation_id = $1 AND user_id = $2)", conversationID, userID).Scan(&member); err != nil {
			return err
		}
		url := "/chat?workspace=" + workspaceID.String()
		if member {
			url = "/chat/" + conversationID.String() + "?workspace=" + workspaceID.String() + "&huddle=join"
		}
		notice := Notice{Title: caller + " is calling", Body: "Huddle: open Orbit to join.", URL: url,
			Tag: "huddle:" + conversationID.String(), Sound: DirectMessages.sound(), Icon: avatarURL(fromID, avatarUpdatedAt),
			Ring: true}
		if err := s.Notify(ctx, userID, DirectMessages, notice); err != nil {
			slog.Warn("huddle ring push", "error", err.Error())
		}
	}
	return nil
}
