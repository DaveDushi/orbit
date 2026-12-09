package push

import (
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/chat"
)

func TestAVoiceNoteNotifiesWithItsLengthAndTranscript(t *testing.T) {
	voice := &chat.VoiceNoteRecord{DurationMs: 42_400}
	if got := VoiceNoteLine(voice); got != "🎤 Voice note (0:42)" {
		t.Fatalf("%q", got)
	}
	text := " Ship   the report\n today "
	voice = &chat.VoiceNoteRecord{DurationMs: 61_600, Transcript: &text}
	if got := VoiceNoteLine(voice); got != "🎤 Voice note (1:02): Ship the report today" {
		t.Fatalf("%q", got)
	}
	long := strings.Repeat("word ", 200)
	if got := VoiceNoteLine(&chat.VoiceNoteRecord{DurationMs: 1000, Transcript: &long}); len([]rune(got)) > bodyChars+1 {
		t.Fatalf("long: %d", len([]rune(got)))
	}
	message := &chat.MessageRecord{Attachments: []chat.ChatFileRecord{{}, {Voice: voice}}}
	if voiceNote(message) != voice || voiceNote(&chat.MessageRecord{}) != nil {
		t.Fatal("voiceNote")
	}
}
