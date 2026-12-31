// Package agent is the team agent, Orbit's side. The agent itself runs in a Node
// sidecar (apps/agent); Orbit keeps who it is in chat (the bot user), the queue of chat messages for it, the state
// of its threads, each person's sealed ChatGPT sign-in, and the short sessions it uses to act as one person.
// Design and its reasons: .ai/agent-design.md.
//
// Routes:
//   - /api/v1/agent…: the signed-in person's ChatGPT connection (session).
//   - /api/internal/agent/…: the sidecar only, with the shared secret as `Authorization: Bearer`. Not in the public
//     OpenAPI contract. Orbit calls the sidecar with `x-orbit-agent-secret`.
package agent

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

// SecretHeader carries the shared secret on Orbit's calls to the sidecar.
const SecretHeader = "x-orbit-agent-secret"

// Config is how Orbit reaches the sidecar. Without it the agent is off.
type Config struct {
	// URL is the sidecar's base URL, for example http://127.0.0.1:8790.
	URL string
	// Secret is shared by Orbit and the sidecar; each sends it to the other.
	Secret string
}

// ConfigFromEnv is ORBIT_AGENT_URL with ORBIT_AGENT_SECRET (or ORBIT_AGENT_SECRET_FILE); nil when ORBIT_AGENT_URL is
// not set.
func ConfigFromEnv() (*Config, error) {
	url := strings.TrimSpace(os.Getenv("ORBIT_AGENT_URL"))
	if url == "" {
		return nil, nil
	}
	secret := os.Getenv("ORBIT_AGENT_SECRET")
	if path, ok := os.LookupEnv("ORBIT_AGENT_SECRET_FILE"); ok {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("ORBIT_AGENT_SECRET_FILE %s: %w", path, err)
		}
		secret = string(data)
	}
	secret = strings.TrimSpace(secret)
	if len(secret) < 32 {
		return nil, errors.New("ORBIT_AGENT_SECRET must have at least 32 characters")
	}
	return &Config{URL: strings.TrimRight(url, "/"), Secret: secret}, nil
}

// Service is everything the agent routes need.
type Service struct {
	db       *db.Database
	config   *Config
	auth     *session.Authenticator
	chat     *chat.AgentChat
	tasks    *tasks.Store
	identity *identity.Store
	// appKey seals the ChatGPT credentials; without it nobody can connect.
	appKey *[32]byte
	http   *http.Client
	// publicOrigin is Orbit's public URL (task links in task run headers).
	publicOrigin string
	// clientMetadataURL is the client ID of Orbit's MCP client metadata document; "": none (mcp_oauth.go).
	clientMetadataURL string
	// sandbox: agent sandboxes are on (the broker key is set).
	sandbox bool
	// uploads stores avatars of agent bot users; nil: they cannot be changed.
	uploads *files.UploadService
	// outbound makes the calls of the integrations; tokens and connectLocks are this server's OAuth state.
	outbound     *Outbound
	tokens       *TokenCache
	connectLocks *refreshLocks
	// appLinks is when this server last read each MCP server's app links (mcp_apps.go, refreshAppLinks).
	appLinks *appLinkChecks
	// drive is the server's Drive (the agent Drive tools); nil: Drive is not available.
	drive *drive.Service
	// mail is the server's mail store (the agent mail tools, mail_tools.go); nil: mail is not available.
	mail *mailstore.Store
	// skillSources are the GitHub hosts skills install from.
	skillSources SkillSources
	// sandboxKeysValue is the broker key's derived keys; nil: agent sandboxes are off.
	sandboxKeysValue *SandboxKeys
	// handOver turns a message to another Orbit agent into a handover (package scheduled); nil: refused.
	handOver HandOverFunc
	// api is the router inside the platform layer, for orbit_api's calls (api_call.go); nil: orbit_api is off.
	api func() http.Handler
	// apiLimits counts orbit_api calls per driver.
	apiLimits *apiLimiter
	// browser relays the browser tools to the drivers' desktop apps (browser.go).
	browser *browserRelay
	// cloud runs browser steps on the driver's cloud browser (browser_cloud.go); nil: none.
	cloud CloudBrowser
	// code: the code workspaces (code_tools.go); nil: none.
	code CodeWorkspaces
}

// Options are the parts of a Service.
type Options struct {
	Config       *Config
	Auth         *session.Authenticator
	Chat         *chat.Store
	AppKey       *[32]byte
	PublicOrigin string
	Sandbox      bool
	Uploads      *files.UploadService
	Drive        *drive.Service
	Mail         *mailstore.Store
	SandboxKeys  *SandboxKeys
	// API is the router inside the platform layer (scope layer, billing guard), once the app is built: orbit_api
	// calls it in process.
	API func() http.Handler
}

// New is the agent service on database.
func New(database *db.Database, options Options) *Service {
	return &Service{
		db:           database,
		config:       options.Config,
		auth:         options.Auth,
		chat:         chat.NewAgentChat(options.Chat),
		tasks:        tasks.NewStore(database),
		identity:     identity.NewStore(database),
		appKey:       options.AppKey,
		http:         &http.Client{Timeout: 20 * time.Second},
		publicOrigin: strings.TrimRight(options.PublicOrigin, "/"),
		clientMetadataURL: ClientMetadataURL(os.Getenv("ORBIT_AGENT_MCP_CLIENT_METADATA_URL"),
			strings.TrimRight(options.PublicOrigin, "/")),
		sandbox:          options.Sandbox || options.SandboxKeys != nil,
		uploads:          options.Uploads,
		outbound:         NewOutbound(TestHostsFromEnv()),
		tokens:           &TokenCache{},
		connectLocks:     &refreshLocks{},
		appLinks:         &appLinkChecks{},
		api:              options.API,
		apiLimits:        &apiLimiter{},
		browser:          newBrowserRelay(),
		drive:            options.Drive,
		mail:             options.Mail,
		skillSources:     SkillSourcesFromEnv(),
		sandboxKeysValue: options.SandboxKeys,
	}
}

// Enabled: the sidecar is configured.
func (s *Service) Enabled() bool { return s.config != nil }

// apiError is the agent's problem: the title is the status's reason phrase.
func apiError(status int, code, detail string) *httpx.Error {
	title := http.StatusText(status)
	if status == http.StatusRequestEntityTooLarge {
		title = "Payload Too Large" // the RFC 9110 phrase, not Go's "Request Entity Too Large"
	}
	return httpx.NewError(status, code, title, detail)
}

func unavailable(cause error) error {
	if cause != nil {
		slog.Warn("agent", "error", cause.Error())
	}
	return apiError(http.StatusServiceUnavailable, "unavailable", "Try again in a moment.")
}

func agentOff() error {
	return apiError(http.StatusNotFound, "agent_disabled", "The agent is not set up on this server.")
}

func notFound() error { return apiError(http.StatusNotFound, "not_found", "Not found.") }

// pathID parses a path id; one that does not parse is 404 not_found.
func pathID(c *httpx.Ctx, name string) (id.ID, error) {
	parsed, err := id.Parse(c.Path(name))
	if err != nil {
		return id.ID{}, notFound()
	}
	return parsed, nil
}

// sidecarOnly checks the shared secret in constant time.
func (s *Service) sidecarOnly(c *httpx.Ctx) error {
	if s.config == nil {
		return agentOff()
	}
	given, _ := httpx.BearerToken(c.R.Header)
	if subtle.ConstantTimeCompare([]byte(given), []byte(s.config.Secret)) != 1 {
		return apiError(http.StatusUnauthorized, "authentication_required", "The agent secret is missing or wrong.")
	}
	return nil
}

// callSidecar calls a route of the sidecar with the secret; nil when it does not answer 2xx with JSON.
func (s *Service) callSidecar(ctx context.Context, method, path string, timeout time.Duration) map[string]any {
	if s.config == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, s.config.URL+path, nil)
	if err != nil {
		return nil
	}
	request.Header.Set(SecretHeader, s.config.Secret)
	response, err := s.http.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		slog.Warn("agent sidecar route", "path", path, "status", response.StatusCode)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil
	}
	var value map[string]any
	if json.Unmarshal(body, &value) != nil {
		return nil
	}
	return value
}

// SidecarOnly checks the sidecar's shared secret (for the routines' run report).
func (s *Service) SidecarOnly(c *httpx.Ctx) error { return s.sidecarOnly(c) }
