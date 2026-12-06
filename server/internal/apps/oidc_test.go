package apps

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
)

// Fork (S6): the signing key is sealed under the app key, its JWK names it, and an ID token verifies with it.
func TestSigningKeyAndIDTokenVerify(t *testing.T) {
	appKey := &[32]byte{9}
	kid, sealed, jwk, err := generateKey(appKey)
	if err != nil {
		t.Fatal(err)
	}
	var public map[string]string
	if err := json.Unmarshal([]byte(jwk), &public); err != nil || public["kid"] != kid || public["alg"] != "RS256" ||
		public["e"] != "AQAB" {
		t.Fatalf("%v %s", err, jwk)
	}
	encoded, err := secretbox.DecryptSecret(appKey, sealed)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := base64.StdEncoding.DecodeString(encoded)
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		t.Fatal(err)
	}
	key := parsed.(*rsa.PrivateKey)
	n, _ := base64.RawURLEncoding.DecodeString(public["n"])
	if new(big.Int).SetBytes(n).Cmp(key.N) != 0 {
		t.Fatal("JWK n is not the key's modulus")
	}
	token, ok := signJWT(kid, key, map[string]any{"iss": "https://orbit.test", "iat": 1000, "exp": 1000 + tokenSeconds})
	if !ok {
		t.Fatal("not signed")
	}
	parts := strings.Split(token, ".")
	header, _ := base64.RawURLEncoding.DecodeString(parts[0])
	if string(header) != `{"alg":"RS256","kid":"`+kid+`","typ":"JWT"}` {
		t.Fatal(string(header))
	}
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if !strings.Contains(string(claims), `"exp":1600`) {
		t.Fatal(string(claims))
	}
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], signature); err != nil {
		t.Fatal(err)
	}
}

func TestCallbackURLsCarryTheAnswerStateAndIssuer(t *testing.T) {
	s := &State{origin: "https://orbit.test"}
	state := "a b/c"
	if got := s.callbackURL("https://app.test/cb", &state, [][2]string{{"code", "x"}}); got !=
		"https://app.test/cb?code=x&state=a+b%2Fc&iss=https%3A%2F%2Forbit.test" {
		t.Error(got)
	}
	if got := s.callbackURL("https://app.test/cb?k=1", nil, [][2]string{{"error", "login_required"}}); got !=
		"https://app.test/cb?k=1&error=login_required&iss=https%3A%2F%2Forbit.test" {
		t.Error(got)
	}
	if validVerifier("short") || !validVerifier(strings.Repeat("a", 43)) || validVerifier(strings.Repeat("a", 42)+"!") {
		t.Error("verifier rules")
	}
}
