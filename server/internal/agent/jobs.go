package agent

// Jobs of the team agent (Rust agent/jobs.rs): one approval for a whole piece of work (an import of 2,000
// customers) instead of one "yes" per write. The agent plans the job, the driver answers one question built by
// Orbit, the agent starts it and gets the stored script back, and each write of the script names the job and the
// hash of its code: ApproveInJob lets it run without a new "yes" only inside the job.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// JobLifetimeMs is how long a started job may run.
	JobLifetimeMs = 60 * 60 * 1_000
	// MaxJobCalls is the most approved calls of one job.
	MaxJobCalls = 1_000
	// jobTool is the approval's tool name: an approval of a job is never one of a single call.
	jobTool = "job"
	// ScriptMaxChars is the longest script (Rust scheduled::scripts::SCRIPT_MAX_CHARS).
	ScriptMaxChars = 20_000
)

// driveJobTools are Orbit Drive's writes that need a "yes", and so can be a job.
var driveJobTools = []string{"drive_trash", "drive_share"}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		jobs := "/api/v1/workspaces/{workspace_id}/agent-tools/jobs"
		r.HandleUndocumented("POST "+jobs, s.planJob)
		r.HandleUndocumented("POST "+jobs+"/{job_id}/start", s.startJob)
		r.HandleUndocumented("POST "+jobs+"/{job_id}/finish", s.finishJob)
	})
}

// JobCall is one write, as a job is checked against it.
type JobCall struct {
	// Tool is the integration's tool (api_request, an MCP tool) or the Drive tool.
	Tool   string
	Method *string
	Path   *string
	// Query: the URL has a query string, which no job allows.
	Query bool
	Body  any
}

type jobRow struct {
	id, userID, conversationID string
	rootMessageID              *string
	integrationID              *string
	workspaceID, tool          string
	method, path               *string
	mutations                  []string
	maxCalls, calls            int64
	plan                       map[string]any
	code, scriptHash, planHash string
	approvedAt                 *int64
	expiresAt                  int64
	endedAt                    *int64
	endReason                  *string
}

const jobColumns = "id, user_id, conversation_id, root_message_id, integration_id, workspace_id, tool, method, path, " +
	"mutations, max_calls, calls, plan, code, script_hash, plan_hash, approved_at, expires_at, ended_at, end_reason"

func (j *jobRow) subject() Approves {
	if j.integrationID != nil {
		return approvesIntegration(*j.integrationID)
	}
	return ApprovesDrive(j.workspaceID)
}

func (j *jobRow) threadIs(user id.ID, conversationID string, root *string) bool {
	return j.userID == user.String() && j.conversationID == conversationID && sameString(j.rootMessageID, root)
}

// covers: call of subject is this job's kind of write.
func (j *jobRow) covers(subject Approves, call JobCall) bool {
	sameSubject := false
	switch {
	case subject.Kind == "integration" && j.integrationID != nil:
		sameSubject = subject.ID == *j.integrationID
	case subject.Kind == "drive" && j.integrationID == nil:
		sameSubject = subject.ID == j.workspaceID
	}
	return sameSubject && call.Tool == j.tool && sameString(call.Method, j.method) && sameString(call.Path, j.path) &&
		!call.Query && bodyAllowed(j.mutations, call.Body)
}

// bodyAllowed: a body is the job's when it is GraphQL whose root fields are all approved mutations, or, for a job
// without mutations, not GraphQL at all.
func bodyAllowed(mutations []string, body any) bool {
	object, _ := body.(map[string]any)
	if _, graphql := object["query"].(string); !graphql {
		return len(mutations) == 0
	}
	fields := MutationFields(body)
	if len(mutations) == 0 || fields == nil {
		return false
	}
	for _, field := range fields {
		if !slices.Contains(mutations, field) {
			return false
		}
	}
	return true
}

func loadJob(ctx context.Context, q db.Querier, jobID string) (*jobRow, error) {
	var (
		j                                       jobRow
		root, integration, method, path, ending sql.NullString
		mutations, plan                         sql.NullString
		approvedAt, endedAt                     sql.NullInt64
	)
	err := q.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM agent_jobs WHERE id = $1", jobID).Scan(&j.id, &j.userID,
		&j.conversationID, &root, &integration, &j.workspaceID, &j.tool, &method, &path, &mutations, &j.maxCalls,
		&j.calls, &plan, &j.code, &j.scriptHash, &j.planHash, &approvedAt, &j.expiresAt, &endedAt, &ending)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.rootMessageID, j.integrationID, j.method, j.path, j.endReason = nullString(root), nullString(integration),
		nullString(method), nullString(path), nullString(ending)
	j.approvedAt, j.endedAt = nullInt(approvedAt), nullInt(endedAt)
	j.mutations = []string{}
	if mutations.Valid {
		_ = json.Unmarshal([]byte(mutations.String), &j.mutations)
	}
	if plan.Valid {
		_ = jsonx.Decode([]byte(plan.String), &j.plan)
	}
	return &j, nil
}

// endJob ends the job once; a job that already ended keeps its first reason.
func endJob(ctx context.Context, q db.Querier, jobID, reason string) error {
	_, err := q.ExecContext(ctx, "UPDATE agent_jobs SET ended_at = $1, end_reason = $2 WHERE id = $3 AND ended_at IS NULL",
		timestamp.Now(), reason, jobID)
	return err
}

// jobStopped: the driver wrote "stop" in the thread since the job started.
func jobStopped(ctx context.Context, q db.Querier, j *jobRow, since int64) (bool, error) {
	replies, err := scanStrings(ctx, q, "SELECT body FROM chat_messages WHERE conversation_id = $1 "+
		"AND thread_root_id IS NOT DISTINCT FROM $2 AND author_id = $3 AND kind = 'message' AND deleted_at IS NULL "+
		"AND created_at >= $4 ORDER BY created_at LIMIT 200", j.conversationID, j.rootMessageID, j.userID, since)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(replies, IsStop), nil
}

// useJob is what the job says about one write: granted (the approval id), outside the job (ask as always: ""),
// or ended (refused with the reason).
func (s *Service) useJob(ctx context.Context, job *JobRef, subject Approves, user id.ID, conversationID string,
	root *string, call JobCall) (granted, ended string, err error) {
	pool := s.db.Pool()
	row, err := loadJob(ctx, pool, job.ID)
	if err != nil || row == nil || !row.threadIs(user, conversationID, root) || !row.covers(subject, call) ||
		row.approvedAt == nil {
		return "", "", err
	}
	if job.ScriptHash != row.scriptHash {
		return "", "This is not the script the driver approved for this job: it changed. Nothing was done.", nil
	}
	now := int64(timestamp.Now())
	if row.endedAt != nil {
		reason := "done"
		if row.endReason != nil {
			reason = *row.endReason
		}
		return "", "This job has ended (" + reason + "): plan a new one for the rest.", nil
	}
	if row.expiresAt <= now {
		if err := endJob(ctx, pool, row.id, "failed"); err != nil {
			return "", "", err
		}
		return "", "This job ran out of time (60 minutes after its approval): plan a new one for the rest.", nil
	}
	stopped, err := jobStopped(ctx, pool, row, *row.approvedAt)
	if err != nil {
		return "", "", err
	}
	if stopped {
		if err := endJob(ctx, pool, row.id, "stopped"); err != nil {
			return "", "", err
		}
		return "", "The driver stopped this job (they wrote stop). Nothing more runs.", nil
	}
	// One statement: two calls at once cannot both take the last one.
	result, err := pool.ExecContext(ctx, "UPDATE agent_jobs SET calls = calls + 1 WHERE id = $1 AND calls < max_calls "+
		"AND ended_at IS NULL AND expires_at > $2", row.id, now)
	if err != nil {
		return "", "", err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return "", "This job used all of its " + strconv.FormatInt(row.maxCalls, 10) +
			" approved calls: plan a new one for the rest.", nil
	}
	return "job:" + row.id, "", nil
}

// ApproveInJob is Approve, except that a write inside an approved job runs without a new "yes". refused: the job
// it names may not go on.
func (s *Service) ApproveInJob(ctx context.Context, job *JobRef, subject Approves, user id.ID, conversationID string,
	root *string, call JobCall, argumentsHash string, policy *Policy) (approval Approval, refused string, err error) {
	if job != nil {
		granted, ended, err := s.useJob(ctx, job, subject, user, conversationID, root, call)
		if err != nil {
			return Approval{}, "", err
		}
		if granted != "" {
			return Approval{Granted: true, ID: granted}, "", nil
		}
		if ended != "" {
			return Approval{}, ended, nil
		}
	}
	approval, err = Approve(ctx, s.db, subject, user, conversationID, root, call.Tool, argumentsHash, policy)
	return approval, "", err
}

// ---------------------------------------------------------------------------------------------
// Routes.

type jobMapping struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

type jobSource struct {
	// chat (a file sent in chat) or drive.
	Kind   string  `json:"kind"`
	FileID string  `json:"file_id"`
	Sheet  *string `json:"sheet,omitempty"`
}

type planBody struct {
	ConversationID string       `json:"conversation_id"`
	RootMessageID  *string      `json:"root_message_id"`
	Title          string       `json:"title"`
	Summary        string       `json:"summary"`
	Tool           string       `json:"tool"`
	Method         *string      `json:"method"`
	Path           *string      `json:"path"`
	Mutations      []string     `json:"mutations" default:""`
	MaxCalls       int64        `json:"max_calls"`
	Records        *int64       `json:"records"`
	Mapping        []jobMapping `json:"mapping" default:""`
	LeftOut        []string     `json:"left_out" default:""`
	Samples        []string     `json:"samples" default:""`
	Source         *jobSource   `json:"source"`
	Code           string       `json:"code"`
}

type threadBody struct {
	ConversationID string  `json:"conversation_id"`
	RootMessageID  *string `json:"root_message_id"`
}

type finishBody struct {
	Status string  `json:"status"`
	Done   *int64  `json:"done"`
	Total  *int64  `json:"total"`
	Error  *string `json:"error"`
}

// plainText is text from the model in Orbit's question: no mention or channel token can ping anyone, and it stays
// short.
func plainText(text string, max int) string {
	text = strings.TrimSpace(strings.NewReplacer("<", "‹", ">", "›", "`", "'").Replace(text))
	if utf8.RuneCountInString(text) > max {
		return string([]rune(text)[:max]) + "…"
	}
	return text
}

// grouped is 2224 → 2,224.
func grouped(number int64) string {
	digits := strings.TrimPrefix(strconv.FormatInt(number, 10), "-")
	var out strings.Builder
	for index, digit := range digits {
		if index > 0 && (len(digits)-index)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	if number < 0 {
		return "-" + out.String()
	}
	return out.String()
}

func checkPlan(body *planBody) error {
	chars := func(text string) int { return utf8.RuneCountInString(strings.TrimSpace(text)) }
	switch {
	case chars(body.Title) < 1 || chars(body.Title) > 150:
		return errors.New("Give a title of 1 to 150 characters.")
	case chars(body.Summary) < 1 || chars(body.Summary) > 2_000:
		return errors.New("Give a summary of 1 to 2,000 characters.")
	case body.MaxCalls < 1 || body.MaxCalls > MaxJobCalls:
		return errors.New("max_calls must be 1 to 1,000.")
	case body.Records != nil && (*body.Records < 0 || *body.Records > 1_000_000):
		return errors.New("records must be 0 to 1,000,000.")
	case len(body.Mapping) > 100 || slices.ContainsFunc(body.Mapping, func(pair jobMapping) bool {
		return chars(pair.Source) > 200 || chars(pair.Target) > 200
	}):
		return errors.New("At most 100 mapping lines of 200 characters each.")
	case len(body.LeftOut) > 100 || slices.ContainsFunc(body.LeftOut, func(item string) bool { return chars(item) > 300 }):
		return errors.New("At most 100 left_out lines of 300 characters each.")
	case len(body.Samples) > 3 || slices.ContainsFunc(body.Samples, func(item string) bool { return chars(item) > 500 }):
		return errors.New("At most 3 samples of 500 characters each.")
	case len(body.Mutations) > 20 || slices.ContainsFunc(body.Mutations, func(name string) bool {
		if name == "" || len(name) > 100 {
			return true
		}
		for _, r := range name {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
				return true
			}
		}
		return false
	}):
		return errors.New("mutations are at most 20 GraphQL field names.")
	case strings.TrimSpace(body.Code) == "" || utf8.RuneCountInString(body.Code) > ScriptMaxChars:
		return errors.New("Give the script: 1 to 20,000 characters of JavaScript.")
	}
	if body.Source != nil {
		_, err := id.Parse(body.Source.FileID)
		if (body.Source.Kind != "chat" && body.Source.Kind != "drive") || err != nil {
			return errors.New("source is {kind: chat or drive, file_id, sheet?}.")
		}
	}
	return nil
}

// jobQuestion is the question the driver answers: Orbit's own words around the plan's facts, the service named as
// Orbit knows it.
func jobQuestion(body *planBody, service string) string {
	lines := []string{"**" + plainText(body.Title, 150) + "**", plainText(body.Summary, 2_000), ""}
	endpoint := ""
	if body.Method != nil && body.Path != nil {
		endpoint = ", " + strings.ToUpper(*body.Method) + " " + plainText(*body.Path, 300)
	}
	only := ""
	if len(body.Mutations) > 0 {
		only = ", only the GraphQL mutations " + strings.Join(body.Mutations, ", ")
	}
	lines = append(lines, "- **Service:** "+service+endpoint+only)
	size := ""
	if body.Records != nil {
		size = grouped(*body.Records) + " records, "
	}
	lines = append(lines, "- **Size:** "+size+"at most "+grouped(body.MaxCalls)+" calls, for at most 60 minutes")
	if len(body.Mapping) > 0 {
		lines = append(lines, "- **Field mapping:**")
		for _, pair := range body.Mapping {
			lines = append(lines, "  - "+plainText(pair.Source, 200)+" → "+plainText(pair.Target, 200))
		}
	}
	if len(body.Mapping) > 0 || len(body.LeftOut) > 0 {
		if len(body.LeftOut) == 0 {
			lines = append(lines, "- **Left out:** nothing")
		} else {
			items := make([]string, 0, len(body.LeftOut))
			for _, item := range body.LeftOut {
				items = append(items, plainText(item, 300))
			}
			lines = append(lines, "- **Left out:** "+strings.Join(items, "; "))
		}
	}
	if len(body.Samples) > 0 {
		lines = append(lines, "- **Samples:**")
		for _, sample := range body.Samples {
			lines = append(lines, "  - "+plainText(sample, 500))
		}
	}
	return strings.Join(lines, "\n")
}

// jobDetails is the raw job for "Details": the exact scope Orbit enforces and the script, as stored.
func jobDetails(row *jobRow, service string) string {
	scope := map[string]any{"service": service, "tool": row.tool, "method": row.method, "path": row.path,
		"mutations": row.mutations, "max_calls": row.maxCalls, "source": row.plan["source"]}
	return "Scope: " + Readable(scope) + "\nScript (sha256 " + row.scriptHash[:12] + "):\n" + row.code
}

// jobTarget is what the agent plans a job for: the integration (nil: Orbit Drive), its tool, and the service's name.
func (s *Service) jobTarget(ctx context.Context, driver *Driver, body *planBody) (*string, string, string, error, error) {
	scope := agentctx.Of(ctx)
	has := func(tool string) bool {
		return scope == nil || scope.Tools == nil || slices.Contains(scope.Tools, tool)
	}
	if slices.Contains(driveJobTools, body.Tool) {
		if !has(body.Tool) {
			return nil, "", "", errors.New("This agent's tools do not include this Drive action."), nil
		}
		if body.Method != nil || body.Path != nil || len(body.Mutations) > 0 {
			return nil, "", "", errors.New("A Drive job has no method, path or mutations."), nil
		}
		return nil, body.Tool, "Orbit Drive", nil, nil
	}
	slug, tool, found := strings.Cut(body.Tool, ToolSeparator)
	if !found {
		return nil, "", "", errors.New("tool is an integration tool (<integration>__<tool>), drive_trash or drive_share."), nil
	}
	if !has("use_integration") {
		return nil, "", "", errors.New("This agent cannot use connected services."), nil
	}
	integration, err := LoadIntegration(ctx, s.db.Pool(), driver.WorkspaceID, "slug", slug)
	if err != nil {
		return nil, "", "", nil, unavailable(err)
	}
	if integration == nil {
		return nil, "", "", errors.New("There is no such integration."), nil
	}
	if !integration.Allows(driver.Role) || !driver.Access.Allows(integration.ID) {
		return nil, "", "", errors.New("The driver or this agent may not use this integration."), nil
	}
	if err := integration.JobScope(tool, body.Method, body.Path, body.Mutations); err != nil {
		return nil, "", "", err, nil
	}
	return &integration.ID, tool, integration.Name, nil, nil
}

func refusedJSON(c *httpx.Ctx, detail string) error {
	return c.OK(map[string]any{"status": "refused", "detail": detail})
}

func (s *Service) planJob(c *httpx.Ctx) error {
	var body planBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	pool := s.db.Pool()
	if err := RequireRunning(ctx, pool, driver.WorkspaceID, driver.UserID, body.ConversationID, body.RootMessageID); err != nil {
		return err
	}
	if err := checkPlan(&body); err != nil {
		return refusedJSON(c, err.Error())
	}
	integrationID, tool, service, refusal, err := s.jobTarget(ctx, driver, &body)
	if err != nil {
		return err
	}
	if refusal != nil {
		return refusedJSON(c, refusal.Error())
	}
	var method *string
	if body.Method != nil {
		upper := strings.ToUpper(*body.Method)
		method = &upper
	}
	mapping, leftOut, samples, mutations := body.Mapping, body.LeftOut, body.Samples, body.Mutations
	if mapping == nil {
		mapping = []jobMapping{}
	}
	if leftOut == nil {
		leftOut = []string{}
	}
	if samples == nil {
		samples = []string{}
	}
	if mutations == nil {
		mutations = []string{}
	}
	plan := map[string]any{"title": strings.TrimSpace(body.Title), "summary": strings.TrimSpace(body.Summary),
		"records": body.Records, "mapping": mapping, "left_out": leftOut, "samples": samples, "source": body.Source,
		"question": jobQuestion(&body, service)}
	var planValue any
	_ = jsonx.Decode([]byte(Canonical(plan)), &planValue)
	scriptHash := Hash(body.Code)
	// The approval is bound to all of it: the plan the driver reads, the scope and the code.
	planHash := Hash(Canonical(map[string]any{"plan": planValue, "integration_id": integrationID, "tool": tool,
		"method": method, "path": body.Path, "mutations": mutations, "max_calls": body.MaxCalls,
		"script_hash": scriptHash}))
	now := int64(timestamp.Now())
	// The same plan again (the question is still open) is the same job.
	var jobID string
	err = pool.QueryRowContext(ctx, "SELECT id FROM agent_jobs WHERE workspace_id = $1 AND user_id = $2 "+
		"AND conversation_id = $3 AND root_message_id IS NOT DISTINCT FROM $4 AND plan_hash = $5 AND ended_at IS NULL "+
		"AND expires_at > $6 ORDER BY created_at DESC LIMIT 1", driver.WorkspaceID, driver.UserID, body.ConversationID,
		body.RootMessageID, planHash, now).Scan(&jobID)
	if errors.Is(err, sql.ErrNoRows) {
		jobID = id.New().String()
		var mutationsText *string
		if len(mutations) > 0 {
			text := Canonical(mutations)
			mutationsText = &text
		}
		if _, err := pool.ExecContext(ctx, "INSERT INTO agent_jobs (id, workspace_id, user_id, conversation_id, "+
			"root_message_id, integration_id, tool, method, path, mutations, max_calls, plan, code, script_hash, "+
			"plan_hash, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, "+
			"$15, $16, $17)", jobID, driver.WorkspaceID, driver.UserID, body.ConversationID, body.RootMessageID,
			integrationID, tool, method, body.Path, mutationsText, body.MaxCalls, Canonical(planValue), body.Code,
			scriptHash, planHash, now, now+ApprovalLifetimeMs); err != nil {
			return unavailable(err)
		}
	} else if err != nil {
		return unavailable(err)
	}
	row, err := loadJob(ctx, pool, jobID)
	if err != nil || row == nil {
		return unavailable(err)
	}
	answer, err := s.askJob(ctx, row, c.RequestID())
	if err != nil {
		return unavailable(err)
	}
	if answer != nil {
		return c.OK(answer)
	}
	return c.OK(map[string]any{"status": "approved", "job_id": row.id,
		"detail": "The driver approved this job already: call run_job with its job_id."})
}

// askJob asks for the job's approval: the approval_required answer, or nil when the driver said yes (the job is
// then started, once).
func (s *Service) askJob(ctx context.Context, row *jobRow, requestID string) (map[string]any, error) {
	if row.approvedAt != nil {
		return nil, nil
	}
	user, err := id.Parse(row.userID)
	if err != nil {
		return nil, sql.ErrNoRows
	}
	workspaceID, err := id.Parse(row.workspaceID)
	if err != nil {
		return nil, sql.ErrNoRows
	}
	// One yes for many writes is a bulk change: it always asks.
	policy := OrbitPolicy(workspaceID, jobTool, "Jobs", RiskBulk)
	approval, err := Approve(ctx, s.db, row.subject(), user, row.conversationID, row.rootMessageID, jobTool, row.planHash,
		policy)
	if err != nil {
		return nil, err
	}
	service := "Orbit Drive"
	if row.integrationID != nil {
		found, err := LoadIntegration(ctx, s.db.Pool(), workspaceID, "id", *row.integrationID)
		if err != nil {
			return nil, err
		}
		service = "a connected service"
		if found != nil {
			service = found.Name
		}
	}
	if !approval.Granted {
		question, _ := row.plan["question"].(string)
		return policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"job_id": row.id, "max_calls": row.maxCalls, "action": question, "details": jobDetails(row, service),
			"expires_at": approval.ExpiresAt}), nil
	}
	now := int64(timestamp.Now())
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_jobs SET approved_at = $1, expires_at = $2 "+
		"WHERE id = $3 AND approved_at IS NULL", now, now+JobLifetimeMs, row.id); err != nil {
		return nil, err
	}
	s.recordIntegration(ctx, workspaceID, user, "agent_job.approved", audit.Success, deref(row.integrationID), requestID,
		map[string]any{"job_id": row.id, "approval_id": approval.ID, "service": service, "tool": row.tool,
			"method": row.method, "path": row.path, "mutations": row.mutations, "max_calls": row.maxCalls,
			"script_hash": row.scriptHash, "conversation_id": row.conversationID, "root_message_id": row.rootMessageID})
	return nil, nil
}

func jobNotFound() error {
	return integrationProblem(http.StatusNotFound, "agent_job_not_found", "There is no such job of the driver in this thread.")
}

// startJob starts an approved job and gives its stored script back; before the driver's yes, the question again.
func (s *Service) startJob(c *httpx.Ctx) error {
	var body threadBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	pool := s.db.Pool()
	if err := RequireRunning(ctx, pool, driver.WorkspaceID, driver.UserID, body.ConversationID, body.RootMessageID); err != nil {
		return err
	}
	row, err := loadJob(ctx, pool, c.Path("job_id"))
	if err != nil {
		return unavailable(err)
	}
	if row == nil || row.workspaceID != driver.WorkspaceID.String() ||
		!row.threadIs(driver.UserID, body.ConversationID, body.RootMessageID) {
		return jobNotFound()
	}
	if row.endReason != nil {
		return refusedJSON(c, "This job has ended ("+*row.endReason+"). Plan a new job for what is left.")
	}
	answer, err := s.askJob(ctx, row, c.RequestID())
	if err != nil {
		return unavailable(err)
	}
	if answer != nil {
		return c.OK(answer)
	}
	if row, err = loadJob(ctx, pool, c.Path("job_id")); err != nil {
		return unavailable(err)
	}
	if row == nil {
		return jobNotFound()
	}
	if row.expiresAt <= int64(timestamp.Now()) {
		if err := endJob(ctx, pool, row.id, "failed"); err != nil {
			return unavailable(err)
		}
		return refusedJSON(c, "This job ran out of time (60 minutes after its approval). Plan a new job for what is left.")
	}
	return c.OK(map[string]any{"status": "ok", "job": map[string]any{"id": row.id, "title": row.plan["title"],
		"code": row.code, "script_hash": row.scriptHash, "source": row.plan["source"], "records": row.plan["records"],
		"max_calls": row.maxCalls, "calls": row.calls, "expires_at": row.expiresAt}})
}

// finishJob: the agent ends a job; no call of it runs after this.
func (s *Service) finishJob(c *httpx.Ctx) error {
	var body finishBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	pool := s.db.Pool()
	row, err := loadJob(ctx, pool, c.Path("job_id"))
	if err != nil {
		return unavailable(err)
	}
	if row == nil || row.workspaceID != driver.WorkspaceID.String() || row.userID != driver.UserID.String() {
		return jobNotFound()
	}
	if body.Status != "done" && body.Status != "failed" {
		return invalid("status is done or failed.")
	}
	if err := endJob(ctx, pool, row.id, body.Status); err != nil {
		return unavailable(err)
	}
	ended, err := loadJob(ctx, pool, c.Path("job_id"))
	if err != nil {
		return unavailable(err)
	}
	if ended == nil {
		ended = row
	}
	result := audit.Failure
	if ended.endReason != nil && *ended.endReason == "done" {
		result = audit.Success
	}
	var errorText *string
	if body.Error != nil {
		text := truncateRunes(*body.Error, 300)
		errorText = &text
	}
	s.recordIntegration(ctx, driver.WorkspaceID, driver.UserID, "agent_job.finished", result, deref(ended.integrationID),
		c.RequestID(), map[string]any{"job_id": ended.id, "end_reason": ended.endReason, "calls": ended.calls,
			"max_calls": ended.maxCalls, "done": body.Done, "total": body.Total, "error": errorText})
	return c.OK(map[string]any{"status": "ok", "end_reason": ended.endReason, "calls": ended.calls})
}
