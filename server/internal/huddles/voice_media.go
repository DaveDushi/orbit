package huddles

// voice_media.go: the media side of the agent in a huddle (.ai/huddle-voice.md). Cloudflare Realtime's WebSocket
// adapter (https://developers.cloudflare.com/realtime/sfu/media-transport-adapters/websocket-adapter/, GA
// 2026-09-30) connects the SFU to a wss endpoint of Orbit: an egress adapter (location remote) sends one person's
// microphone track as PCM, an ingest adapter (location local) takes the agent's voice as PCM and makes it a track
// that the clients pull like any other. The SFU opens both WebSockets; each binary message is one protobuf Packet.

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
)

// The adapter's audio: signed 16-bit little-endian PCM, 48 kHz, two channels interleaved.
const (
	adapterRate = 48000
	// frameBytes is 20 ms of adapter audio, what the agent's voice sends per message (32 KB is the limit).
	frameBytes = adapterRate / 50 * 2 * 2
	// sttRate is the sample rate sent to speech-to-text (mono).
	sttRate = 16000
)

// adapterTrack is one item of adapters/websocket/new and of its answer.
type adapterTrack struct {
	Location         string `json:"location,omitempty"`
	SessionID        string `json:"sessionId,omitempty"`
	TrackName        string `json:"trackName,omitempty"`
	Endpoint         string `json:"endpoint,omitempty"`
	InputCodec       string `json:"inputCodec,omitempty"`
	OutputCodec      string `json:"outputCodec,omitempty"`
	AdapterID        string `json:"adapterId,omitempty"`
	ErrorCode        string `json:"errorCode,omitempty"`
	ErrorDescription string `json:"errorDescription,omitempty"`
}

// Adapter is a WebSocket adapter that Cloudflare made: its id (to close it) and, for an ingest adapter, the session
// and track name that the clients pull.
type Adapter struct {
	ID        string
	SessionID string
	TrackName string
}

func (c *Client) newAdapter(ctx context.Context, app App, item adapterTrack) (*Adapter, error) {
	var answer struct {
		Tracks []adapterTrack `json:"tracks"`
	}
	if err := c.call(ctx, app.Secret, http.MethodPost, app.path("/adapters/websocket/new"),
		map[string]any{"tracks": []adapterTrack{item}}, &answer); err != nil {
		return nil, err
	}
	if len(answer.Tracks) != 1 {
		return nil, &APIError{Status: http.StatusOK, Detail: "no adapter in the answer"}
	}
	got := answer.Tracks[0]
	if got.ErrorCode != "" || got.AdapterID == "" {
		return nil, &APIError{Status: http.StatusOK, Code: got.ErrorCode, Detail: short(got.ErrorDescription)}
	}
	return &Adapter{ID: got.AdapterID, SessionID: got.SessionID, TrackName: got.TrackName}, nil
}

// ListenTo makes an egress adapter: the SFU sends the track (sessionID, trackName) as PCM to endpoint.
func (c *Client) ListenTo(ctx context.Context, app App, sessionID, trackName, endpoint string) (*Adapter, error) {
	return c.newAdapter(ctx, app, adapterTrack{Location: "remote", SessionID: sessionID, TrackName: trackName,
		Endpoint: endpoint, OutputCodec: "pcm"})
}

// SpeakFrom makes an ingest adapter: the SFU reads PCM from endpoint and publishes it as trackName in a session of
// its own (Adapter.SessionID).
func (c *Client) SpeakFrom(ctx context.Context, app App, trackName, endpoint string) (*Adapter, error) {
	adapter, err := c.newAdapter(ctx, app, adapterTrack{Location: "local", TrackName: trackName, Endpoint: endpoint,
		InputCodec: "pcm"})
	if err == nil && adapter.SessionID == "" {
		return nil, &APIError{Status: http.StatusOK, Detail: "no session id for the ingest adapter"}
	}
	if err == nil && adapter.TrackName == "" {
		adapter.TrackName = trackName
	}
	return adapter, err
}

// CloseAdapter closes an adapter (closing a closed one succeeds).
func (c *Client) CloseAdapter(ctx context.Context, app App, adapterID string) error {
	var answer struct {
		Tracks []adapterTrack `json:"tracks"`
	}
	if err := c.call(ctx, app.Secret, http.MethodPost, app.path("/adapters/websocket/close"),
		map[string]any{"tracks": []map[string]string{{"adapterId": adapterID}}}, &answer); err != nil {
		return err
	}
	for _, t := range answer.Tracks {
		if t.ErrorCode != "" {
			return &APIError{Status: http.StatusOK, Code: t.ErrorCode, Detail: short(t.ErrorDescription)}
		}
	}
	return nil
}

// packet is the adapter's protobuf message: `message Packet { uint32 sequenceNumber = 1; uint32 timestamp = 2;
// bytes payload = 5; }`.
type packet struct {
	Sequence  uint32
	Timestamp uint32
	Payload   []byte
}

var errBadPacket = errors.New("not an adapter packet")

// decodePacket reads a Packet; unknown fields are skipped.
func decodePacket(data []byte) (packet, error) {
	var p packet
	for len(data) > 0 {
		key, n := binary.Uvarint(data)
		if n <= 0 {
			return p, errBadPacket
		}
		data = data[n:]
		field, wire := key>>3, key&7
		switch wire {
		case 0:
			value, n := binary.Uvarint(data)
			if n <= 0 {
				return p, errBadPacket
			}
			data = data[n:]
			switch field {
			case 1:
				p.Sequence = uint32(value)
			case 2:
				p.Timestamp = uint32(value)
			}
		case 2:
			size, n := binary.Uvarint(data)
			if n <= 0 || size > uint64(len(data)-n) {
				return p, errBadPacket
			}
			body := data[n : n+int(size)]
			data = data[n+int(size):]
			if field == 5 {
				p.Payload = body
			}
		case 1:
			if len(data) < 8 {
				return p, errBadPacket
			}
			data = data[8:]
		case 5:
			if len(data) < 4 {
				return p, errBadPacket
			}
			data = data[4:]
		default:
			return p, errBadPacket
		}
	}
	return p, nil
}

// encodePacket writes a Packet (zero numbers are left out, as proto3 does).
func encodePacket(p packet) []byte {
	out := make([]byte, 0, len(p.Payload)+16)
	if p.Sequence != 0 {
		out = binary.AppendUvarint(append(out, 1<<3|0), uint64(p.Sequence))
	}
	if p.Timestamp != 0 {
		out = binary.AppendUvarint(append(out, 2<<3|0), uint64(p.Timestamp))
	}
	out = binary.AppendUvarint(append(out, 5<<3|2), uint64(len(p.Payload)))
	return append(out, p.Payload...)
}

// downsampler turns the adapter's 48 kHz stereo into 16 kHz mono for speech-to-text: the two channels averaged,
// then each 3 samples averaged (a simple low-pass before the decimation). It keeps a partial group between calls.
type downsampler struct {
	sum  int32
	have int
}

func (d *downsampler) convert(pcm []byte) []byte {
	out := make([]byte, 0, len(pcm)/6+2)
	for i := 0; i+3 < len(pcm); i += 4 {
		left := int32(int16(binary.LittleEndian.Uint16(pcm[i:])))
		right := int32(int16(binary.LittleEndian.Uint16(pcm[i+2:])))
		d.sum += (left + right) / 2
		d.have++
		if d.have == 3 {
			out = binary.LittleEndian.AppendUint16(out, uint16(int16(d.sum/3)))
			d.sum, d.have = 0, 0
		}
	}
	return out
}

// level is the loudness of 16-bit mono PCM: the mean absolute sample (0–32768).
func level(mono []byte) int {
	if len(mono) < 2 {
		return 0
	}
	var total int64
	for i := 0; i+1 < len(mono); i += 2 {
		sample := int64(int16(binary.LittleEndian.Uint16(mono[i:])))
		if sample < 0 {
			sample = -sample
		}
		total += sample
	}
	return int(total / int64(len(mono)/2))
}

// toAdapter turns mono 16-bit PCM at rate (24 or 48 kHz) into the adapter's 48 kHz stereo.
func toAdapter(mono []byte, rate int) []byte {
	factor := max(adapterRate/max(rate, 1), 1)
	samples := len(mono) / 2
	out := make([]byte, 0, samples*factor*4)
	for i := range samples {
		current := int32(int16(binary.LittleEndian.Uint16(mono[i*2:])))
		next := current
		if i+1 < samples {
			next = int32(int16(binary.LittleEndian.Uint16(mono[i*2+2:])))
		}
		for step := range factor {
			// A straight line between two samples: enough for a voice.
			value := uint16(int16(current + (next-current)*int32(step)/int32(factor)))
			out = binary.LittleEndian.AppendUint16(out, value)
			out = binary.LittleEndian.AppendUint16(out, value)
		}
	}
	return out
}
