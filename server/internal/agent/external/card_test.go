package external

import "testing"

func TestCardChecks(t *testing.T) {
	if got, err := CheckedScopes([]string{"drive:write", "chat:read"}); err != nil || got != "tasks:read chat:read drive:write" {
		t.Fatalf("scopes: %q %v", got, err)
	}
	// The powers are scopes of their own; sending mail brings reading it.
	if got, err := CheckedScopes([]string{"routines", "mail:send", "browser"}); err != nil ||
		got != "tasks:read mail:read mail:send browser routines" {
		t.Fatalf("powers: %q %v", got, err)
	}
	if _, err := CheckedScopes([]string{"webhooks:manage"}); err == nil {
		t.Fatal("a scope outside the card was taken")
	}
	key := &[32]byte{1}
	bad := "slack"
	if _, _, err := CheckedPushSigning(&bad, nil, key); err == nil {
		t.Fatal("unknown push format")
	}
	for _, secret := range []string{"short", "has a space in it ok", string(make([]byte, 257))} {
		if _, _, err := CheckedPushSigning(nil, &secret, key); err == nil {
			t.Fatalf("secret %q taken", secret)
		}
	}
	good, blank := "  0123456789abcdef  ", "   "
	if _, secret, err := CheckedPushSigning(nil, &good, key); err != nil || *secret != "0123456789abcdef" {
		t.Fatalf("secret: %v", err)
	}
	if _, secret, err := CheckedPushSigning(nil, &blank, nil); err != nil || secret != nil {
		t.Fatalf("blank secret leaves it: %v", err)
	}
	if _, _, err := CheckedPushSigning(nil, &good, nil); err == nil {
		t.Fatal("a secret without the app key")
	}
	empty, public, local := "", "https://example.com/hook", "http://127.0.0.1:9/x"
	if push, err := CheckedPushURL(&empty, nil); err != nil || !push.Set || push.URL != nil {
		t.Fatalf("empty url turns push off: %v", err)
	}
	if push, err := CheckedPushURL(&public, key); err != nil || *push.URL != public {
		t.Fatalf("public url: %v", err)
	}
	t.Setenv(AllowLocalEnv, "")
	if _, err := CheckedPushURL(&local, key); err == nil {
		t.Fatal("a local url without allow-local")
	}
	if _, err := CheckedPushURL(&public, nil); err == nil {
		t.Fatal("push without the app key")
	}
	token, prefix := NewToken()
	if len(token) != len(TokenPrefix)+43 || prefix != token[:len(TokenPrefix)+4] {
		t.Fatalf("token %q %q", token, prefix)
	}
}
