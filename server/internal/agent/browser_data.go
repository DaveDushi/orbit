package agent

// browser_data.go: "Let agents read this site's data responses" (browser_network_requests, browser_network_response,
// browser_eval). Since 2026-12-29 it is on by default (David: Donna asked him to turn it on in Settings first): on
// every site that is not denied, unless the person turned the site off (agent_browser_sites.read_data = 0) or turned
// off their global switch "Agents may read sites' data responses" (agent_browser_prefs). Then the network tools ask
// with a normal approval card in the chat (Allow once / Always allow / Deny), never "go to Settings". browser_eval
// keeps its own question (the code, each time), so it needs no second card.
//
// The desktop app (0.1.20+) gets the sites it may read as the command's `data` list and refuses any other site with
// its own text. The server cannot know the agent tab's site before the step, so it reads the site from that refusal,
// decides here, and sends the step again with the site in `data` (or asks first). Desktop 0.1.31 needs no update.
//
// What the agent gets back is redacted again here (the desktop redacts too): secret keys and headers, bearer tokens,
// JWTs and card numbers; and it is cut to browserDataMax characters. The audit row counts the redactions.

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// browserDataTools read a site's data (the desktop checks its `data` list for them).
var browserDataTools = []string{"browser_network_requests", "browser_network_response", "browser_eval"}

// browserDataMax is the most text a data tool returns to the agent (the desktop cuts at the same size).
const browserDataMax = 50_000

// desktopDataRefusal is the desktop's refusal (0.1.20–0.1.31, agent_run.rs) on a site that is not in `data`.
var desktopDataRefusal = regexp.MustCompile(`^The driver has not let agents read (.+)'s data:`)

// browserDataRuleKey: "Always allow" on a data card lets this agent read the site's data responses.
func browserDataRuleKey(agent, site string) string { return "browser:data:" + agent + ":" + site }

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("PUT /api/v1/agent-browser/read-data", s.saveBrowserReadData)
	})
}

// browserReadsData is the person's global switch (on when never set).
func (s *Service) browserReadsData(ctx context.Context, user id.ID) (bool, error) {
	var on int64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT read_data FROM agent_browser_prefs WHERE user_id = $1", user).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return on == 1, err
}

// browserDataOn: agents may read the site's data without a question (the global switch, and the site not turned off;
// a rule covers its subdomains, as the desktop's lists do).
func (s *Service) browserDataOn(ctx context.Context, user id.ID, site string) (bool, error) {
	on, err := s.browserReadsData(ctx, user)
	if err != nil || !on {
		return false, err
	}
	off, err := scanStrings(ctx, s.db.Pool(), "SELECT host FROM agent_browser_sites WHERE user_id = $1 AND "+
		"rule = 'allow' AND read_data = 0 ORDER BY host LIMIT 1000", user)
	if err != nil {
		return false, err
	}
	return !siteListed(off, site), nil
}

func siteListed(list []string, site string) bool {
	return slices.ContainsFunc(list, func(rule string) bool { return site == rule || strings.HasSuffix(site, "."+rule) })
}

// browserDataGate turns the desktop's refusal of a data tool into what the server decided: retry with the site in
// data (retry), a question (ask), or a refusal with words for the agent (never "go to Settings"). handled false: the
// refusal is another one.
func (s *Service) browserDataGate(ctx context.Context, driver *Driver, command BrowserCommand, result *BrowserResult,
	deny, data []string) (retry string, handled bool, err error) {
	if result.Status != "refused" || !slices.Contains(browserDataTools, command.Tool) {
		return "", false, nil
	}
	match := desktopDataRefusal.FindStringSubmatch(result.Detail)
	if match == nil {
		return "", false, nil
	}
	site := BrowserSite("https://" + match[1])
	switch {
	case match[1] == "this page" || site == "":
		result.Detail = "No web page is open in your agent tab: open one with browser_open first."
		return "", true, nil
	case siteListed(deny, site):
		result.Detail = "The driver never allows agents on " + site + "."
		return "", true, nil
	case slices.Contains(data, site):
		// sent and still refused (should not happen): no loop
		result.Detail = "The Orbit browser could not read " + site + "'s data; use browser_extract_table or browser_extract."
		return "", true, nil
	}
	on, err := s.browserDataOn(ctx, driver.UserID, site)
	if err != nil {
		return "", true, err
	}
	// browser_eval asks for the code itself (desktop), so the site's switch needs no second question
	if on || command.Tool == "browser_eval" {
		return site, true, nil
	}
	result.Ask = &CloudAsk{Kind: "data", Host: site, Key: "data:" + site}
	return "", true, nil
}

// saveBrowserReadData is the person's global switch. Off also drops their "Always allow" rules of data cards, so
// every site asks again.
func (s *Service) saveBrowserReadData(c *httpx.Ctx) error {
	user, err := s.person(c)
	if err != nil {
		return err
	}
	var body struct {
		On bool `json:"on"`
	}
	if !axumJSON(c, &body) {
		return nil
	}
	flag := int64(0)
	if body.On {
		flag = 1
	}
	// Single statements on the pool: the person's own rows, nothing read first.
	if _, err := s.db.Pool().ExecContext(c.Context(), "INSERT INTO agent_browser_prefs (user_id, read_data, updated_at) "+
		"VALUES ($1, $2, $3) ON CONFLICT (user_id) DO UPDATE SET read_data = excluded.read_data, "+
		"updated_at = excluded.updated_at", user, flag, timestamp.Now()); err != nil {
		return unavailable(err)
	}
	if !body.On {
		if err := dropBrowserDataRules(c.Context(), s, user, ""); err != nil {
			return unavailable(err)
		}
	}
	return c.OK(map[string]any{"read_data": body.On})
}

// dropBrowserDataRules deletes the person's "Always allow" rules of data cards: of one site, or all ("").
func dropBrowserDataRules(ctx context.Context, s *Service, user id.ID, site string) error {
	pattern := "browser:data:%"
	if site != "" {
		pattern += ":" + site
	}
	_, err := s.db.Pool().ExecContext(ctx, "DELETE FROM agent_approval_rules WHERE user_id = $1 AND rule_key LIKE $2",
		user, pattern)
	return err
}

// Redaction of data the agent reads.

// secretWords: a key with one of these words is secret (accessToken, api_key, session-id, card_number …), as the
// desktop's SECRET_WORDS, with CSRF/XSRF tokens and session ids.
var secretWords = map[string]bool{"token": true, "secret": true, "password": true, "passwd": true, "pwd": true,
	"passcode": true, "key": true, "apikey": true, "session": true, "sessionid": true, "sid": true, "sessid": true,
	"auth": true, "authorization": true, "card": true, "cardnumber": true, "ssn": true, "cvv": true, "cvc": true,
	"csc": true, "iban": true, "cookie": true, "cookies": true, "otp": true, "pin": true, "jwt": true, "bearer": true,
	"credential": true, "credentials": true, "signature": true, "sig": true, "csrf": true, "xsrf": true}

// secretParts are found inside a key too (PHPSESSID, x-csrftoken, refreshtoken).
var secretParts = []string{"token", "secret", "passw", "sessid", "session", "csrf", "xsrf", "cookie", "apikey",
	"api_key", "credential"}

func pageSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, part := range secretParts {
		if strings.Contains(lower, part) {
			return true
		}
	}
	var words []string
	var word []rune
	runes := []rune(key)
	for i, r := range runes {
		boundary := !unicode.IsLetter(r) && !unicode.IsDigit(r)
		upper := unicode.IsUpper(r) && i > 0 && unicode.IsLower(runes[i-1])
		if (boundary || upper) && len(word) > 0 {
			words = append(words, strings.ToLower(string(word)))
			word = nil
		}
		if !boundary {
			word = append(word, r)
		}
	}
	if len(word) > 0 {
		words = append(words, strings.ToLower(string(word)))
	}
	return slices.ContainsFunc(words, func(w string) bool { return secretWords[w] })
}

var (
	jsonPair    = regexp.MustCompile(`"((?:[^"\\]|\\.){1,100})"(\s*:\s*)("(?:[^"\\]|\\.)*"|-?[0-9][0-9.eE+-]*)`)
	headerLine  = regexp.MustCompile(`(?im)^([ \t]*(?:proxy-)?(?:authorization|cookie|set-cookie|x-[a-z0-9-]*(?:csrf|xsrf|token|api-key|auth)[a-z0-9-]*)[ \t]*:[ \t]*)\S.*$`)
	queryParam  = regexp.MustCompile(`([?&;]|\b)([A-Za-z0-9_.\-\[\]]{1,60})=([^&\s"'#<>;,]+)`)
	bearerToken = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/\-]{8,}=*`)
	jwtToken    = regexp.MustCompile(`\beyJ[\w-]{8,}\.[\w-]{8,}\.[\w-]+`)
	cardNumber  = regexp.MustCompile(`\b[2-6](?:[ -]?[0-9]){13,15}\b`)
)

// redactBrowserData removes secrets from a data tool's text; n is how many it removed.
func redactBrowserData(text string) (string, int) {
	n := 0
	text = headerLine.ReplaceAllStringFunc(text, func(line string) string {
		n++
		return headerLine.ReplaceAllString(line, "${1}[redacted]")
	})
	text = jsonPair.ReplaceAllStringFunc(text, func(pair string) string {
		m := jsonPair.FindStringSubmatch(pair)
		if !pageSecretKey(m[1]) || m[3] == `"[redacted]"` || m[3] == `""` {
			return pair
		}
		n++
		return `"` + m[1] + `"` + m[2] + `"[redacted]"`
	})
	text = queryParam.ReplaceAllStringFunc(text, func(param string) string {
		m := queryParam.FindStringSubmatch(param)
		if !pageSecretKey(m[2]) || m[3] == "redacted" || m[3] == "[redacted]" {
			return param
		}
		n++
		return m[1] + m[2] + "=[redacted]"
	})
	text = jwtToken.ReplaceAllStringFunc(text, func(string) string { n++; return "[redacted jwt]" })
	text = bearerToken.ReplaceAllStringFunc(text, func(match string) string {
		n++
		return strings.Fields(match)[0] + " [redacted]"
	})
	text = cardNumber.ReplaceAllStringFunc(text, func(match string) string {
		if !cardLike(match) {
			return match
		}
		n++
		return "[redacted card]"
	})
	return text, n
}

// cardLike: 15 digits (American Express, 34/37) or 16 (Visa, Mastercard, Discover …) with a valid Luhn check digit.
// Shorter and longer numbers (order and product ids) stay.
func cardLike(match string) bool {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, match)
	if len(digits) == 15 && !strings.HasPrefix(digits, "34") && !strings.HasPrefix(digits, "37") {
		return false
	}
	if len(digits) != 15 && len(digits) != 16 {
		return false
	}
	sum := 0
	for i := range digits {
		d := int(digits[len(digits)-1-i] - '0')
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// clipBrowserData cuts a data tool's text to browserDataMax characters, and says so.
func clipBrowserData(text string) string {
	if len([]rune(text)) <= browserDataMax {
		return text
	}
	return string([]rune(text)[:browserDataMax]) + "\n… (cut at " + strconv.Itoa(browserDataMax) + " characters)"
}
