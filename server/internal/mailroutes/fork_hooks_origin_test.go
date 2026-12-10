package mailroutes

import (
	"testing"

	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Fork: the providers post to the public hooks gateway, as the app's own origin sits behind a login.
func TestProviderURLsUseTheHooksOrigin(t *testing.T) {
	provider := &mailstore.MailProvider{ID: id.New(), Kind: mailstore.ProviderKindCloudflare}
	h := &handlers{State: &State{PublicOrigin: "https://orbit.test", HooksOrigin: "https://hooks.orbit.test"}}
	if got, want := h.webhookURL(provider, nil), "https://hooks.orbit.test/api/v1/mail/inbound/cloudflare/"+provider.ID.String(); got != want {
		t.Errorf("webhook URL %s, want %s", got, want)
	}
	postmark := &mailstore.ProviderSecrets{BasicUser: "u", BasicPassword: "p"}
	if got := h.webhookURL(&mailstore.MailProvider{ID: provider.ID, Kind: mailstore.ProviderKindPostmark}, postmark); got != "https://u:p@hooks.orbit.test/api/v1/mail/inbound/postmark/"+provider.ID.String() {
		t.Errorf("postmark URL %s", got)
	}
	if got := h.eventsBaseURL(); got != "https://hooks.orbit.test/api/v1/mail/events" {
		t.Errorf("events URL %s", got)
	}
	// Without a hooks origin: the app's origin, as upstream.
	h.HooksOrigin = ""
	if got := h.eventsBaseURL(); got != "https://orbit.test/api/v1/mail/events" {
		t.Errorf("events URL without hooks origin %s", got)
	}
}
