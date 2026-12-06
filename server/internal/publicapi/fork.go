package publicapi

// Fork: the Rust fork's public API differs from upstream's in two ways. Some upstream routes do not exist there
// (forkOff: they answer route_not_found, or 405 where another method of the path exists), and some writes need the
// fork's manage scopes (forkManage: tasks:manage, docs:manage), checked after the workspace check and before the
// body, as Rust's input! does.

import (
	"regexp"
	"strings"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

const forkWS = "/api/public/v1/workspaces/{}"

// forkOff is the upstream-only routes the fork does not serve (openapi_extra_s4_shared.txt).
var forkOff = map[string]bool{
	"GET " + forkWS + "/docs/{}/descendants":               true,
	"DELETE " + forkWS + "/docs/{}/permanent":              true,
	"POST " + forkWS + "/docs/trash/empty":                 true,
	"POST " + forkWS + "/docs/{}/rows/{}/move":             true,
	"POST " + forkWS + "/docs/{}/database/templates":       true,
	"PATCH " + forkWS + "/docs/{}/database/templates/{}":   true,
	"DELETE " + forkWS + "/docs/{}/database/templates/{}":  true,
	"POST " + forkWS + "/docs/{}/database/formula/preview": true,
	"POST " + forkWS + "/teamspaces":                       true,
	"PATCH " + forkWS + "/teamspaces/{}":                   true,
	"DELETE " + forkWS + "/teamspaces/{}":                  true,
	"POST " + forkWS + "/teamspaces/{}/move":               true,
	"POST " + forkWS + "/tasks/trash/empty":                true,
	"DELETE " + forkWS + "/projects/{}/permanent":          true,
	"GET " + forkWS + "/projects/{}/members":               true,
	"POST " + forkWS + "/projects/{}/members":              true,
	"DELETE " + forkWS + "/projects/{}/members/{}":         true,
	"POST /api/public/v1/exports":                          true,
	"GET /api/public/v1/exports/{}":                        true,
	"GET /api/public/v1/exports/{}/download":               true,
}

// forkManage is the routes that need a manage scope (public_api/*.rs input!/authorize with TasksManage or
// DocsManage).
var forkManage = map[string]apitokens.Scope{
	"DELETE " + forkWS + "/tasks/{}/attachments/{}":             apitokens.TasksManage,
	"DELETE " + forkWS + "/tasks/{}/comments/{}":                apitokens.TasksManage,
	"DELETE " + forkWS + "/tasks/{}/comments/{}/attachments/{}": apitokens.TasksManage,
	"DELETE " + forkWS + "/task-fields/{}":                      apitokens.TasksManage,
	"DELETE " + forkWS + "/projects/{}/milestones/{}":           apitokens.TasksManage,
	"DELETE " + forkWS + "/projects/{}/cycles/{}":               apitokens.TasksManage,
	"DELETE " + forkWS + "/projects/{}/statuses/{}":             apitokens.TasksManage,
	"DELETE " + forkWS + "/projects/{}/labels/{}":               apitokens.TasksManage,
	"DELETE " + forkWS + "/projects/{}":                         apitokens.TasksManage,
	"POST " + forkWS + "/projects/{}/restore":                   apitokens.TasksManage,
	"POST " + forkWS + "/projects/{}/statuses/reorder":          apitokens.TasksManage,
	"PATCH " + forkWS + "/projects/{}":                          apitokens.TasksManage,
	"POST " + forkWS + "/projects/{}/statuses":                  apitokens.TasksManage,
	"PATCH " + forkWS + "/projects/{}/statuses/{}":              apitokens.TasksManage,
	"DELETE " + forkWS + "/time-entries/{}":                     apitokens.TasksManage,
	"DELETE " + forkWS + "/views/{}":                            apitokens.TasksManage,
	"DELETE " + forkWS + "/docs/{}/database/views/{}":           apitokens.DocsManage,
	"DELETE " + forkWS + "/docs/{}/database/links/{}":           apitokens.DocsManage,
	"DELETE " + forkWS + "/docs/{}/database/properties/{}":      apitokens.DocsManage,
	"POST " + forkWS + "/docs/{}/lock":                          apitokens.DocsManage,
	"DELETE " + forkWS + "/docs/{}/threads/{}/comments/{}":      apitokens.DocsManage,
	"DELETE " + forkWS + "/docs/{}/threads/{}":                  apitokens.DocsManage,
}

var pathParam = regexp.MustCompile(`\{[^}]*\}`)

// forkKey is the pattern with every path parameter as {}.
func forkKey(pattern string) string { return pathParam.ReplaceAllString(pattern, "{}") }

// forkRouteOff: the fork does not serve this upstream route. The fork has no mail, so no public mail route either.
func forkRouteOff(pattern string) bool {
	return forkOff[forkKey(pattern)] || strings.Contains(pattern, "/api/public/v1/workspaces/{workspace_id}/mail/")
}

// forkScoped is fn behind the fork's manage scope of the route, when it has one.
func forkScoped(pattern string, fn func(*httpx.Ctx, *apitokens.Principal) error) func(*httpx.Ctx,
	*apitokens.Principal) error {
	scope, ok := forkManage[forkKey(pattern)]
	if !ok {
		return fn
	}
	// The path ids parse first (path_id!): a bad one names no resource.
	var ids []string
	for _, param := range pathParam.FindAllString(pattern, -1) {
		if name := strings.Trim(param, "{}"); strings.HasSuffix(name, "_id") && name != "workspace_id" {
			ids = append(ids, name)
		}
	}
	return func(c *httpx.Ctx, p *apitokens.Principal) error {
		for _, name := range ids {
			if _, err := pathID(c, name); err != nil {
				return err
			}
		}
		if !p.Allows(scope) {
			return tokenapi.ErrMissingScope
		}
		return fn(c, p)
	}
}
