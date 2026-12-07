package agent

// A Drive image to Shopify for the team agent (Rust agent/shopify.rs): POST …/agent-tools/shopify-image. One call
// reads the image from Drive as the driver, uploads it to the store's Files (stagedUploadsCreate, a multipart POST
// to the staged target, fileCreate), waits until Shopify has processed it and returns its URL. It can then set it as
// an article's image or add it at the end of the article's body (articleUpdate). The bytes never reach the model.
// Every call needs the driver's "yes" in the thread, as any integration write.

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	// ShopifyTool is the tool's name, in approvals and in the agent's tool list.
	ShopifyTool  = "drive_image_to_shopify"
	maxAltChars  = 512
	readyChecks  = 20
	notShopify   = "This integration is not a Shopify Admin API (its base URL must end with /admin/api/<version>)."
	shopifyUsage = "Give integration and node_id, and optionally alt, and article_id with place (image or body)."
)

// shopifyReadyDelay is the wait between two checks of whether Shopify processed the file (tests shorten it).
var shopifyReadyDelay = time.Second

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/shopify-image", s.shopifyCall)
	})
}

type shopifyPlan struct {
	alt     *string
	article string
	// place is image or body when article is set.
	place string
}

// articleGID is an article id as the model gives it (123 or gid://shopify/Article/123) as a GraphQL id.
func articleGID(raw string) (string, bool) {
	number := strings.TrimPrefix(strings.TrimSpace(raw), "gid://shopify/Article/")
	if number == "" || len(number) > 20 {
		return "", false
	}
	for i := 0; i < len(number); i++ {
		if number[i] < '0' || number[i] > '9' {
			return "", false
		}
	}
	return "gid://shopify/Article/" + number, true
}

// ImageType is the image type from the first bytes, never from the name: JPEG, PNG, GIF or WebP.
func ImageType(data []byte) (mime, extension string, ok bool) {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg", "jpg", true
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", "png", true
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif", "gif", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", "webp", true
	}
	return "", "", false
}

// uploadName is a file name Shopify gets: letters, digits, `.`, `-` and `_` of the Drive name, with the extension
// of the real type.
func uploadName(driveName, extension string) string {
	stem := driveName
	if index := strings.LastIndexByte(driveName, '.'); index >= 0 {
		stem = driveName[:index]
	}
	var out []rune
	for _, r := range stem {
		if len(out) == 100 {
			break
		}
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_') {
			out = append(out, r)
		} else {
			out = append(out, '-')
		}
	}
	text := strings.Trim(string(out), "-")
	if text == "" {
		text = "image"
	}
	return text + "." + extension
}

// shopifyGraphQLURL: the integration is a Shopify Admin API; its GraphQL URL.
func shopifyGraphQLURL(i *Integration) (*url.URL, string) {
	if i.Kind != "http" {
		return nil, notShopify
	}
	base, err := parseURL(i.URL)
	if err != nil {
		return nil, notShopify
	}
	segments := strings.Split(strings.TrimRight(base.Path, "/"), "/")
	if len(segments) < 3 || segments[len(segments)-1] == "" || segments[len(segments)-2] != "api" ||
		segments[len(segments)-3] != "admin" {
		return nil, notShopify
	}
	if !containsString(i.AllowedMethods, "POST") {
		return nil, "This Shopify integration does not allow POST."
	}
	joined, err := JoinAPIURL(base, "/graphql.json", nil)
	if err != nil {
		return nil, notShopify
	}
	return joined, ""
}

func sizeText(size int) string {
	if size >= 1024*1024 {
		return strconv.FormatFloat(float64(size)/(1024*1024), 'f', 1, 64) + " MiB"
	}
	return strconv.Itoa((size+1023)/1024) + " KiB"
}

func (p *shopifyPlan) describe(i *Integration, path, mime string, size int) string {
	then := ""
	switch {
	case p.article != "" && p.place == "image":
		then = ", then set it as the image of article " + p.article
	case p.article != "":
		then = ", then add it at the end of the body of article " + p.article
	}
	alt := ""
	if p.alt != nil {
		alt = " (alt text \"" + *p.alt + "\")"
	}
	return fmt.Sprintf("%s: upload the Drive image \"%s\" (%s, %s) to the store's Files%s%s.", i.Name, path, mime,
		sizeText(size), then, alt)
}

func (s *Service) shopifyCall(c *httpx.Ctx) error {
	var call toolCallBody
	if !axumJSONNoTool(c, &call) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	if err := RequireRunning(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, call.ConversationID,
		call.RootMessageID); err != nil {
		return err
	}
	raw, ok := call.argumentsObject()
	if !ok {
		writeRejection(c, &axumRejection{422, "Failed to deserialize the JSON body into the target type: arguments: " +
			"invalid type: expected a map"})
		return nil
	}
	var args struct {
		Integration string  `json:"integration"`
		NodeID      string  `json:"node_id"`
		Alt         *string `json:"alt"`
		ArticleID   *string `json:"article_id"`
		Place       *string `json:"place"`
	}
	if !strictObject(raw, &args) || raw["integration"] == nil || raw["node_id"] == nil ||
		(args.Place != nil && *args.Place != "image" && *args.Place != "body") {
		return refusedJSON(c, shopifyUsage)
	}
	plan := &shopifyPlan{}
	if args.Alt != nil {
		alt := strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, *args.Alt))
		if alt != "" {
			if utf8.RuneCountInString(alt) > maxAltChars {
				return refusedJSON(c, "The alt text is longer than 512 characters.")
			}
			plan.alt = &alt
		}
	}
	switch {
	case args.ArticleID == nil && args.Place == nil:
	case args.ArticleID != nil && args.Place != nil:
		gid, ok := articleGID(*args.ArticleID)
		if !ok {
			return refusedJSON(c, "article_id is a number or gid://shopify/Article/<number>.")
		}
		plan.article, plan.place = gid, *args.Place
	default:
		return refusedJSON(c, "Give article_id and place together, or neither.")
	}
	integration, err := LoadIntegration(ctx, s.db.Pool(), driver.WorkspaceID, "slug", strings.TrimSpace(args.Integration))
	if err != nil {
		return unavailable(err)
	}
	if integration == nil {
		return refusedJSON(c, "There is no integration with this name.")
	}
	if !integration.Allows(driver.Role) {
		return refusedJSON(c, "The driver's role may not use this integration.")
	}
	if !driver.Access.Allows(integration.ID) {
		return refusedJSON(c, "This agent may not use this integration: it is not ticked on the agent's card.")
	}
	graphql, refusal := shopifyGraphQLURL(integration)
	if refusal != "" {
		return refusedJSON(c, refusal)
	}
	if s.drive == nil {
		return refusedJSON(c, "Drive is not available on this server.")
	}
	nodeID, err := id.Parse(strings.TrimSpace(args.NodeID))
	if err != nil {
		return driveAnswer(c, "", nil, driveNotFound)
	}
	detail, err := s.drive.Repository().Node(ctx, driver.WorkspaceID, driver.UserID, nodeID)
	if err != nil {
		return driveAnswer(c, "", nil, drive.FailureText(err))
	}
	if detail.Node.Kind != drive.File {
		return refusedJSON(c, "This is a folder: give an image file.")
	}
	if detail.Node.Size != nil && *detail.Node.Size > drive.MaxReadBytes {
		return refusedJSON(c, "The image is larger than 16 MiB, the most Orbit sends to Shopify.")
	}
	node, data, err := s.drive.FileBytes(ctx, driver.WorkspaceID, driver.UserID, nodeID)
	if err != nil {
		return driveAnswer(c, "", nil, drive.FailureText(err))
	}
	mime, extension, ok := ImageType(data)
	if !ok {
		return refusedJSON(c, "Only JPEG, PNG, GIF and WebP images can go to Shopify, and this file is none of them.")
	}
	_, path := about(drive.NodeDetail{Node: node, Path: detail.Path})
	action := plan.describe(integration, path, mime, len(data))
	// A test run reads, and only says which writes it would make.
	if scope := agentctx.Of(ctx); scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": action})
	}
	// An upload alone is not risky; changing an article publishes to the store's readers.
	risky := ""
	if plan.article != "" {
		risky = RiskSends
	}
	policy := IntegrationPolicy(driver.WorkspaceID, integration, ShopifyTool, risky)
	approval, err := Approve(ctx, s.db, approvesIntegration(integration.ID), driver.UserID, call.ConversationID,
		call.RootMessageID, ShopifyTool, Hash(Canonical(raw)), policy)
	if err != nil {
		return unavailable(err)
	}
	if !approval.Granted {
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": action, "expires_at": approval.ExpiresAt}))
	}
	shop := &shopify{s: s, integration: integration, url: graphql}
	result, failure := shop.upload(ctx, uploadName(node.Name, extension), mime, data, plan)
	var articleID any
	if plan.article != "" {
		articleID = plan.article
	}
	metadata := map[string]any{"integration": integration.Slug, "tool": ShopifyTool, "node_id": nodeID.String(),
		"article_id": articleID, "approval_id": approval.ID, "approved": true}
	outcome := audit.Success
	if failure != "" {
		metadata["error"] = truncateRunes(failure, 200)
		outcome = audit.Failure
	} else {
		metadata["shopify_file_id"] = result["shopify_file_id"]
	}
	s.recordIntegration(ctx, driver.WorkspaceID, driver.UserID, "agent_integration.shopify_image", outcome,
		integration.ID, c.RequestID(), metadata)
	if failure != "" {
		return c.OK(map[string]any{"status": "failed", "detail": failure})
	}
	result["file"] = map[string]any{"id": node.ID, "name": node.Name}
	return c.OK(map[string]any{"status": "ok", "label": "integration " + integration.Slug, "result": result})
}

// axumJSONNoTool is axumJSON for the shopify body: toolCallBody without its tool field.
func axumJSONNoTool(c *httpx.Ctx, call *toolCallBody) bool {
	var raw struct {
		Arguments      rawJSONField `json:"arguments" default:""`
		ConversationID string       `json:"conversation_id"`
		RootMessageID  *string      `json:"root_message_id"`
	}
	if !axumJSON(c, &raw) {
		return false
	}
	call.Arguments, call.ConversationID, call.RootMessageID = []byte(raw.Arguments), raw.ConversationID, raw.RootMessageID
	return true
}

// rawJSONField keeps a field's JSON text.
type rawJSONField []byte

func (r *rawJSONField) UnmarshalJSON(data []byte) error {
	*r = append((*r)[:0], data...)
	return nil
}

// shopifyMessages is the messages of Shopify's errors or userErrors, short; "" when none.
func shopifyMessages(errors any) string {
	list, _ := errors.([]any)
	if len(list) == 0 {
		return ""
	}
	texts := make([]string, 0, len(list))
	for _, item := range list {
		object, _ := item.(map[string]any)
		message, ok := object["message"].(string)
		if !ok {
			message = "unknown error"
		}
		texts = append(texts, message)
	}
	return truncateRunes(strings.Join(texts, "; "), 500)
}

// ImageHTML is HTML for an image at the end of an article's body: the URL and the alt text escaped.
func ImageHTML(imageURL string, alt *string) string {
	escape := strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace
	return `<p><img src="` + escape(imageURL) + `" alt="` + escape(deref(alt)) + `"></p>`
}

type shopify struct {
	s           *Service
	integration *Integration
	url         *url.URL
}

func objectOf(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

// graphql is one GraphQL request: its data, or Shopify's errors as text.
func (p *shopify) graphql(ctx context.Context, query string, variables any) (map[string]any, string) {
	answer, err := p.s.APISend(ctx, p.integration, p.url, http.MethodPost, map[string]any{"query": query,
		"variables": variables})
	if err != nil {
		return nil, Capitalized(err.Error())
	}
	body := objectOf(answer.Body)
	errorsText := shopifyMessages(body["errors"])
	if answer.Status < 200 || answer.Status > 299 {
		if errorsText == "" {
			return nil, fmt.Sprintf("Shopify answered HTTP %d.", answer.Status)
		}
		return nil, fmt.Sprintf("Shopify answered HTTP %d: %s", answer.Status, errorsText)
	}
	if errorsText != "" {
		return nil, "Shopify: " + errorsText
	}
	return objectOf(body["data"]), ""
}

// mutation is data.<field>, or its userErrors as text.
func (p *shopify) mutation(ctx context.Context, field, query string, variables any) (map[string]any, string) {
	data, failure := p.graphql(ctx, query, variables)
	if failure != "" {
		return nil, failure
	}
	result := objectOf(data[field])
	if text := shopifyMessages(result["userErrors"]); text != "" {
		return nil, "Shopify: " + text
	}
	return result, ""
}

func first(value any) map[string]any {
	list, _ := value.([]any)
	if len(list) == 0 {
		return nil
	}
	return objectOf(list[0])
}

func (p *shopify) upload(ctx context.Context, fileName, mime string, data []byte, plan *shopifyPlan) (map[string]any, string) {
	staged, failure := p.mutation(ctx, "stagedUploadsCreate", "mutation ($input: [StagedUploadInput!]!) "+
		"{ stagedUploadsCreate(input: $input) { stagedTargets { url resourceUrl parameters { name value } } "+
		"userErrors { field message } } }", map[string]any{"input": []any{map[string]any{"resource": "IMAGE",
		"filename": fileName, "mimeType": mime, "httpMethod": "POST", "fileSize": strconv.Itoa(len(data))}}})
	if failure != "" {
		return nil, failure
	}
	target := first(staged["stagedTargets"])
	targetText, _ := target["url"].(string)
	resourceURL, okResource := target["resourceUrl"].(string)
	targetURL, err := parseURL(targetText)
	if err != nil || !okResource {
		return nil, "Shopify gave no upload target."
	}
	var fields [][2]string
	parameters, _ := target["parameters"].([]any)
	for _, parameter := range parameters {
		object := objectOf(parameter)
		name, okName := object["name"].(string)
		value, okValue := object["value"].(string)
		if okName && okValue {
			fields = append(fields, [2]string{name, value})
		}
	}
	// The target is signed: no credential goes with it, and it is never shown or logged.
	status, err := p.s.outbound.PostFile(ctx, targetURL, fields, fileName, mime, data)
	if err != nil {
		return nil, Capitalized("the upload to Shopify failed: " + err.Error())
	}
	if status < 200 || status > 299 {
		return nil, fmt.Sprintf("The upload to Shopify failed with HTTP %d.", status)
	}
	created, failure := p.mutation(ctx, "fileCreate", "mutation ($files: [FileCreateInput!]!) { fileCreate(files: $files) "+
		"{ files { id fileStatus ... on MediaImage { image { url } } } userErrors { field message } } }",
		map[string]any{"files": []any{map[string]any{"originalSource": resourceURL, "contentType": "IMAGE",
			"alt": deref(plan.alt)}}})
	if failure != "" {
		return nil, failure
	}
	file := first(created["files"])
	fileID, ok := file["id"].(string)
	if !ok {
		return nil, "Shopify did not create the file."
	}
	imageURL, failure := p.readyURL(ctx, fileID, file)
	if failure != "" {
		return nil, failure
	}
	result := map[string]any{"shopify_file_id": fileID, "url": imageURL}
	if plan.article != "" {
		if failure := p.place(ctx, plan.article, plan.place, imageURL, plan.alt); failure != "" {
			return nil, "The image is in Shopify's Files at " + imageURL + ", but the article was not changed: " + failure
		}
		result["article"] = map[string]any{"id": plan.article, "placed": plan.place}
	}
	return result, ""
}

// readyURL is the image's URL once Shopify has processed the file (it does so after fileCreate).
func (p *shopify) readyURL(ctx context.Context, fileID string, file map[string]any) (string, string) {
	for check := 0; check <= readyChecks; check++ {
		switch file["fileStatus"] {
		case "FAILED":
			if text := shopifyMessages(file["fileErrors"]); text != "" {
				return "", "Shopify could not process the image: " + text
			}
			return "", "Shopify could not process the image."
		case "READY":
			if imageURL, ok := objectOf(file["image"])["url"].(string); ok {
				return imageURL, ""
			}
		}
		if check == readyChecks {
			break
		}
		select {
		case <-ctx.Done():
			return "", "Shopify is still processing the image (" + fileID + "); look for it in Files later."
		case <-time.After(shopifyReadyDelay):
		}
		data, failure := p.graphql(ctx, "query ($id: ID!) { node(id: $id) { ... on MediaImage { fileStatus "+
			"fileErrors { message } image { url } } } }", map[string]any{"id": fileID})
		if failure != "" {
			return "", failure
		}
		file = objectOf(data["node"])
	}
	return "", "Shopify is still processing the image (" + fileID + "); look for it in Files later."
}

func (p *shopify) place(ctx context.Context, articleID, place, imageURL string, alt *string) string {
	var article map[string]any
	if place == "image" {
		image := map[string]any{"url": imageURL}
		if alt != nil {
			image["altText"] = *alt
		}
		article = map[string]any{"image": image}
	} else {
		data, failure := p.graphql(ctx, "query ($id: ID!) { article(id: $id) { body } }", map[string]any{"id": articleID})
		if failure != "" {
			return failure
		}
		if data["article"] == nil {
			return "Shopify found no article with this id."
		}
		body, _ := objectOf(data["article"])["body"].(string)
		article = map[string]any{"body": body + "\n" + ImageHTML(imageURL, alt)}
	}
	updated, failure := p.mutation(ctx, "articleUpdate", "mutation ($id: ID!, $article: ArticleUpdateInput!) "+
		"{ articleUpdate(id: $id, article: $article) { article { id } userErrors { field message } } }",
		map[string]any{"id": articleID, "article": article})
	if failure != "" {
		return failure
	}
	if updated["article"] == nil {
		return "Shopify found no article with this id."
	}
	return ""
}
