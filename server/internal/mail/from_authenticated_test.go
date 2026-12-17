package mail

import "testing"

// FromAuthenticated: DMARC pass for the From domain, or without a DMARC policy a DKIM or SPF pass for that very domain.
func TestFromAuthenticatedNeedsAProofForTheFromDomainItself(t *testing.T) {
	domain := func(d string) *string { return &d }
	cases := []struct {
		name string
		auth AuthOutcome
		want bool
	}{
		{"dmarc pass", AuthOutcome{Dmarc: DmarcVerdictPass, AlignedDomain: domain("Amazon.com.")}, true},
		{"dmarc pass, other domain", AuthOutcome{Dmarc: DmarcVerdictPass, AlignedDomain: domain("evil.test")}, false},
		{"dmarc fail, dkim pass", AuthOutcome{Dmarc: DmarcVerdictFail(DmarcPolicyNone), Dkim: VerdictPass,
			DkimDomain: domain("amazon.com")}, false},
		{"no dmarc, aligned dkim", AuthOutcome{Dmarc: DmarcVerdictNone, Dkim: VerdictPass, DkimDomain: domain("amazon.com")}, true},
		{"no dmarc, aligned spf", AuthOutcome{Dmarc: DmarcVerdictNone, Spf: VerdictPass, SpfDomain: domain("amazon.com")}, true},
		{"no dmarc, spf of a subdomain", AuthOutcome{Dmarc: DmarcVerdictNone, Spf: VerdictPass,
			SpfDomain: domain("mail.amazon.com")}, false},
		{"no dmarc, softfail", AuthOutcome{Dmarc: DmarcVerdictNone, Spf: VerdictSoftFail, SpfDomain: domain("amazon.com")}, false},
		{"dmarc temperror", AuthOutcome{Dmarc: DmarcVerdictTempError, Dkim: VerdictPass, DkimDomain: domain("amazon.com")}, false},
	}
	for _, c := range cases {
		if got := FromAuthenticated(c.auth, "amazon.com"); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
