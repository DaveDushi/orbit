package app

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/oauth"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Fork (S6b): OAuth connections "as agent" read the external agent's card (S8). The hooks take the database of
// the request's App and hold no state, so every App sets the same.
func init() {
	register(func(m *Mount) error {
		oauth.SetAgentHooks(oauth.AgentHooks{
			Principal: func(ctx context.Context, database *db.Database, profileID, grantID id.ID) (*apitokens.Principal, error) {
				// Principal reads only the database: no chat store needed.
				return external.New(database, nil).Principal(ctx, profileID, grantID)
			},
			Announce: external.AnnounceProfile,
		})
		return nil
	})
}
