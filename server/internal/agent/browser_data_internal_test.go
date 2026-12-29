package agent

import (
	"strings"
	"testing"
)

// Hard rules on data the agent reads (browser_data.go): secrets never reach it, order ids and prices stay.
func TestRedactBrowserData(t *testing.T) {
	for _, tc := range []struct{ in, gone, kept string }{
		{`{"accessToken": "tok-1", "name": "Ann"}`, "tok-1", "Ann"},
		{`{"session_id": "s-77", "sid": "s-78", "PHPSESSID": "s-79"}`, "s-77 s-78 s-79", "session_id"},
		{`{"csrfToken": "c-1", "X-XSRF-TOKEN": "c-2", "authenticity_token": "c-3"}`, "c-1 c-2 c-3", "csrfToken"},
		{`{"password": "hunter2", "card_number": "4111111111111111", "cvv": 123}`, "hunter2 4111 123", "password"},
		{"Authorization: Basic dXNlcjpwYXNz\nCookie: a=1; b=2\nSet-Cookie: sid=9; HttpOnly\nX-CSRF-Token: c-4\nAccept: text/html",
			"dXNlcjpwYXNz a=1 sid=9 c-4", "Accept: text/html"},
		{"GET https://shop.example/api?page=2&api_key=k-1&token=k-2 → 200", "k-1 k-2", "page=2"},
		{"bearer: Bearer abcdefghij0123 and eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.sig_part", "abcdefghij0123 eyJhbGci", "Bearer"},
		{"paid with 4242-4242-4242-4242 and 3782 822463 10005", "4242 3782", "paid with"},
		{`{"id": 5678901234567, "variant_id": 44123456789012, "total": "1234.50", "gid": "gid://shopify/Order/5678901234567"}`,
			"", "5678901234567 44123456789012 1234.50"},
		{`{"author": "Dana", "keyword": "shoes", "description": "auth flow"}`, "", "Dana shoes auth flow"},
	} {
		out, n := redactBrowserData(tc.in)
		for _, secret := range strings.Fields(tc.gone) {
			if strings.Contains(out, secret) {
				t.Errorf("%q: %q stays in %q", tc.in, secret, out)
			}
		}
		for _, kept := range strings.Fields(tc.kept) {
			if !strings.Contains(out, kept) {
				t.Errorf("%q: %q lost in %q", tc.in, kept, out)
			}
		}
		if (tc.gone == "") != (n == 0) {
			t.Errorf("%q: %d redactions", tc.in, n)
		}
	}
	if long := clipBrowserData(strings.Repeat("é", browserDataMax+10)); !strings.HasSuffix(long, "(cut at 50000 characters)") {
		t.Errorf("not cut: %d", len(long))
	}
}
