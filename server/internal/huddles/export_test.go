package huddles

import "context"

// VoiceRound is one round of the listening agent's runner (tests drive it by hand).
func (s *Store) VoiceRound(ctx context.Context) error { return s.voice.reconcile(ctx) }

// VoiceClose ends this server's rooms (a server that stops).
func (s *Store) VoiceClose() { s.voice.closeAll() }
