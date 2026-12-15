package agent

// orbit_api and orbit_api_search: the agent calls any documented Orbit operation (api_catalog.go) as its driver.
//
// Routes (agent sessions of a run's driver only):
//   - GET  /api/v1/workspaces/{id}/agent-tools/api?q=words: the best matching operations, with their parameters
//     and body schema; an exact operation id answers that operation (a denied one with its reason).
//   - POST /api/v1/workspaces/{id}/agent-tools/api: one call {operation_id, path_params, query, body,
//     conversation_id, root_message_id, call_id}.
//
// A call runs in this process, through the router with the scope layer and the billing guard, with the same agent
// session: the driver's permissions and role decide, never more. The scope layer skips its route lists only for that
// exact request (agentctx.APICall). Reads run at once. A write asks the driver (Approve, rule orbit:api:<id>, also
// for a risky one); denied operations never run. Writes are audited (agent_api.called: the operation, its path and status, never its
// body or query). The answer is JSON for the model: secret-like fields hidden, long lists cut to fit.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// The tools.
const (
	APITool       = "orbit_api"
	APISearchTool = "orbit_api_search"
)

// Limits of orbit_api.
const (
	// APIBodyMax is the largest JSON body one call sends.
	APIBodyMax = 256 * 1024
	// apiAnswerMax is the largest answer Orbit reads from the operation; a larger one is refused.
	apiAnswerMax = 4 * 1024 * 1024
	// APIResultChars is the most JSON characters of a result the model gets; long lists are cut to fit.
	APIResultChars = 24_000
	// APICallsPerMinute is how many calls one driver's agent makes in a minute.
	APICallsPerMinute = 60
	// apiSearchResults is how many operations a search answers.
	apiSearchResults = 10
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/agent-tools/api", s.apiSearch)
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/api", s.apiCall)
	})
}

// APIPolicy is the approval rule of one operation: "Always allow" per operation, none for a risky call.
func APIPolicy(workspaceID id.ID, op *APIOperation, risky string) *Policy {
	return OrbitPolicy(workspaceID, "api:"+op.ID, "Orbit: "+op.Summary+" ("+op.ID+")", risky)
}

// ApprovesAPI belongs to a workspace; it shares the Drive's table (the tool tells them apart).
func ApprovesAPI(workspaceID string) Approves { return Approves{"api", workspaceID} }

// apiLimiter counts each driver's calls in the last minute (per server).
type apiLimiter struct {
	mu    sync.Mutex
	calls map[string][]time.Time
}

// allow records a call of key; false when it already made APICallsPerMinute in the last minute.
func (l *apiLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls == nil {
		l.calls = map[string][]time.Time{}
	}
	recent := slices.DeleteFunc(l.calls[key], func(at time.Time) bool { return now.Sub(at) >= time.Minute })
	if len(recent) >= APICallsPerMinute {
		l.calls[key] = recent
		return false
	}
	l.calls[key] = append(recent, now)
	// Forget drivers with no call in the last minute, so the map stays small.
	if len(l.calls) > 1000 {
		for other, times := range l.calls {
			if len(times) == 0 || now.Sub(times[len(times)-1]) >= time.Minute {
				delete(l.calls, other)
			}
		}
	}
	return true
}

// apiView is one operation as a search answers it.
type apiView struct {
	OperationID string     `json:"operation_id"`
	Method      string     `json:"method"`
	Path        string     `json:"path"`
	Summary     string     `json:"summary"`
	Kind        string     `json:"kind"`
	Risky       string     `json:"risky,omitempty"`
	Denied      string     `json:"denied,omitempty"`
	Private     bool       `json:"private_dm_only,omitempty"`
	PathParams  []APIParam `json:"path_params,omitempty"`
	Query       []APIParam `json:"query,omitempty"`
	Body        any        `json:"body,omitempty"`
}

func apiViewOf(op *APIOperation, withBody bool) apiView {
	view := apiView{OperationID: op.ID, Method: op.Method, Path: strings.TrimPrefix(op.Path, workspacePrefix),
		Summary: op.Summary, Kind: op.Kind, Private: op.Private, PathParams: op.PathParams, Query: op.Query}
	if view.Path == "" {
		view.Path = "/"
	}
	switch op.Kind {
	case APIRisky:
		view.Risky = op.Reason
	case APIDenied:
		view.Denied = op.Reason
		view.PathParams, view.Query = nil, nil
		return view
	}
	if op.Body != nil {
		if withBody {
			view.Body = op.Body
			if data, _ := json.Marshal(op.Body); len(data) > 3_000 {
				view.Body = string(data[:2_997]) + "..."
			}
		} else {
			view.Body = "JSON (search the exact operation_id for its schema)"
		}
	}
	return view
}

// searchTerms are the lowercase words of text, split at anything but letters and digits.
func searchTerms(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// SearchAPI is the operations that best match query (denied ones only by their exact id).
func SearchAPI(query string) []apiView {
	catalog := APICatalog()
	query = strings.TrimSpace(query)
	if op := catalog.Operation(query); op != nil {
		return []apiView{apiViewOf(op, true)}
	}
	terms := searchTerms(query)
	type scored struct {
		op    *APIOperation
		score int
	}
	var found []scored
	for _, op := range catalog.Operations() {
		if op.Kind == APIDenied {
			continue
		}
		idWords := searchTerms(op.ID)
		pathWords := searchTerms(strings.TrimPrefix(op.Path, workspacePrefix))
		summaryWords := searchTerms(op.Summary)
		score := 0
		for _, term := range terms {
			stem := strings.TrimSuffix(term, "s")
			match := func(words []string) bool {
				return slices.ContainsFunc(words, func(word string) bool {
					return word == term || strings.TrimSuffix(word, "s") == stem
				})
			}
			switch {
			case match(idWords):
				score += 3
			case match(pathWords):
				score += 2
			case match(summaryWords):
				score++
			}
			if strings.EqualFold(term, op.Method) {
				score++
			}
		}
		if score > 0 {
			found = append(found, scored{op, score})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].score > found[j].score })
	views := []apiView{}
	for i, item := range found {
		if i == apiSearchResults {
			break
		}
		views = append(views, apiViewOf(item.op, i < 3))
	}
	return views
}

func (s *Service) apiSearch(c *httpx.Ctx) error {
	if _, err := s.DriverOf(c); err != nil {
		return err
	}
	if scope := agentctx.Of(c.Context()); scope != nil && scope.Tools != nil &&
		!containsString(scope.Tools, APITool) && !containsString(scope.Tools, APISearchTool) {
		return refusedJSON(c, "This agent's tools do not include orbit_api.")
	}
	query := c.R.URL.Query().Get("q")
	if strings.TrimSpace(query) == "" {
		return refusedJSON(c, "Give q: words of what to do (\"channel topic\", \"remove member\") or an operation_id.")
	}
	return c.OK(map[string]any{"status": "ok", "operations": SearchAPI(query)})
}

type apiCallBody struct {
	OperationID    string          `json:"operation_id"`
	PathParams     map[string]any  `json:"path_params" default:""`
	Query          map[string]any  `json:"query" default:""`
	Body           json.RawMessage `json:"body" default:""`
	CallID         string          `json:"call_id" default:""`
	ConversationID string          `json:"conversation_id"`
	RootMessageID  *string         `json:"root_message_id"`
}

// paramText is a path or query value as text: a string, a number or a boolean.
func paramText(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	case json.Number:
		return v.String(), true
	}
	return "", false
}

// safeSegment: value may stand as one path segment (no separators, dot segments, escapes or control characters).
func safeSegment(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > 512 {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool {
		return r == '/' || r == '\\' || r == '?' || r == '#' || r == '%' || unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

// apiRequest is one checked call: its concrete path, query and body.
type apiRequest struct {
	path  string
	query url.Values
	body  any
	raw   []byte
	// params are the path parameters as given, for the question.
	params map[string]string
}

// buildRequest checks the call's arguments against the operation; the error text is the refusal.
func buildRequest(op *APIOperation, workspaceID id.ID, body *apiCallBody) (*apiRequest, string) {
	request := &apiRequest{path: strings.ReplaceAll(op.Path, "{workspace_id}", workspaceID.String()),
		query: url.Values{}, params: map[string]string{}}
	for name, value := range body.PathParams {
		if name == "workspace_id" {
			if text, _ := paramText(value); text != workspaceID.String() {
				return nil, "orbit_api works only in this workspace: leave workspace_id out."
			}
			continue
		}
		if !slices.ContainsFunc(op.PathParams, func(p APIParam) bool { return p.Name == name }) {
			return nil, fmt.Sprintf("%s has no path parameter %q. Its path: %s %s.", op.ID, name, op.Method,
				strings.TrimPrefix(op.Path, workspacePrefix))
		}
	}
	for _, param := range op.PathParams {
		value, ok := paramText(body.PathParams[param.Name])
		if !ok {
			return nil, fmt.Sprintf("Give path_params.%s (path %s %s).", param.Name, op.Method,
				strings.TrimPrefix(op.Path, workspacePrefix))
		}
		if !safeSegment(value) {
			return nil, fmt.Sprintf("path_params.%s is not a valid path segment.", param.Name)
		}
		request.params[param.Name] = value
		request.path = strings.ReplaceAll(request.path, "{"+param.Name+"}", url.PathEscape(value))
	}
	for name, value := range body.Query {
		if !slices.ContainsFunc(op.Query, func(p APIParam) bool { return p.Name == name }) {
			names := []string{}
			for _, p := range op.Query {
				names = append(names, p.Name)
			}
			return nil, fmt.Sprintf("%s has no query parameter %q (it has: %s).", op.ID, name, strings.Join(names, ", "))
		}
		values, isList := value.([]any)
		if !isList {
			values = []any{value}
		}
		for _, item := range values {
			text, ok := paramText(item)
			if !ok {
				return nil, fmt.Sprintf("query.%s must be text, a number, a boolean or a list of them.", name)
			}
			request.query.Add(name, text)
		}
	}
	given := len(body.Body) > 0 && string(body.Body) != "null"
	switch {
	case op.Body == nil && given:
		return nil, op.ID + " takes no body."
	case op.Body != nil && op.BodyRequired && !given:
		return nil, op.ID + " needs a JSON body (orbit_api_search with its operation_id shows the schema)."
	case given:
		if len(body.Body) > APIBodyMax {
			return nil, fmt.Sprintf("The body is larger than %d KB.", APIBodyMax/1024)
		}
		if err := json.Unmarshal(body.Body, &request.body); err != nil {
			return nil, "The body is not valid JSON."
		}
		request.raw = body.Body
	}
	return request, ""
}

// questionText is the approval question: a title line (the operation, and where when place is set), then its key
// fields as "key: value" lines, secrets hidden.
func questionText(op *APIOperation, request *apiRequest, place string) string {
	var lines []string
	add := func(key string, value any) {
		if len(lines) >= 12 {
			return
		}
		text, ok := paramText(value)
		if !ok {
			data, _ := json.Marshal(value)
			text = string(data)
		}
		if secretKey(key) {
			text = hiddenValue
		}
		lines = append(lines, key+": "+truncateRunes(strings.ReplaceAll(text, "\n", " "), 120))
	}
	names := make([]string, 0, len(request.params))
	for name := range request.params {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		add(name, request.params[name])
	}
	if object, ok := request.body.(map[string]any); ok {
		keys := make([]string, 0, len(object))
		for key := range object {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			add(key, object[key])
		}
	} else if request.body != nil {
		add("body", request.body)
	}
	text := fmt.Sprintf("Orbit: %s (%s)%s, on your behalf", op.Summary, op.ID, place)
	if len(lines) > 0 {
		text += "\n" + strings.Join(lines, "\n")
	}
	return text
}

// conversationPlace is " in #name" (or " in a direct message") for a conversation of the workspace that the driver
// may see (public, or a member); "" otherwise.
func conversationPlace(ctx context.Context, q db.Querier, workspaceID, driver id.ID, conversation string) string {
	conversationID, err := id.Parse(conversation)
	if err != nil {
		return ""
	}
	var (
		kind string
		name sql.NullString
	)
	err = q.QueryRowContext(ctx, "SELECT c.kind, c.name FROM chat_conversations c WHERE c.id = $1 AND c.workspace_id = $2 "+
		"AND (c.kind = 'public' OR EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = c.id AND m.user_id = $3))",
		conversationID, workspaceID, driver).Scan(&kind, &name)
	switch {
	case err != nil:
		return ""
	case kind == "dm":
		return " in a direct message"
	}
	return " in #" + name.String
}

func (s *Service) apiCall(c *httpx.Ctx) error {
	var body apiCallBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	if scope != nil && scope.Tools != nil && !containsString(scope.Tools, APITool) {
		return refusedJSON(c, "This agent's tools do not include orbit_api.")
	}
	running, err := s.runningThreadOf(ctx, driver, body.ConversationID, body.RootMessageID)
	if err != nil {
		return unavailable(err)
	}
	if !running {
		return integrationProblem(http.StatusForbidden, "agent_run_required",
			"Tools run only in a thread whose current run the caller drives.")
	}
	op := APICatalog().Operation(strings.TrimSpace(body.OperationID))
	if op == nil {
		return refusedJSON(c, "No documented Orbit operation "+strconv.Quote(body.OperationID)+
			": find one with orbit_api_search.")
	}
	if op.Kind == APIDenied {
		return refusedJSON(c, op.ID+" is not for agents: "+op.Reason)
	}
	if op.Private {
		private, err := privateDM(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, body.ConversationID)
		if err != nil {
			return unavailable(err)
		}
		if !private {
			return refusedJSON(c, op.ID+" reads or changes the driver's private mail, notifications or account: it "+
				"runs only in a direct message of the driver and you alone. Ask them to DM you.")
		}
	}
	request, refusal := buildRequest(op, driver.WorkspaceID, &body)
	if refusal != "" {
		return refusedJSON(c, refusal)
	}
	agentKey := "default"
	if driver.Agent != nil {
		agentKey = driver.Agent.String()
	}
	if !s.apiLimits.allow(driver.WorkspaceID.String()+":"+driver.UserID.String()+":"+agentKey, time.Now()) {
		return refusedJSON(c, fmt.Sprintf("Too many orbit_api calls (more than %d in a minute): wait a minute, and "+
			"read less (filters, paging).", APICallsPerMinute))
	}
	approvalID := ""
	if op.Kind != APIRead {
		arguments := map[string]any{"operation_id": op.ID, "path": request.path, "query": request.query.Encode(),
			"body": request.body}
		place := ""
		if conversation, ok := request.params["conversation_id"]; ok {
			place = conversationPlace(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, conversation)
		}
		action := questionText(op, request, place)
		if scope != nil && scope.DryRun {
			return c.OK(map[string]any{"status": "dry_run", "action": action})
		}
		policy := APIPolicy(driver.WorkspaceID, op, op.CallRisk(request.body))
		approval, err := Approve(ctx, s.db, ApprovesAPI(driver.WorkspaceID.String()), driver.UserID,
			body.ConversationID, body.RootMessageID, APITool, Hash(Canonical(arguments)), policy)
		if err != nil {
			return unavailable(err)
		}
		if !approval.Granted {
			answer := map[string]any{"status": "approval_required", "approval_id": approval.ID, "action": action,
				"expires_at": approval.ExpiresAt}
			if request.body != nil {
				answer["details"] = Readable(map[string]any{"request": op.Method + " " + request.path,
					"body": redactSecrets(request.body)})
			}
			return c.OK(policy.Question(answer))
		}
		approvalID = approval.ID
	}
	status, contentType, data, tooLarge := s.dispatchAPI(c, op, request)
	if op.Kind != APIRead {
		s.auditAPICall(c, driver, op, request.path, status, approvalID, body.ConversationID)
	}
	return c.OK(apiAnswer(op, status, contentType, data, tooLarge))
}

// dispatchAPI makes the call in this process with the caller's agent session.
func (s *Service) dispatchAPI(c *httpx.Ctx, op *APIOperation, request *apiRequest) (int, string, []byte, bool) {
	if s.api == nil || s.api() == nil {
		return http.StatusServiceUnavailable, "", nil, false
	}
	target := request.path
	if encoded := request.query.Encode(); encoded != "" {
		target += "?" + encoded
	}
	ctx := agentctx.WithAPICall(c.Context(), &agentctx.APICall{Method: op.Method, Path: request.path,
		Read: op.Kind == APIRead})
	var reader *bytes.Reader
	if request.raw != nil {
		reader = bytes.NewReader(request.raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	inner, err := http.NewRequestWithContext(ctx, op.Method, target, reader)
	if err != nil {
		return http.StatusBadRequest, "", nil, false
	}
	inner.Host, inner.RemoteAddr = c.R.Host, c.R.RemoteAddr
	inner.Header.Set("Authorization", c.R.Header.Get("Authorization"))
	inner.Header.Set("Accept", "application/json")
	if request.raw != nil {
		inner.Header.Set("Content-Type", "application/json")
	}
	recorder := &cappedRecorder{header: http.Header{}, max: apiAnswerMax}
	s.api().ServeHTTP(recorder, inner)
	if recorder.status == 0 {
		recorder.status = http.StatusOK
	}
	return recorder.status, recorder.header.Get("Content-Type"), recorder.body.Bytes(), recorder.over
}

// cappedRecorder keeps an inner answer up to max bytes.
type cappedRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	max    int
	over   bool
}

func (w *cappedRecorder) Header() http.Header { return w.header }

func (w *cappedRecorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *cappedRecorder) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if room := w.max - w.body.Len(); len(p) > room {
		w.body.Write(p[:max(room, 0)])
		w.over = true
		return len(p), nil
	}
	return w.body.Write(p)
}

// apiAnswer is the call's answer for the sidecar: ok with the result, or failed with Orbit's problem.
func apiAnswer(op *APIOperation, status int, contentType string, data []byte, tooLarge bool) map[string]any {
	answer := map[string]any{"operation_id": op.ID, "http_status": status}
	if tooLarge {
		answer["status"] = "failed"
		answer["detail"] = fmt.Sprintf("The answer is larger than %d MB: ask for less (filters, paging, limit).",
			apiAnswerMax/1024/1024)
		return answer
	}
	var value any
	if len(bytes.TrimSpace(data)) > 0 {
		if !strings.Contains(contentType, "json") || json.Unmarshal(data, &value) != nil {
			value = truncateRunes(string(data), 2_000)
		}
	}
	value = redactSecrets(value)
	if status >= 400 {
		answer["status"] = "failed"
		answer["problem"] = value
		if status == http.StatusForbidden || status == http.StatusNotFound {
			answer["detail"] = "Orbit refused it for the driver (their role and permissions decide), or it does not exist."
		}
		return answer
	}
	result, note := fitResult(value, APIResultChars)
	answer["status"] = "ok"
	answer["result"] = result
	if note != "" {
		answer["note"] = note
	}
	return answer
}

func (s *Service) auditAPICall(c *httpx.Ctx, driver *Driver, op *APIOperation, path string, status int,
	approvalID, conversationID string) {
	ctx := c.Context()
	outcome := audit.Success
	if status >= 400 {
		outcome = audit.Failure
	}
	metadata := map[string]any{"tool": APITool, "operation_id": op.ID, "method": op.Method, "path": path,
		"http_status": status, "kind": op.Kind, "approval_id": approvalID, "conversation_id": conversationID,
		"agent_user_id": nil}
	if driver.Agent != nil {
		metadata["agent_user_id"] = driver.Agent.String()
	}
	request := c.RequestID()
	if request == "" {
		request = "agent-api"
	}
	err := func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_api.called", Outcome: outcome, ResourceType: "api_operation", RequestID: request,
			Metadata: metadata, Now: timestamp.Now()}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent api audit", "error", err.Error())
	}
}

// hiddenValue replaces a secret in a result or a question.
const hiddenValue = "[hidden by Orbit]"

// secretKey: a JSON key that names a secret (a token, a password, a key, a signing secret).
func secretKey(key string) bool {
	lower := strings.ToLower(key)
	return strings.Contains(lower, "secret") || strings.Contains(lower, "password") ||
		strings.Contains(lower, "private_key") || strings.Contains(lower, "api_key") || lower == "token" ||
		strings.HasSuffix(lower, "_token") || lower == "authorization" || lower == "inbound_url"
}

// redactSecrets is value with the values of secret keys hidden (flags such as has_password stay).
func redactSecrets(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			switch item.(type) {
			case string, map[string]any, []any:
				if secretKey(key) && item != "" {
					out[key] = hiddenValue
					continue
				}
			}
			out[key] = redactSecrets(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redactSecrets(item)
		}
		return out
	}
	return value
}

// fitResult is value cut to at most limit JSON characters: the longest list is halved until it fits; the note says
// what was cut. A value that still does not fit becomes its first characters as text.
func fitResult(value any, limit int) (any, string) {
	size := func() int {
		data, _ := json.Marshal(value)
		return len(data)
	}
	if size() <= limit {
		return value, ""
	}
	type cut struct{ kept, of int }
	var cuts []cut
	for range 40 {
		list, set := longestList(value, func(v any) { value = v })
		if len(list) < 2 {
			break
		}
		kept := len(list) / 2
		set(list[:kept])
		if len(cuts) > 0 && cuts[len(cuts)-1].kept == len(list) {
			cuts[len(cuts)-1].kept = kept
		} else {
			cuts = append(cuts, cut{kept, len(list)})
		}
		if size() <= limit {
			break
		}
	}
	parts := []string{}
	for _, item := range cuts {
		parts = append(parts, fmt.Sprintf("kept %d of %d items", item.kept, item.of))
	}
	note := "The answer was cut to fit (" + strings.Join(parts, "; ") + "). Read the rest with the operation's " +
		"query parameters (limit, offset, cursor, before/after, a filter), or narrow the request."
	if size() > limit {
		data, _ := json.Marshal(value)
		return string(data[:limit]), "The answer was cut to its first " + strconv.Itoa(limit) +
			" characters (it is not valid JSON). Narrow the request with the operation's query parameters."
	}
	return value, note
}

// longestList is the longest JSON array in value and a function that replaces it.
func longestList(value any, set func(any)) ([]any, func(any)) {
	var best []any
	var bestSet func(any)
	var walk func(v any, set func(any))
	walk = func(v any, set func(any)) {
		switch node := v.(type) {
		case []any:
			if len(node) > len(best) {
				best, bestSet = node, set
			}
			for i := range node {
				walk(node[i], func(n any) { node[i] = n })
			}
		case map[string]any:
			for key := range node {
				walk(node[key], func(n any) { node[key] = n })
			}
		}
	}
	walk(value, set)
	return best, bestSet
}
