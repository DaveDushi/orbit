package mail

import "testing"

// Cloudflare Email Routing puts its own Received field on top and its Received-SPF below it (seen on the first
// real message, 2026-12-10): the SPF result counts only from that block and only for the reported envelope domain.
func TestCloudflareSpfIsReadBelowItsOwnReceivedField(t *testing.T) {
	const cfReceived = "Received: from DM1PR.outbound.protection.outlook.com (2a01:111:f403:c111::5)\r\n" +
		"\tby cloudflare-email.net (unknown) id x\r\n\tfor <david@mail.example.com>; Thu, 10 Dec 2026 17:57:41 +0000\r\n"
	const cfSpf = "Received-SPF: pass (mx.cloudflare.net: domain of ann@sender.example designates 2a01:111:f403:c111::5 " +
		"as permitted sender) receiver=mx.cloudflare.net; client-ip=2a01:111:f403:c111::5; " +
		"envelope-from=\"ann@sender.example\"; helo=DM1PR.outbound.protection.outlook.com;\r\n"
	const senderReceived = "Received: from LV8PR.prod.outlook.com by DS4P.prod.outlook.com; Thu, 10 Dec 2026 17:57:40 +0000\r\n"
	const rest = "From: ann@sender.example\r\nSubject: s\r\n\r\nbody\r\n"
	arc := "ARC-Seal: i=2; a=rsa-sha256; d=cloudflare-email.net; s=cf2024-1; cv=pass; b=x\r\n"

	cases := []struct {
		name, raw, envelope string
		want                *ProviderSpf
	}{
		{"cloudflare block", cfReceived + arc + cfSpf + senderReceived + rest, "sender.example",
			&ProviderSpf{Verdict: VerdictPass, Domain: "sender.example"}},
		{"envelope domain differs", cfReceived + arc + cfSpf + senderReceived + rest, "other.example", nil},
		{"null sender", cfReceived + arc + cfSpf + senderReceived + rest, "", nil},
		{"only a field that came with the message", cfReceived + arc + senderReceived + cfSpf + rest, "sender.example", nil},
		{"top Received is not Cloudflare's", senderReceived + cfSpf + cfReceived + rest, "sender.example", nil},
		{"no Received at all", cfSpf + rest, "sender.example", nil},
	}
	for _, c := range cases {
		got := ProviderSpfOf([]byte(c.raw), SpfHeaderCloudflare(c.envelope))
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	// The other providers keep the rule "only fields above the topmost Received".
	if got := ProviderSpfOf([]byte(cfSpf+senderReceived+rest), SpfHeaderReceivedSpf); got == nil || got.Verdict != VerdictPass {
		t.Errorf("Received-SPF above the top Received: %+v", got)
	}
	if got := ProviderSpfOf([]byte(cfReceived+cfSpf+rest), SpfHeaderReceivedSpf); got != nil {
		t.Errorf("Received-SPF below the top Received, generic rule: %+v", got)
	}
}
