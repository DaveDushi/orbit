package github

// app_tokens.go: the GitHub App's own tokens (not a person's): the App JWT and installation tokens that GitHub
// limits to some repositories and permissions at mint time (POST /app/installations/{id}/access_tokens with
// "repositories" and "permissions"). Project VMs (.ai/project-vms.md) mint one per step, for one repository.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AppJWT is the GitHub App's JWT (RS256, 9 minutes, issued a minute back).
func AppJWT(appID int64, privateKey string) (string, bool) {
	block, _ := pem.Decode([]byte(privateKey))
	var der []byte
	if block != nil {
		der = block.Bytes
	} else {
		var lines []string
		for _, line := range strings.Split(privateKey, "\n") {
			if !strings.HasPrefix(line, "-----") {
				lines = append(lines, strings.TrimSpace(line))
			}
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.Join(lines, ""))
		if err != nil {
			return "", false
		}
		der = decoded
	}
	var key *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		key = parsed
	} else if parsed, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		key, _ = parsed.(*rsa.PrivateKey)
	}
	if key == nil {
		return "", false
	}
	now := time.Now().Unix()
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iat": now - 60, "exp": now + 540, "iss": strconv.FormatInt(appID, 10)})
	message := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", false
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(signature), true
}

// RepoToken is an installation token for one repository with only the given permissions (GitHub's names and
// levels, for example {"contents": "read"}). repository is "owner/name"; GitHub takes the name only. GitHub refuses
// a permission the App does not have, so a token never has more than it asked for.
func (c *Client) RepoToken(ctx context.Context, appID int64, privateKey string, installation int64, repository string,
	permissions map[string]string) (string, error) {
	jwt, ok := AppJWT(appID, privateKey)
	if !ok {
		return "", &Error{Kind: Unauthorized, Message: "the GitHub App key is invalid"}
	}
	_, name, found := strings.Cut(repository, "/")
	if !found || name == "" || len(permissions) == 0 {
		return "", &Error{Kind: Unprocessable, Message: "a repository and permissions are needed"}
	}
	value, err := c.Rest(ctx, jwt, http.MethodPost, fmt.Sprintf("app/installations/%d/access_tokens", installation),
		map[string]any{"repositories": []string{name}, "permissions": permissions})
	if err != nil {
		return "", err
	}
	token, _ := at(value, "token").(string)
	if token == "" {
		return "", &Error{Kind: Unexpected, Message: "GitHub sent no installation token"}
	}
	return token, nil
}
