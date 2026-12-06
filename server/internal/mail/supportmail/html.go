package supportmail

import (
	"strings"

	"github.com/coollabsio/orbit/server/internal/mail/internal/sanitize"
)

// SanitizeHTML cleans a customer email's HTML body (Rust support/html.rs, ammonia): an allow list of tags and
// attributes, links that open in a new tab without a referrer, and cid: images rewritten to the attachment URL in
// inlineImages (Content-ID without angle brackets → URL); a cid: image without an attachment loses its source.
func SanitizeHTML(html string, inlineImages map[string]string) string {
	builder := &sanitize.Builder{
		Tags: sanitize.Set("a", "abbr", "b", "blockquote", "br", "caption", "center", "code", "col", "colgroup", "dd",
			"del", "div", "dl", "dt", "em", "font", "h1", "h2", "h3", "h4", "h5", "h6", "hr", "i", "img", "ins", "li",
			"ol", "p", "pre", "q", "s", "small", "span", "strike", "strong", "sub", "sup", "table", "tbody", "td",
			"tfoot", "th", "thead", "tr", "u", "ul"),
		CleanContentTags: sanitize.Set("script", "style", "title", "head", "noscript", "template", "iframe", "object",
			"embed", "form", "textarea", "select", "button", "svg", "math"),
		TagAttributes: map[string]map[string]bool{
			"a":     sanitize.Set("href", "title"),
			"img":   sanitize.Set("src", "alt", "width", "height", "title"),
			"td":    sanitize.Set("colspan", "rowspan", "align", "valign", "width"),
			"th":    sanitize.Set("colspan", "rowspan", "align", "valign", "width"),
			"table": sanitize.Set("width", "align", "cellpadding", "cellspacing", "border"),
			"col":   sanitize.Set("span", "width"),
			"p":     sanitize.Set("align"),
			"div":   sanitize.Set("align"),
			"font":  sanitize.Set("color", "size"),
			"ol":    sanitize.Set("start"),
		},
		SetTagAttributeValues: map[string]map[string]string{"a": {"target": "_blank"}},
		GenericAttributes:     sanitize.Set("dir", "lang"),
		URLSchemes:            sanitize.Set("http", "https", "mailto", "cid"),
		LinkRel:               "noopener noreferrer nofollow",
		AttributeFilter: func(element, attribute, value string) (string, bool) {
			if element == "img" && attribute == "src" {
				return imageSource(value, inlineImages)
			}
			if attribute == "href" {
				lower := strings.ToLower(strings.TrimLeft(value, " \t\n\r\f\v"))
				for _, scheme := range []string{"https://", "http://", "mailto:"} {
					if strings.HasPrefix(lower, scheme) {
						return value, true
					}
				}
				return "", false
			}
			return value, true
		},
	}
	return builder.Clean(html)
}

// imageSource: cid: sources become the attachment's URL; http(s) images stay; anything else is dropped.
func imageSource(value string, inlineImages map[string]string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "cid:") {
		url, ok := inlineImages[BareID(trimmed[4:])]
		return url, ok
	}
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return value, true
	}
	return "", false
}
