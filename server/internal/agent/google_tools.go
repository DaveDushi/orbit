package agent

// Google tool sets: tools Orbit runs itself against Google's REST APIs with the connection's Google token, for the
// catalog entries whose API has no Google MCP server (YouTube) or whose MCP server lacks something agents need (the
// GA Admin API's property list, Search Console's URL inspection). They are MCP tools for the rest of Orbit: they sit
// in the integration's tool snapshot (readTools), are turned on or off there, and a tool that is not read-only asks
// the driver like any MCP tool (approvals). Only the call differs (callTool → runNative).
//
// A tool with a Scope needs one more scope than its entry: the sign-in asks for it only while the tool is turned on
// (catalogScope), so a connector stays read-only until an admin turns on such a tool; people then reconnect.
//
// API references (2026-12-29): GA Admin v1beta https://developers.google.com/analytics/devguides/config/admin/v1/rest,
// Search Console https://developers.google.com/webmaster-tools/v1/urlInspection.index/inspect, YouTube Data v3
// https://developers.google.com/youtube/v3/docs, YouTube Analytics v2
// https://developers.google.com/youtube/analytics/reference/reports/query.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// googleAPIBase is the base URL of a Google API host ("youtube.googleapis.com"); tests point every host at a fake.
var googleAPIBase = func(host string) string { return "https://" + host }

// youtubeForceSSL is the only YouTube scope that reads comments or edits a video (Google has no read-only comment
// scope).
const youtubeForceSSL = "https://www.googleapis.com/auth/youtube.force-ssl"

// nativeTool is one tool of a Google tool set.
type nativeTool struct {
	name, description string
	properties        map[string]any
	required          []string
	readOnly          bool
	// scope: the extra scope the tool needs; the sign-in asks for it only while the tool is on.
	scope string
	run   func(ctx context.Context, g googleCall, args map[string]any) (any, error)
}

// tool is the tool as the snapshot keeps an MCP tool.
func (t *nativeTool) tool() map[string]any {
	schema := map[string]any{"type": "object", "properties": t.properties}
	if len(t.required) > 0 {
		required := make([]any, len(t.required))
		for index, name := range t.required {
			required[index] = name
		}
		schema["required"] = required
	}
	return map[string]any{"name": t.name, "description": t.description, "inputSchema": schema,
		"annotations": map[string]any{"readOnlyHint": t.readOnly, "destructiveHint": false}}
}

// nativeToolsOf is the Google tool set of an integration's catalog entry; nil for none.
func nativeToolsOf(i *Integration) []nativeTool {
	if i.CatalogID == nil {
		return nil
	}
	return googleToolSets[*i.CatalogID]
}

func nativeToolOf(i *Integration, name string) *nativeTool {
	tools := nativeToolsOf(i)
	for index := range tools {
		if tools[index].name == name {
			return &tools[index]
		}
	}
	return nil
}

// nativeOnly: the integration's URL is no MCP server, Orbit serves all of its tools (YouTube).
func nativeOnly(i *Integration) bool {
	if i.CatalogID == nil {
		return false
	}
	entry := CatalogEntryOf(*i.CatalogID)
	if entry == nil {
		return false
	}
	for _, server := range entry.Servers {
		if server.Native && server.URL == i.URL {
			return true
		}
	}
	return false
}

// googleCall is one call of a tool: the guarded client and the bearer credential.
type googleCall struct {
	outbound   *Outbound
	credential *Credential
}

var googleErrorText = regexp.MustCompile(`[^\p{L}\p{N} .,:;'"()/_\-=]+`)

// send is one request to a Google API: the JSON answer, or an error with Google's own message (never a token).
// 401 is a status error (the caller renews the token once); a missing scope asks for a new sign-in.
func (g googleCall) send(ctx context.Context, method, host, path string, query url.Values, body any) (any, error) {
	target, err := url.Parse(googleAPIBase(host) + path)
	if err != nil {
		return nil, refusedOut("The request is not valid.")
	}
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	}
	answer, err := g.outbound.APIRequest(ctx, target, method, body, g.credential)
	if err != nil {
		return nil, err
	}
	if answer.Status == http.StatusUnauthorized {
		return nil, statusOut(answer.Status)
	}
	if answer.Status >= 200 && answer.Status <= 299 {
		if answer.Truncated {
			return nil, refusedOut("Google's answer is too large: ask for fewer rows or fewer parts")
		}
		return answer.Body, nil
	}
	object, _ := answer.Body.(map[string]any)
	problem, _ := object["error"].(map[string]any)
	message, _ := problem["message"].(string)
	if strings.Contains(Canonical(problem), "ACCESS_TOKEN_SCOPE_INSUFFICIENT") ||
		strings.Contains(Canonical(problem), "insufficientPermissions") {
		return nil, &OutboundError{kind: outReconnect}
	}
	text := "Google answered HTTP " + strconv.Itoa(answer.Status)
	if message = strings.TrimSpace(googleErrorText.ReplaceAllString(message, " ")); message != "" {
		text += ": " + truncateRunes(message, 300)
	}
	return nil, refusedOut(text)
}

// ---------------------------------------------------------------------------------------------
// Arguments.

func stringArg(args map[string]any, name string) string {
	text, _ := args[name].(string)
	return strings.TrimSpace(text)
}

// requiredArg is a required text argument.
func requiredArg(args map[string]any, name string) (string, error) {
	if text := stringArg(args, name); text != "" {
		return text, nil
	}
	return "", refusedOut("Give " + name + ".")
}

// numberArg is a whole number argument within [1, max]; 0 when not given.
func numberArg(args map[string]any, name string, max int64) (int64, error) {
	value, ok := args[name]
	if !ok || value == nil {
		return 0, nil
	}
	var number int64
	switch typed := value.(type) {
	case float64:
		number = int64(typed)
	case int64:
		number = typed
	case interface{ Int64() (int64, error) }:
		parsed, err := typed.Int64()
		if err != nil {
			return 0, refusedOut(name + " must be a whole number.")
		}
		number = parsed
	case string:
		parsed, err := strconv.ParseInt(typed, 10, 64)
		if err != nil {
			return 0, refusedOut(name + " must be a whole number.")
		}
		number = parsed
	default:
		return 0, refusedOut(name + " must be a whole number.")
	}
	if number < 1 || number > max {
		return 0, refusedOut(name + " must be from 1 to " + strconv.FormatInt(max, 10) + ".")
	}
	return number, nil
}

// youtubeID is an ID that goes into a URL: letters, digits, - and _ only.
var youtubeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// gaResource is "properties/123" or "accounts/123" from "123", "properties/123" or "accounts/123".
func gaResource(kind, text string) (string, error) {
	id := strings.TrimPrefix(text, kind+"/")
	if id == "" || strings.Trim(id, "0123456789") != "" || len(id) > 20 {
		return "", refusedOut("Give the " + strings.TrimSuffix(kind, "s") + " ID as digits, or as " + kind + "/123.")
	}
	return kind + "/" + id, nil
}

// pageQuery adds pageSize and pageToken.
func pageQuery(args map[string]any, sizeName string, max int64) (url.Values, error) {
	query := url.Values{}
	size, err := numberArg(args, "page_size", max)
	if err != nil {
		return nil, err
	}
	if size > 0 {
		query.Set(sizeName, strconv.FormatInt(size, 10))
	}
	if token := stringArg(args, "page_token"); token != "" {
		query.Set("pageToken", token)
	}
	return query, nil
}

func pageProperties(max int) map[string]any {
	return map[string]any{
		"page_size":  map[string]any{"type": "integer", "description": "Results per page, 1 to " + strconv.Itoa(max)},
		"page_token": map[string]any{"type": "string", "description": "nextPageToken of the previous page"},
	}
}

func withPages(max int, properties map[string]any) map[string]any {
	for name, property := range pageProperties(max) {
		properties[name] = property
	}
	return properties
}

// ---------------------------------------------------------------------------------------------
// The tool sets.

var googleToolSets = map[string][]nativeTool{
	"google_analytics":      gaAdminTools,
	"google_search_console": searchConsoleTools,
	"youtube":               youtubeTools,
}

const gaAdmin = "analyticsadmin.googleapis.com"

var gaAdminTools = []nativeTool{
	{name: "list_accounts_and_properties", readOnly: true,
		description: "Lists the Google Analytics accounts and their GA4 properties (with property IDs) that the " +
			"signed-in Google account can see. Call it first to find the property ID for reports.",
		properties: pageProperties(200),
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			query, err := pageQuery(args, "pageSize", 200)
			if err != nil {
				return nil, err
			}
			return g.send(ctx, http.MethodGet, gaAdmin, "/v1beta/accountSummaries", query, nil)
		}},
	{name: "list_properties", readOnly: true,
		description: "Lists the GA4 properties of one Google Analytics account, with time zone, currency, industry " +
			"and creation time.",
		properties: withPages(200, map[string]any{
			"account_id": map[string]any{"type": "string", "description": "The account ID (digits) or accounts/123"}}),
		required: []string{"account_id"},
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			account, err := requiredArg(args, "account_id")
			if err != nil {
				return nil, err
			}
			if account, err = gaResource("accounts", account); err != nil {
				return nil, err
			}
			query, err := pageQuery(args, "pageSize", 200)
			if err != nil {
				return nil, err
			}
			query.Set("filter", "parent:"+account)
			return g.send(ctx, http.MethodGet, gaAdmin, "/v1beta/properties", query, nil)
		}},
	{name: "list_data_streams", readOnly: true,
		description: "Lists the data streams of a GA4 property: web streams with their measurement ID and site URL, " +
			"and app streams.",
		properties: withPages(200, map[string]any{
			"property_id": map[string]any{"type": "string", "description": "The property ID (digits) or properties/123"}}),
		required: []string{"property_id"},
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			property, err := requiredArg(args, "property_id")
			if err != nil {
				return nil, err
			}
			if property, err = gaResource("properties", property); err != nil {
				return nil, err
			}
			query, err := pageQuery(args, "pageSize", 200)
			if err != nil {
				return nil, err
			}
			return g.send(ctx, http.MethodGet, gaAdmin, "/v1beta/"+property+"/dataStreams", query, nil)
		}},
}

var searchConsoleTools = []nativeTool{
	{name: "inspect_url", readOnly: true,
		description: "Inspects one URL of a Search Console property in Google's index: whether it is indexed, " +
			"coverage, last crawl, canonical, mobile usability and rich results.",
		properties: map[string]any{
			"site_url": map[string]any{"type": "string", "description": "The property as sites_list names it: " +
				"https://example.com/ (with the final /) or sc-domain:example.com"},
			"inspection_url": map[string]any{"type": "string", "description": "The full URL to inspect, under site_url"},
			"language_code":  map[string]any{"type": "string", "description": "BCP-47 language of the answer; default en-US"},
		},
		required: []string{"site_url", "inspection_url"},
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			site, err := requiredArg(args, "site_url")
			if err != nil {
				return nil, err
			}
			inspected, err := requiredArg(args, "inspection_url")
			if err != nil {
				return nil, err
			}
			body := map[string]any{"siteUrl": site, "inspectionUrl": inspected}
			if language := stringArg(args, "language_code"); language != "" {
				body["languageCode"] = language
			}
			return g.send(ctx, http.MethodPost, "searchconsole.googleapis.com", "/v1/urlInspection/index:inspect", nil, body)
		}},
}

const (
	youtubeData      = "youtube.googleapis.com"
	youtubeAnalytics = "youtubeanalytics.googleapis.com"
)

// youtubeIDs is a comma-separated list of at most 50 IDs.
func youtubeIDs(args map[string]any, name string) (string, error) {
	text, err := requiredArg(args, name)
	if err != nil {
		return "", err
	}
	ids := strings.Split(text, ",")
	if len(ids) > 50 {
		return "", refusedOut("Give at most 50 IDs.")
	}
	for index, id := range ids {
		ids[index] = strings.TrimSpace(id)
		if !youtubeID.MatchString(ids[index]) {
			return "", refusedOut(name + " must be YouTube IDs, separated by commas.")
		}
	}
	return strings.Join(ids, ","), nil
}

var youtubeTools = []nativeTool{
	{name: "list_my_channels", readOnly: true,
		description: "Lists the YouTube channels of the signed-in account: title, handle, statistics (subscribers, " +
			"views, videos) and the ID of the uploads playlist (for list_playlist_items).",
		properties: map[string]any{},
		run: func(ctx context.Context, g googleCall, _ map[string]any) (any, error) {
			return g.send(ctx, http.MethodGet, youtubeData, "/youtube/v3/channels",
				url.Values{"part": {"snippet,statistics,contentDetails"}, "mine": {"true"}, "maxResults": {"50"}}, nil)
		}},
	{name: "list_my_playlists", readOnly: true,
		description: "Lists the playlists of the signed-in account's channel.",
		properties:  pageProperties(50),
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			query, err := pageQuery(args, "maxResults", 50)
			if err != nil {
				return nil, err
			}
			query.Set("part", "snippet,contentDetails,status")
			query.Set("mine", "true")
			return g.send(ctx, http.MethodGet, youtubeData, "/youtube/v3/playlists", query, nil)
		}},
	{name: "list_playlist_items", readOnly: true,
		description: "Lists the videos of a playlist, newest first for the uploads playlist (list_my_channels gives " +
			"its ID): video IDs, titles, publish dates. Use it to list a channel's videos.",
		properties: withPages(50, map[string]any{
			"playlist_id": map[string]any{"type": "string", "description": "The playlist ID"}}),
		required: []string{"playlist_id"},
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			playlist, err := youtubeIDs(args, "playlist_id")
			if err != nil {
				return nil, err
			}
			query, err := pageQuery(args, "maxResults", 50)
			if err != nil {
				return nil, err
			}
			query.Set("part", "snippet,contentDetails,status")
			query.Set("playlistId", playlist)
			return g.send(ctx, http.MethodGet, youtubeData, "/youtube/v3/playlistItems", query, nil)
		}},
	{name: "get_videos", readOnly: true,
		description: "Details of up to 50 videos: title, description, tags, category, duration, privacy, " +
			"statistics (views, likes, comments).",
		properties: map[string]any{
			"video_ids": map[string]any{"type": "string", "description": "Video IDs, separated by commas"}},
		required: []string{"video_ids"},
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			ids, err := youtubeIDs(args, "video_ids")
			if err != nil {
				return nil, err
			}
			return g.send(ctx, http.MethodGet, youtubeData, "/youtube/v3/videos",
				url.Values{"part": {"snippet,contentDetails,statistics,status"}, "id": {ids}}, nil)
		}},
	{name: "list_comments", readOnly: true, scope: youtubeForceSSL,
		description: "Lists comment threads of one video, or of the whole channel: text, author, likes, replies.",
		properties: withPages(100, map[string]any{
			"video_id":   map[string]any{"type": "string", "description": "A video ID; or give channel_id"},
			"channel_id": map[string]any{"type": "string", "description": "A channel ID: comments on all its videos"},
			"order":      map[string]any{"type": "string", "enum": []string{"time", "relevance"}},
			"search":     map[string]any{"type": "string", "description": "Only comments that contain this text"},
		}),
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			query, err := pageQuery(args, "maxResults", 100)
			if err != nil {
				return nil, err
			}
			query.Set("part", "snippet,replies")
			video, channel := stringArg(args, "video_id"), stringArg(args, "channel_id")
			switch {
			case video != "" && channel == "" && youtubeID.MatchString(video):
				query.Set("videoId", video)
			case channel != "" && video == "" && youtubeID.MatchString(channel):
				query.Set("allThreadsRelatedToChannelId", channel)
			default:
				return nil, refusedOut("Give one video_id or one channel_id.")
			}
			if order := stringArg(args, "order"); order == "time" || order == "relevance" {
				query.Set("order", order)
			}
			if search := stringArg(args, "search"); search != "" {
				query.Set("searchTerms", search)
			}
			query.Set("textFormat", "plainText")
			return g.send(ctx, http.MethodGet, youtubeData, "/youtube/v3/commentThreads", query, nil)
		}},
	{name: "analytics_report", readOnly: true,
		description: "A YouTube Analytics report of the signed-in account's channel. Metrics such as views, " +
			"estimatedMinutesWatched, averageViewDuration, likes, comments, subscribersGained; dimensions such as day, " +
			"month, video, insightTrafficSourceType, country, deviceType. Example: views by day: metrics=views, " +
			"dimensions=day, sort=day. Top videos: dimensions=video, sort=-views, max_results=10.",
		properties: map[string]any{
			"start_date":  map[string]any{"type": "string", "description": "YYYY-MM-DD"},
			"end_date":    map[string]any{"type": "string", "description": "YYYY-MM-DD"},
			"metrics":     map[string]any{"type": "string", "description": "Metrics, separated by commas"},
			"dimensions":  map[string]any{"type": "string", "description": "Dimensions, separated by commas"},
			"filters":     map[string]any{"type": "string", "description": "For example video==VIDEO_ID or country==US"},
			"sort":        map[string]any{"type": "string", "description": "A metric or dimension; - for descending"},
			"max_results": map[string]any{"type": "integer", "description": "At most this many rows"},
		},
		required: []string{"start_date", "end_date", "metrics"},
		run: func(ctx context.Context, g googleCall, args map[string]any) (any, error) {
			query := url.Values{"ids": {"channel==MINE"}}
			for _, pair := range [][2]string{{"start_date", "startDate"}, {"end_date", "endDate"}, {"metrics", "metrics"}} {
				value, err := requiredArg(args, pair[0])
				if err != nil {
					return nil, err
				}
				query.Set(pair[1], value)
			}
			for _, pair := range [][2]string{{"dimensions", "dimensions"}, {"filters", "filters"}, {"sort", "sort"}} {
				if value := stringArg(args, pair[0]); value != "" {
					query.Set(pair[1], value)
				}
			}
			rows, err := numberArg(args, "max_results", 200)
			if err != nil {
				return nil, err
			}
			if rows > 0 {
				query.Set("maxResults", strconv.FormatInt(rows, 10))
			}
			return g.send(ctx, http.MethodGet, youtubeAnalytics, "/v2/reports", query, nil)
		}},
	{name: "update_video", scope: youtubeForceSSL,
		description: "Changes the title, description or tags of one of the account's videos. Only the fields given " +
			"change. Asks the driver first.",
		properties: map[string]any{
			"video_id":    map[string]any{"type": "string"},
			"title":       map[string]any{"type": "string", "description": "At most 100 characters"},
			"description": map[string]any{"type": "string", "description": "At most 5000 bytes"},
			"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		required: []string{"video_id"},
		run:      updateVideo},
}

// updateVideo reads the video's snippet and writes it back with the new fields: videos.update clears description and
// tags and resets the audio language when they are left out.
func updateVideo(ctx context.Context, g googleCall, args map[string]any) (any, error) {
	video := stringArg(args, "video_id")
	if !youtubeID.MatchString(video) {
		return nil, refusedOut("Give video_id.")
	}
	_, hasTitle := args["title"]
	_, hasDescription := args["description"]
	tagsValue, hasTags := args["tags"]
	if !hasTitle && !hasDescription && !hasTags {
		return nil, refusedOut("Give a new title, description or tags.")
	}
	read, err := g.send(ctx, http.MethodGet, youtubeData, "/youtube/v3/videos",
		url.Values{"part": {"snippet"}, "id": {video}}, nil)
	if err != nil {
		return nil, err
	}
	items, _ := read.(map[string]any)["items"].([]any)
	if len(items) != 1 {
		return nil, refusedOut("This account has no video with that ID.")
	}
	current, _ := items[0].(map[string]any)["snippet"].(map[string]any)
	snippet := map[string]any{}
	for _, field := range []string{"title", "description", "tags", "categoryId", "defaultLanguage", "defaultAudioLanguage"} {
		if value, ok := current[field]; ok {
			snippet[field] = value
		}
	}
	if hasTitle {
		title := stringArg(args, "title")
		if title == "" || len([]rune(title)) > 100 || strings.ContainsAny(title, "<>") {
			return nil, refusedOut("The title must have 1 to 100 characters, without < or >.")
		}
		snippet["title"] = title
	}
	if hasDescription {
		description, _ := args["description"].(string)
		if len(description) > 5_000 || strings.ContainsAny(description, "<>") {
			return nil, refusedOut("The description must have at most 5000 bytes, without < or >.")
		}
		snippet["description"] = description
	}
	if hasTags {
		list, ok := tagsValue.([]any)
		if !ok {
			return nil, refusedOut("tags must be a list of texts.")
		}
		tags := make([]string, 0, len(list))
		for _, tag := range list {
			text, ok := tag.(string)
			if !ok {
				return nil, refusedOut("tags must be a list of texts.")
			}
			tags = append(tags, strings.TrimSpace(text))
		}
		snippet["tags"] = tags
	}
	if _, ok := snippet["categoryId"]; !ok {
		return nil, errors.New("google gave the video without a category")
	}
	return g.send(ctx, http.MethodPut, youtubeData, "/youtube/v3/videos", url.Values{"part": {"snippet"}},
		map[string]any{"id": video, "snippet": snippet})
}

// nativeIssuer is the authorization server of a Google tool set without an MCP server (its catalog entry's OAuth app);
// "" for an MCP server, whose metadata names it.
func nativeIssuer(i *Integration) string {
	if !nativeOnly(i) {
		return ""
	}
	if app := oauthAppByID(CatalogEntryOf(*i.CatalogID).OAuthApp); app != nil {
		return app.Issuer
	}
	return ""
}

// withNativeTools is an MCP server's tools and the integration's Google tools (a tool set wins a name).
func withNativeTools(i *Integration, tools []any) []any {
	native := nativeToolsOf(i)
	if len(native) == 0 {
		return tools
	}
	all := make([]any, 0, len(tools)+len(native))
	for _, tool := range tools {
		if name, _ := toolName(tool); nativeToolOf(i, name) == nil {
			all = append(all, tool)
		}
	}
	for index := range native {
		all = append(all, native[index].tool())
	}
	return all
}

// runNative is one call of a Google tool with the call's credential.
func (s *Service) runNative(ctx context.Context, tool *nativeTool, credential *Credential, arguments any) (any, error) {
	args, _ := arguments.(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	return tool.run(ctx, googleCall{outbound: s.outbound, credential: credential}, args)
}
