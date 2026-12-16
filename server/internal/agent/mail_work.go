package agent

// work_from_mail: the original bytes of one received attachment, for the sidecar to write into the run's private
// /work (apps/agent/src/media.ts). The same rules as mail_read (mailCall: the driver's running thread, in a DM of
// the driver and the agent alone, Mail on), and the attachment must be on that message of that thread, which the
// driver reads now. Nothing goes to Drive or a link; an audit row records the copy.

import (
	"errors"
	"fmt"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// maxMailToWorkBytes is the largest attachment work_from_mail copies (a received mail is at most 50 MiB by default).
var maxMailToWorkBytes = 64 << 20

func (s *Service) mailToWork(c *httpx.Ctx, driver *Driver, body *driveCallBody, arguments map[string]any) error {
	ctx := c.Context()
	var args struct {
		ThreadID     string `json:"thread_id"`
		MessageID    string `json:"message_id"`
		AttachmentID string `json:"attachment_id"`
	}
	if !strictObject(arguments, &args) {
		return refusedJSON(c, "Give thread_id, message_id and attachment_id (from mail_read).")
	}
	gone := "The attachment is not available to the driver."
	threadID, err1 := id.Parse(args.ThreadID)
	messageID, err2 := id.Parse(args.MessageID)
	attachmentID, err3 := id.Parse(args.AttachmentID)
	if err1 != nil || err2 != nil || err3 != nil {
		return driveAnswer(c, "", nil, gone)
	}
	// The driver reads the thread now, and the attachment is on this message of it.
	detail, err := s.mail.GetThread(ctx, driver.WorkspaceID, driver.UserID, threadID)
	if err != nil {
		if _, known := mailFailure(err); known || errors.Is(err, mailstore.ErrNotFound) {
			return driveAnswer(c, "", nil, gone)
		}
		return unavailable(err)
	}
	listed := false
	for _, message := range detail.Messages {
		if message.ID != messageID {
			continue
		}
		for _, attachment := range message.Attachments {
			listed = listed || attachment.ID == attachmentID
		}
	}
	if !listed {
		return driveAnswer(c, "", nil, gone)
	}
	content, err := s.mail.AttachmentContent(ctx, driver.WorkspaceID, driver.UserID, attachmentID, &messageID)
	if err != nil {
		if _, known := mailFailure(err); known || errors.Is(err, mailstore.ErrNotFound) {
			return driveAnswer(c, "", nil, gone)
		}
		return unavailable(err)
	}
	if len(content.Bytes) > maxMailToWorkBytes {
		return driveAnswer(c, "", nil, fmt.Sprintf("The attachment is %s; the limit here is %s.",
			fileSize(int64(len(content.Bytes))), fileSize(int64(maxMailToWorkBytes))))
	}
	name := attachmentName(content.Part.Filename)
	agentID := "default"
	if driver.Agent != nil {
		agentID = driver.Agent.String()
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_mail.attachment_to_work", Outcome: audit.Success, ResourceType: "mail_attachment",
			ResourceID: &attachmentID, RequestID: c.RequestID(), Now: timestamp.Now(), Metadata: map[string]any{
				"tool": "work_from_mail", "agent_id": agentID, "driver_id": driver.UserID.String(),
				"thread_id": threadID.String(), "message_id": messageID.String(), "size": len(content.Bytes),
				"conversation_id": body.ConversationID}}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	// The bytes as they came (base64 in JSON): the declared and sniffed types do not matter to the copy.
	return driveAnswer(c, "mail:attachment_file", map[string]any{"attachment_id": attachmentID, "name": name,
		"size": len(content.Bytes), "content_type": content.Part.SniffedType, "data": content.Bytes,
		"note": mailUntrusted}, "")
}
