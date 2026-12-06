package publicapi_test

import (
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
)

// requireManageScopes skips a test whose tokens need the fork's manage scopes while apitokens cannot parse them yet
// (S8 adds them; the test runs again after that merge).
func requireManageScopes(t *testing.T) {
	t.Helper()
	var scope apitokens.Scope
	if scope.UnmarshalText([]byte(apitokens.TasksManage)) != nil {
		t.Skip("Fork: needs the tasks:manage / docs:manage scopes of S8 (apitokens)")
	}
}
