package agent

// The Rust unit tests of integrations.rs, outbound.rs, graphql.rs, jobs.rs and mcp_oauth.rs.

import (
	"net/url"
	"strings"
	"testing"
)

func TestOnlyAClearYesApproves(t *testing.T) {
	for _, yes := range []string{"yes", "Yes!", "  YES please", "<@0199c3a0-0000-7000-8000-000000000001> yes", "approve",
		"Approved."} {
		if !IsYes(yes) {
			t.Errorf("%q is a yes", yes)
		}
	}
	for _, no := range []string{"no", "yesterday", "y", "ok", "not yes", "", "<@x>", "sure, yes"} {
		if IsYes(no) {
			t.Errorf("%q is not a yes", no)
		}
	}
	for _, stop := range []string{"stop", "Stop!", "<@u1> stop it", "cancel", "STOP please"} {
		if !IsStop(stop) {
			t.Errorf("%q stops", stop)
		}
	}
	for _, other := range []string{"yes", "don't stop", "stopped?", "nonstop", ""} {
		if IsStop(other) {
			t.Errorf("%q does not stop", other)
		}
	}
}

func TestEqualArgumentsHashTheSameInAnyKeyOrder(t *testing.T) {
	decode := func(text string) any {
		value, ok := decodeAny([]byte(text))
		if !ok {
			t.Fatal(text)
		}
		return value
	}
	a := Canonical(decode(`{"b":1,"a":{"y":[1,{"d":2,"c":3}],"x":null}}`))
	b := Canonical(decode(`{"a":{"x":null,"y":[1,{"c":3,"d":2}]},"b":1}`))
	if a != b || a != `{"a":{"x":null,"y":[1,{"c":3,"d":2}]},"b":1}` {
		t.Fatalf("%s vs %s", a, b)
	}
	if Canonical(decode(`{"a":"<b>&"}`)) != `{"a":"<b>&"}` {
		t.Fatal("no HTML escaping, as serde_json")
	}
}

func TestSlugsNameToolsWithoutTheSeparator(t *testing.T) {
	if SlugFrom("Cloudflare DNS") != "cloudflare_dns" || SlugFrom("  Shopify -- Admin  ") != "shopify_admin" {
		t.Fatal(SlugFrom("Cloudflare DNS"), SlugFrom("  Shopify -- Admin  "))
	}
	if !ValidSlug("cloudflare") || !ValidSlug("a1_b2") {
		t.Fatal("valid slugs")
	}
	for _, bad := range []string{"", "1abc", "a__b", "Abc", "a-b", "abc_", strings.Repeat("a", 33)} {
		if ValidSlug(bad) {
			t.Errorf("%q is not a slug", bad)
		}
	}
}

func TestOnlyHTTPSURLsToPublicHostsAreAccepted(t *testing.T) {
	for _, good := range []string{"https://api.cloudflare.com/client/v4", "https://mcp.example.com/mcp", "https://1.1.1.1/",
		"https://[2606:4700::1111]/"} {
		if _, err := CheckURL(good, nil); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"http://api.example.com/", "ftp://example.com/", "file:///etc/passwd",
		"https://user:pass@example.com/", "https://example.com/#x", "https://127.0.0.1/", "https://10.0.0.8/",
		"https://169.254.169.254/latest/meta-data", "https://[::1]/", "https://[::ffff:127.0.0.1]/", "https://[fd00::1]/",
		"https://100.64.0.1/", "not a url"} {
		if _, err := CheckURL(bad, nil); err == nil {
			t.Errorf("%s is refused", bad)
		}
	}
	hosts := TestHosts{"127.0.0.1", "localhost"}
	for _, good := range []string{"http://127.0.0.1:4000/mcp", "http://localhost:4000/"} {
		if _, err := CheckURL(good, hosts); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"http://10.0.0.1/", "ftp://127.0.0.1/"} {
		if _, err := CheckURL(bad, hosts); err == nil {
			t.Errorf("%s is refused", bad)
		}
	}
}

func TestAPIPathsStayBelowTheBaseURL(t *testing.T) {
	api, _ := url.Parse("https://api.example.com/client/v4/")
	joined, err := JoinAPIURL(api, "/zones/abc/dns_records", [][2]string{{"page", "2"}})
	if err != nil || joined.String() != "https://api.example.com/client/v4/zones/abc/dns_records?page=2" {
		t.Fatal(joined, err)
	}
	if joined, err := JoinAPIURL(api, "/a b", nil); err != nil || joined.String() != "https://api.example.com/client/v4/a%20b" {
		t.Fatal(joined, err)
	}
	for _, escape := range []string{"zones", "//evil.example.com/x", "/../admin", "/zones/../../admin", "/./x",
		"/%2e%2e/admin", "/%2E%2E/admin", "/a%2fb", "/a\\..\\b", "/x?token=1", "/x#y", "/https://evil.example.com",
		"/a\x00b", "/a\nb"} {
		if _, err := JoinAPIURL(api, escape, nil); err == nil {
			t.Errorf("%q escapes", escape)
		}
	}
	joined, err = JoinAPIURL(api, "/x", [][2]string{{"next", "https://evil.example.com/&a=b"}})
	if err != nil || joined.Host != "api.example.com" || !strings.HasPrefix(joined.Path, "/client/v4/") {
		t.Fatal(joined, err)
	}
	root, _ := url.Parse("https://api.example.com")
	if joined, err := JoinAPIURL(root, "/v1/me", nil); err != nil || joined.String() != "https://api.example.com/v1/me" {
		t.Fatal(joined, err)
	}
	if !oauthErrorCode("shop_not_permitted") {
		t.Fatal("short codes are shown")
	}
	for _, bad := range []string{"", "Invalid", "a b", "a-b", "secret123", strings.Repeat("a", 65)} {
		if oauthErrorCode(bad) {
			t.Errorf("%q is not shown", bad)
		}
	}
	if TokenCredential("abc", "authorization").Value != "Bearer abc" ||
		TokenCredential("abc", "X-Shopify-Access-Token").Value != "abc" {
		t.Fatal("Bearer only in Authorization")
	}
}

func query(text string) any { return map[string]any{"query": text} }

func TestASingleGraphQLQueryIsARead(t *testing.T) {
	for _, text := range []string{"{ shop { name } }", "query { shop { name } }",
		"query Shop($first: Int) { products(first: $first) { edges { node { id } } } }",
		"# mutation { deleteAll }\nquery { shop { name } }", "query { shop { name } } # mutation { deleteAll }",
		`query { products(query: "mutation { deleteAll }") { edges { cursor } } }`, "{ mine: shop { name } }",
		"{ mutation: shop { name } }", "query mutation { shop { name } }", "{ mutation }",
		"query { shop { ...Fields } } fragment Fields on Shop { name }",
		"query { node(id: 1) { ... on Product { title } } }",
		"fragment Fields on Shop { name } query { shop { ...Fields } }"} {
		if !IsReadOnlyGraphQL(query(text)) {
			t.Errorf("read: %s", text)
		}
	}
	for _, body := range []any{
		map[string]any{"query": "query { shop { name } }", "variables": map[string]any{"a": 1}},
		map[string]any{"query": "query { shop { name } }", "variables": nil, "operationName": nil},
		map[string]any{"query": "query Shop { shop { name } }", "operationName": "Shop"},
	} {
		if !IsReadOnlyGraphQL(body) {
			t.Errorf("read: %v", body)
		}
	}
}

func TestAnythingElseNeedsApproval(t *testing.T) {
	for _, text := range []string{"", "# only a comment", "query {", "query { shop { name }", "not graphql",
		"mutation { deleteAll }", "mutation Delete { deleteAll }", "subscription { orders { id } }",
		"query { shop { name } } mutation { deleteAll }", "mutation { deleteAll } query { shop { name } }",
		"query A { shop { name } } query B { shop { id } }", "{ shop { name } } { shop { id } }",
		"query { shop { name } } } mutation { deleteAll }",
		"query { ...Hidden } fragment Hidden on Mutation { deleteAll }", "query { ... on Mutation { deleteAll } }",
		"fragment Hidden on Subscription { orders { id } } query { shop { name } }", "fragment Fields on Shop { name }",
		"type Shop { name: String } query { shop { name } }", "query @custom { shop { name } }",
		"{ a {" + strings.Repeat("{ a ", 30_000) + strings.Repeat("}", 30_000) + " }",
		"{ " + strings.Repeat("a ", 40_000) + " }"} {
		if IsReadOnlyGraphQL(query(text)) {
			t.Errorf("needs approval: %.80s", text)
		}
	}
	for _, body := range []any{nil, "query { shop { name } }", []any{map[string]any{"query": "{ a }"}},
		map[string]any{}, map[string]any{"query": nil}, map[string]any{"query": 1},
		map[string]any{"variables": map[string]any{}}, map[string]any{"query": "{ shop { name } }", "variables": "{}"},
		map[string]any{"query": "{ shop { name } }", "operationName": 1},
		map[string]any{"query": "query A { shop { name } }", "operationName": "B"},
		map[string]any{"query": "{ shop { name } }", "operationName": "A"},
		map[string]any{"query": "query A { a } mutation B { b }", "operationName": "A"},
		map[string]any{"query": "query A { a } query B { b }", "operationName": "A"},
		map[string]any{"query": "{ shop { name } }", "id": "persisted"},
		map[string]any{"query": "{ shop { name } }", "extensions": map[string]any{"persistedQuery": map[string]any{}}},
	} {
		if IsReadOnlyGraphQL(body) {
			t.Errorf("needs approval: %v", body)
		}
	}
}

func TestMutationFieldsAreTheRootFieldsOfOneMutation(t *testing.T) {
	fields := func(text string) string { return strings.Join(MutationFields(query(text)), ",") }
	if got := fields("mutation { customerCreate(input: {}) { customer { id } } }"); got != "customerCreate" {
		t.Fatal(got)
	}
	if got := fields("mutation M($a: CustomerInput!, $b: CustomerInput!) { a: customerCreate(input: $a) " +
		"{ userErrors { message } } b: customerDelete(input: $b) { deletedCustomerId } }"); got != "customerCreate,customerDelete" {
		t.Fatal(got)
	}
	if got := MutationFields(map[string]any{"query": "mutation Add { customerCreate { customer { id } } }",
		"operationName": "Add", "variables": map[string]any{"a": 1}}); len(got) != 1 {
		t.Fatal(got)
	}
	for _, text := range []string{"query { shop { name } }", "{ shop { name } }", "mutation { a } mutation { b }",
		"mutation { a } query { b }", "mutation { ...F } fragment F on Mutation { customerDelete }",
		"mutation { ... on Mutation { customerDelete } }", "mutation @custom { a }", "mutation { a @include(if: true) }",
		"mutation { a } fragment F on Customer { id }", "mutation {", ""} {
		if MutationFields(query(text)) != nil {
			t.Errorf("none: %s", text)
		}
	}
	create := []string{"customerCreate"}
	mutation := query("mutation { a: customerCreate(input: {}) { customer { id } } }")
	both := query("mutation { a: customerCreate(input: {}) { customer { id } } b: customerDelete(input: {}) { deletedCustomerId } }")
	if !bodyAllowed(create, mutation) || bodyAllowed(create, both) || bodyAllowed(nil, mutation) ||
		!bodyAllowed(nil, map[string]any{"customer": map[string]any{"email": "a@b.c"}}) || !bodyAllowed(nil, nil) ||
		bodyAllowed(create, map[string]any{"customer": map[string]any{}}) || bodyAllowed(create, query("query { shop { name } }")) {
		t.Fatal("job bodies")
	}
	if plainText("hi <@u1> and <!channel> `x`", 100) != "hi ‹@u1› and ‹!channel› 'x'" || plainText("abcdef", 3) != "abc…" ||
		grouped(2224) != "2,224" || grouped(1_000_000) != "1,000,000" || grouped(12) != "12" {
		t.Fatal("plain text")
	}
}

const tiktok = "https://business-api.tiktok.com/open_mcp/tt-ads-mcp-organic-social"

func tiktokMetadata() map[string]any {
	base := tiktok + "/oauth"
	return map[string]any{"authorization_endpoint": base + "/tiktok/authorize",
		"code_challenge_methods_supported": []any{"S256"},
		"grant_types_supported":            []any{"authorization_code", "refresh_token"}, "issuer": base,
		"registration_endpoint": base + "/tiktok/register", "response_types_supported": []any{"code"},
		"scopes_supported": []any{"user.info.basic", "video.list"}, "token_endpoint": base + "/tiktok/token",
		"token_endpoint_auth_methods_supported": []any{"none"}}
}

func TestMCPSignInHelpers(t *testing.T) {
	metadata, scope := ChallengeParams(`Bearer resource_metadata="https://business-api.tiktok.com/.well-known/oauth-protected-resource/open_mcp/x"`)
	if metadata == nil || *metadata != "https://business-api.tiktok.com/.well-known/oauth-protected-resource/open_mcp/x" || scope != nil {
		t.Fatal(metadata, scope)
	}
	metadata, scope = ChallengeParams(`bearer error="invalid_token", scope="files:read files:write",resource_metadata=https://a.example/m, realm="a \"b\""`)
	if metadata == nil || *metadata != "https://a.example/m" || scope == nil || *scope != "files:read files:write" {
		t.Fatal(metadata, scope)
	}
	if m, s := ChallengeParams("Bearer"); m != nil || s != nil {
		t.Fatal("empty")
	}
	if m, s := ChallengeParams(`Bearer scope=""`); m != nil || s != nil {
		t.Fatal("empty scope")
	}
	mcp, _ := url.Parse(tiktok + "?x=1")
	var urls []string
	for _, u := range ProtectedResourceURLs(mcp) {
		urls = append(urls, u.String())
	}
	if strings.Join(urls, " ") != "https://business-api.tiktok.com/.well-known/oauth-protected-resource/open_mcp/tt-ads-mcp-organic-social "+
		"https://business-api.tiktok.com/.well-known/oauth-protected-resource" {
		t.Fatal(urls)
	}
	issuer, _ := url.Parse(tiktok + "/oauth")
	urls = nil
	for _, u := range AuthorizationServerURLs(issuer) {
		urls = append(urls, u.String())
	}
	if urls[1] != "https://business-api.tiktok.com/open_mcp/tt-ads-mcp-organic-social/oauth/.well-known/oauth-authorization-server" ||
		len(urls) != 4 {
		t.Fatal(urls)
	}
	plain, _ := url.Parse(tiktok)
	for _, good := range []string{tiktok, "https://business-api.tiktok.com", "https://business-api.tiktok.com/open_mcp/"} {
		if !ResourceMatches(good, plain) {
			t.Errorf("matches: %s", good)
		}
	}
	for _, other := range []string{"https://evil.example.com/open_mcp/tt-ads-mcp-organic-social",
		"http://business-api.tiktok.com/open_mcp/tt-ads-mcp-organic-social",
		"https://business-api.tiktok.com:8443/open_mcp/tt-ads-mcp-organic-social", "https://business-api.tiktok.com/open_mcp/tt-ads",
		"https://business-api.tiktok.com/other", "https://business-api.tiktok.com/open_mcp/tt-ads-mcp-organic-social?x=1",
		"not a url"} {
		if ResourceMatches(other, plain) {
			t.Errorf("no match: %s", other)
		}
	}
	found, err := CheckedMetadata(tiktokMetadata(), tiktok+"/oauth", nil)
	if err != nil || found.TokenEndpoint != tiktok+"/oauth/tiktok/token" || *found.RegistrationEndpoint != tiktok+"/oauth/tiktok/register" ||
		len(found.AuthMethods) != 1 || found.IssRequired {
		t.Fatal(found, err)
	}
	for name, change := range map[string]func(map[string]any){
		"issuer":    func(m map[string]any) { m["issuer"] = tiktok + "/oauth/" },
		"no pkce":   func(m map[string]any) { delete(m, "code_challenge_methods_supported") },
		"plain":     func(m map[string]any) { m["code_challenge_methods_supported"] = []any{"plain"} },
		"http":      func(m map[string]any) { m["token_endpoint"] = "http://business-api.tiktok.com/token" },
		"local":     func(m map[string]any) { m["token_endpoint"] = "https://127.0.0.1/token" },
		"no code":   func(m map[string]any) { m["response_types_supported"] = []any{"token"} },
		"authorize": func(m map[string]any) { delete(m, "authorization_endpoint") },
	} {
		document := tiktokMetadata()
		change(document)
		if _, err := CheckedMetadata(document, tiktok+"/oauth", nil); err == nil {
			t.Errorf("refused: %s", name)
		}
	}
	local := map[string]any{"issuer": "http://127.0.0.1:4000", "authorization_endpoint": "http://127.0.0.1:4000/authorize",
		"token_endpoint": "http://127.0.0.1:4000/token", "code_challenge_methods_supported": []any{"S256"},
		"authorization_response_iss_parameter_supported": true}
	if found, err := CheckedMetadata(local, "http://127.0.0.1:4000", TestHosts{"127.0.0.1"}); err != nil || !found.IssRequired {
		t.Fatal(found, err)
	}
	// RFC 7636, appendix B.
	if CodeChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk") != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatal("S256")
	}
	issuerText := "https://a.example"
	if !IssOK(&issuerText, issuerText, true) || IssOK(nil, issuerText, true) || !IssOK(nil, issuerText, false) {
		t.Fatal("iss")
	}
}
