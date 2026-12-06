package supportmail

// How a customer's reply finds its ticket (Rust support/thread.rs). Replies that Orbit sends carry a Message-ID
// with the task id and an HMAC of it under the app key (orbit.<task>.<random>.<tag>@<domain>); the second way is
// the [#KEY-123] tag in the subject, which the inbound path accepts only from the ticket's own customer.

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	threadPrefix = "orbit."
	// tagBytes of the HMAC kept in the id: 128 bits.
	tagBytes = 16
)

func threadTag(key *[32]byte, taskID string) []byte {
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte("orbit support thread v1\x00"))
	mac.Write([]byte(taskID))
	return mac.Sum(nil)[:tagBytes]
}

// MessageID is a new Message-ID (without angle brackets) for a reply on the ticket taskID, at the mailbox's domain.
func MessageID(key *[32]byte, taskID id.ID, domain string) string {
	random := strings.ReplaceAll(id.New().String(), "-", "")
	return threadPrefix + taskID.String() + "." + random + "." + hex.EncodeToString(threadTag(key, taskID.String())) +
		"@" + domain
}

// TaskOf is the task of one of Orbit's own Message-IDs, when its tag is valid.
func TaskOf(key *[32]byte, messageID string) (id.ID, bool) {
	local, _, _ := strings.Cut(messageID, "@")
	local, ok := strings.CutPrefix(local, threadPrefix)
	if !ok {
		return id.ID{}, false
	}
	parts := strings.Split(local, ".")
	if len(parts) != 3 || len(parts[2]) != tagBytes*2 {
		return id.ID{}, false
	}
	task, err := id.Parse(parts[0])
	if err != nil {
		return id.ID{}, false
	}
	expected := hex.EncodeToString(threadTag(key, task.String()))
	if subtle.ConstantTimeCompare([]byte(expected), []byte(parts[2])) != 1 {
		return id.ID{}, false
	}
	return task, true
}

// SubjectTag is the project key (uppercase) and number of the first [#KEY-123] tag in a subject.
func SubjectTag(subject string) (string, int64, bool) {
	rest := subject
	for {
		start := strings.Index(rest, "[#")
		if start < 0 {
			return "", 0, false
		}
		after := rest[start+2:]
		end := strings.IndexByte(after, ']')
		if end < 0 {
			return "", 0, false
		}
		inner := after[:end]
		if dash := strings.LastIndexByte(inner, '-'); dash >= 0 {
			key, number := inner[:dash], inner[dash+1:]
			if key != "" && len(key) <= maxSubjectTagChars && alnum(key) {
				if n, err := strconv.ParseInt(number, 10, 64); err == nil && n > 0 {
					return strings.ToUpper(key), n, true
				}
			}
		}
		rest = after[end:]
	}
}

func alnum(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// ReplySubject is the subject of a reply: "Re: " once, and the ticket's tag once.
func ReplySubject(subject, identifier string) string {
	tag := "[#" + identifier + "]"
	base := strings.TrimSpace(subject)
	for len(base) >= 3 && strings.EqualFold(base[:3], "re:") {
		base = strings.TrimLeft(base[3:], " \t\n\r\f\v")
	}
	if base == "" {
		base = "Your request"
	}
	if strings.Contains(base, tag) {
		return "Re: " + base
	}
	return "Re: " + base + " " + tag
}
