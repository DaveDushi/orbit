package huddles

// voice_ai.go: the client of Workers AI for the agent in a huddle (.ai/huddle-voice.md). Speech-to-text streams over
// a WebSocket of the REST API (wss://api.cloudflare.com/client/v4/accounts/{account}/ai/run/{model}, Deepgram's
// listen protocol): @cf/deepgram/flux for English (it says when a turn ends), @cf/deepgram/nova-3 for other
// languages. The voice is @cf/deepgram/aura-2-en; @cf/openai/whisper-large-v3-turbo transcribes a notes piece.
// The token goes in the Authorization header only: no error, log line or answer carries it.
// Prices (developers.cloudflare.com/workers-ai, 2026-12-30): Flux $0.0077 and Nova-3 $0.0092 per streamed audio
// minute, Aura-2 $0.030 per 1,000 characters, Whisper turbo $0.0005 per audio minute.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// DefaultAIBase is Cloudflare's REST API.
const DefaultAIBase = "https://api.cloudflare.com/client/v4"

const (
	modelFlux    = "@cf/deepgram/flux"
	modelNova    = "@cf/deepgram/nova-3"
	modelAura    = "@cf/deepgram/aura-2-en"
	modelWhisper = "@cf/openai/whisper-large-v3-turbo"
	// The agent's voice (an Aura-2 speaker).
	auraSpeaker = "athena"
	// ttsRate is the sample rate asked of Aura: 24 kHz, doubled for the adapter.
	ttsRate = 24000
)

// Prices in micro-dollars.
const (
	fluxMicrosPerMinute    = 7700
	novaMicrosPerMinute    = 9200
	auraMicrosPer1kChars   = 30000
	whisperMicrosPerMinute = 500
)

// AI is the installation's Workers AI account.
type AI struct {
	AccountID string
	Token     string
}

// AIClient calls Workers AI.
type AIClient struct {
	// Base is the REST API base without a trailing slash (tests use a fake server).
	Base string
	HTTP *http.Client
}

// NewAIClient is a client of Cloudflare's API.
func NewAIClient() *AIClient {
	return &AIClient{Base: DefaultAIBase, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// AIError is a refusal of Workers AI, or no answer (Status 0).
type AIError struct {
	Status int
	Detail string
}

func (e *AIError) Error() string {
	if e.Status == 0 {
		return "Workers AI could not be reached: " + e.Detail
	}
	return fmt.Sprintf("Workers AI answered %d: %s", e.Status, e.Detail)
}

func (c *AIClient) runURL(ai AI, model string) string {
	return c.Base + "/accounts/" + url.PathEscape(ai.AccountID) + "/ai/run/" + model
}

// cause is an error without its URL (the account id) and never with the header.
func cause(err error) string {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		err = urlError.Err
	}
	return short(err.Error())
}

// run posts a JSON body to a model and returns the answer's bytes and content type.
func (c *AIClient) run(ctx context.Context, ai AI, model string, body any) ([]byte, string, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.runURL(ai, model), bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("Authorization", "Bearer "+ai.Token)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, "", &AIError{Detail: cause(err)}
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return nil, "", &AIError{Status: response.StatusCode, Detail: "the answer could not be read"}
	}
	if response.StatusCode >= 300 {
		return nil, "", &AIError{Status: response.StatusCode, Detail: apiErrors(answer)}
	}
	return answer, response.Header.Get("Content-Type"), nil
}

// apiErrors is the message of a Cloudflare API error answer.
func apiErrors(answer []byte) string {
	var failure struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(answer, &failure) == nil && len(failure.Errors) > 0 {
		return short(failure.Errors[0].Message)
	}
	return short(string(answer))
}

// Check is whether the token may run Workers AI models of the account (the model search reads, it costs nothing).
func (c *AIClient) Check(ctx context.Context, ai AI) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/accounts/"+url.PathEscape(ai.AccountID)+
		"/ai/models/search?search=aura-2-en", nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+ai.Token)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return &AIError{Detail: cause(err)}
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if response.StatusCode >= 300 {
		return &AIError{Status: response.StatusCode, Detail: apiErrors(answer)}
	}
	return nil
}

// Speak is the agent's voice for text: 16-bit mono PCM at ttsRate.
func (c *AIClient) Speak(ctx context.Context, ai AI, text string) ([]byte, error) {
	answer, contentType, err := c.run(ctx, ai, modelAura, map[string]any{"text": text, "speaker": auraSpeaker,
		"encoding": "linear16", "sample_rate": ttsRate, "container": "none"})
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(contentType, "application/json") {
		// The JSON form: {"result": {"audio": base64}} (or the audio as the result itself).
		var wrapped struct {
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(answer, &wrapped); err != nil {
			return nil, &AIError{Status: http.StatusOK, Detail: "the voice is not in the answer"}
		}
		var audio string
		var inner struct {
			Audio string `json:"audio"`
		}
		if json.Unmarshal(wrapped.Result, &inner) == nil && inner.Audio != "" {
			audio = inner.Audio
		} else if json.Unmarshal(wrapped.Result, &audio) != nil {
			return nil, &AIError{Status: http.StatusOK, Detail: "the voice is not in the answer"}
		}
		if answer, err = base64.StdEncoding.DecodeString(audio); err != nil {
			return nil, &AIError{Status: http.StatusOK, Detail: "the voice is not base64"}
		}
	}
	// A WAV header (container "none" should have none): skip it.
	if len(answer) > 44 && string(answer[:4]) == "RIFF" {
		answer = answer[44:]
	}
	return answer[:len(answer)/2*2], nil
}

// Transcribe is Whisper large v3 turbo's text of a short audio file (a notes piece); language "" detects it.
func (c *AIClient) Transcribe(ctx context.Context, ai AI, audio []byte, language string) (string, error) {
	body := map[string]any{"audio": base64.StdEncoding.EncodeToString(audio), "vad_filter": true}
	if language != "" {
		body["language"] = language
	}
	answer, _, err := c.run(ctx, ai, modelWhisper, body)
	if err != nil {
		return "", err
	}
	var result struct {
		Result struct {
			Text string `json:"text"`
		} `json:"result"`
	}
	if err := json.Unmarshal(answer, &result); err != nil {
		return "", &AIError{Status: http.StatusOK, Detail: "no text in the answer"}
	}
	return strings.TrimSpace(result.Result.Text), nil
}

// sttEvent is what speech-to-text says: text of the turn so far (Final false) or a finished turn (Final true), and
// that someone started to speak.
type sttEvent struct {
	Text    string
	Final   bool
	Started bool
}

// sttStream is one open speech-to-text WebSocket.
type sttStream struct {
	conn  *websocket.Conn
	model string
}

// listenModel is the speech-to-text model and its query for a workspace's language.
func listenModel(language string) (string, url.Values) {
	query := url.Values{"encoding": {"linear16"}, "sample_rate": {strconv.Itoa(sttRate)}}
	if language == "en" {
		query.Set("eot_threshold", "0.7")
		query.Set("eot_timeout_ms", "3000")
		return modelFlux, query
	}
	query.Set("channels", "1")
	query.Set("language", language)
	query.Set("interim_results", "true")
	query.Set("endpointing", "400")
	query.Set("smart_format", "true")
	query.Set("punctuate", "true")
	query.Set("vad_events", "true")
	return modelNova, query
}

// Listen opens a speech-to-text stream for language.
func (c *AIClient) Listen(ctx context.Context, ai AI, language string) (*sttStream, error) {
	model, query := listenModel(language)
	address := strings.Replace(c.runURL(ai, model), "http", "ws", 1) + "?" + query.Encode()
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second, Proxy: http.ProxyFromEnvironment}
	conn, response, err := dialer.DialContext(ctx, address, http.Header{"Authorization": {"Bearer " + ai.Token}})
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		return nil, &AIError{Status: status, Detail: cause(err)}
	}
	conn.SetReadLimit(1 << 20)
	return &sttStream{conn: conn, model: model}, nil
}

// Send streams 16 kHz mono PCM.
func (s *sttStream) Send(pcm []byte) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return s.conn.WriteMessage(websocket.BinaryMessage, pcm)
}

// Close ends the stream (Deepgram's CloseStream first, so the last words still come).
func (s *sttStream) Close() {
	_ = s.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = s.conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"CloseStream"}`))
	_ = s.conn.Close()
}

// Next is the next event; an error ends the stream.
func (s *sttStream) Next() (*sttEvent, error) {
	for {
		kind, data, err := s.conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		if kind != websocket.TextMessage {
			continue
		}
		if event, ok := parseSTT(data); ok {
			return event, nil
		}
	}
}

// parseSTT reads one message of Flux (event StartOfTurn, Update, EagerEndOfTurn, TurnResumed, EndOfTurn) or of
// Nova-3 (type Results with is_final and speech_final, SpeechStarted). Other messages are not events.
func parseSTT(data []byte) (*sttEvent, bool) {
	var message struct {
		Type       string `json:"type"`
		Event      string `json:"event"`
		Transcript string `json:"transcript"`
		IsFinal    bool   `json:"is_final"`
		Speech     bool   `json:"speech_final"`
		Channel    struct {
			Alternatives []struct {
				Transcript string `json:"transcript"`
			} `json:"alternatives"`
		} `json:"channel"`
	}
	if json.Unmarshal(data, &message) != nil {
		return nil, false
	}
	switch {
	case message.Event == "StartOfTurn":
		return &sttEvent{Started: true, Text: strings.TrimSpace(message.Transcript)}, true
	case message.Event == "EndOfTurn":
		return &sttEvent{Final: true, Text: strings.TrimSpace(message.Transcript)}, true
	case message.Event == "Update" || message.Event == "EagerEndOfTurn" || message.Event == "TurnResumed":
		return &sttEvent{Text: strings.TrimSpace(message.Transcript)}, true
	case message.Type == "SpeechStarted":
		return &sttEvent{Started: true}, true
	case message.Type == "Results":
		text := ""
		if len(message.Channel.Alternatives) > 0 {
			text = strings.TrimSpace(message.Channel.Alternatives[0].Transcript)
		}
		// A final piece of a turn is final text; speech_final also ends the turn.
		return &sttEvent{Text: text, Final: message.IsFinal}, true
	}
	return nil, false
}

// listenMicrosPerMinute is the price of a minute streamed to the model of a language.
func listenMicrosPerMinute(language string) int64 {
	if model, _ := listenModel(language); model == modelFlux {
		return fluxMicrosPerMinute
	}
	return novaMicrosPerMinute
}
