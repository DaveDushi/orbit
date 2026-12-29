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
	"math"
	"sync"
	"time"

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

// HuddleCall is a ring of a huddle: who calls, whom, and until when.
type HuddleCall struct {
	WorkspaceID    id.ID
	ConversationID id.ID
	HuddleID       id.ID
	FromUserID     id.ID
	UserIDs        []id.ID
	// The end of the ring without an answer.
	Until time.Time
	// Took is told about each person whose iPhone took the ring as a call (the caller then sees "Ringing"); nil
	// tells nobody.
	Took func(userID id.ID)
}

// HuddleRing rings the people who were asked into a huddle: "X is calling" on every device, as a direct message, so
// each person's notification switch and "do not disturb" hold. A tap opens Orbit, where the incoming-huddle card
// has Join and Decline. Fork: an iPhone with a PushKit token gets the ring as a phone call (fork_voip.go) instead.
func (s *Service) HuddleRing(call HuddleCall) {
	go func() {
		if err := s.HuddleRingNow(context.Background(), call); err != nil {
			slog.Warn("huddle ring push", "error", err.Error())
		}
	}()
}

// HuddleRingNow is HuddleRing, done when it returns.
func (s *Service) HuddleRingNow(ctx context.Context, call HuddleCall) error {
	var caller string
	var avatarUpdatedAt *int64
	err := s.database.Pool().QueryRowContext(ctx, "SELECT users.display_name, user_avatars.updated_at FROM users "+
		"LEFT JOIN user_avatars ON user_avatars.user_id = users.id WHERE users.id = $1", call.FromUserID).Scan(&caller, &avatarUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	workspaceID, conversationID := call.WorkspaceID, call.ConversationID
	for _, userID := range call.UserIDs {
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
			Tag: "huddle:" + conversationID.String(), Sound: DirectMessages.sound(), Icon: avatarURL(call.FromUserID, avatarUpdatedAt),
			Ring: true}
		took, err := s.callIPhones(ctx, userID, VoipCall{Type: "ring", HuddleID: call.HuddleID, WorkspaceID: workspaceID,
			ConversationID: conversationID, UserID: userID, Caller: short(caller, titleChars)}, call.Until)
		if err != nil {
			slog.Warn("huddle ring VoIP push", "error", err.Error())
		}
		if len(took) > 0 && call.Took != nil {
			call.Took(userID)
		}
		if err := s.notify(ctx, userID, DirectMessages, notice, took); err != nil {
			slog.Warn("huddle ring push", "error", err.Error())
		}
	}
	return nil
}

// callIPhones rings the user's iPhones that have a PushKit token, when the user wants a ring now (the switch of
// direct messages, "do not disturb"); it returns the sessions of the phones that took it.
func (s *Service) callIPhones(ctx context.Context, userID id.ID, call VoipCall, until time.Time) ([]id.ID, error) {
	seconds := int64(math.Ceil(time.Until(until).Seconds()))
	if seconds <= 0 {
		return nil, nil
	}
	if reason, err := s.heldBack(ctx, userID, DirectMessages); err != nil || reason != "" {
		return nil, err
	}
	call.RingSeconds = seconds
	return s.deliverVoip(ctx, userID, call, until, "")
}

// RingStop is the end of a person's ring that may still ring on an iPhone as a call.
type RingStop struct {
	WorkspaceID    id.ID
	ConversationID id.ID
	HuddleID       id.ID
	UserID         id.ID
	// RingAnswered, RingDeclined or RingEnded.
	Reason string
	// The PushKit token of the phone that declined: its call is over already.
	ExceptToken string
}

// voipEndFor is how long APNs keeps the end of a ring for a phone it cannot reach: a ring lasts 30 s.
const voipEndFor = time.Minute

// HuddleRingStopped ends the call on the person's iPhones (a VoIP push), after the change that ended the ring. Only
// for a person whose ring went to the iPhones as a call (the same switch as the ring), so that no phone gets an end
// without its call. A ring that nobody answered ends on the phone by itself.
func (s *Service) HuddleRingStopped(stop RingStop) {
	go func() {
		if err := s.HuddleRingStoppedNow(context.Background(), stop); err != nil {
			slog.Warn("huddle ring end VoIP push", "error", err.Error())
		}
	}()
}

// HuddleRingStoppedNow is HuddleRingStopped, done when it returns.
func (s *Service) HuddleRingStoppedNow(ctx context.Context, stop RingStop) error {
	// "Do not disturb" set while it rang still ends the call; a ring in "do not disturb" never starts one.
	if reason, err := s.heldBack(ctx, stop.UserID, DirectMessages); err != nil || reason != "" && reason != "do not disturb" {
		return err
	}
	_, err := s.deliverVoip(ctx, stop.UserID, VoipCall{Type: "end", HuddleID: stop.HuddleID, WorkspaceID: stop.WorkspaceID,
		ConversationID: stop.ConversationID, UserID: stop.UserID, Reason: stop.Reason}, time.Now().Add(voipEndFor), stop.ExceptToken)
	return err
}
