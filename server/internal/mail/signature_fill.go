package mail

// The workspace signature: a template with {name}, {title}, {email}, {phone} and {company}, filled for each member
// (or a shared mailbox) when they write from an address.

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// SignatureValues are the values of a template's placeholders. They are text: the fill escapes them.
type SignatureValues struct {
	Name, Title, Email, Phone, Company string
}

var placeholder = regexp.MustCompile(`\{(name|title|email|phone|company)\}`)

func (v SignatureValues) of(key string) string {
	switch key {
	case "{name}":
		return v.Name
	case "{title}":
		return v.Title
	case "{email}":
		return v.Email
	case "{phone}":
		return v.Phone
	case "{company}":
		return v.Company
	}
	return key
}

// emptiedTags are the elements a placeholder may leave empty; such an element goes, with a line break after it.
var emptiedTags = map[string]bool{"p": true, "div": true, "span": true, "a": true, "b": true, "strong": true,
	"i": true, "em": true, "u": true, "small": true, "li": true, "tr": true, "font": true}

// FillSignature fills a template's placeholders in text and attribute values (a `mailto:{email}` or `tel:{phone}`
// link). Values are escaped as text. A line, element or table row that only an empty value filled goes (a member
// without a title gets no empty line). The result is sanitized with CleanHTML.
func FillSignature(template string, values SignatureValues) string {
	nodes, err := html.ParseFragment(strings.NewReader(template), &html.Node{Type: html.ElementNode,
		Data: "div", DataAtom: atom.Div})
	if err != nil {
		return ""
	}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, node := range nodes {
		root.AppendChild(node)
	}
	fillNode(root, values)
	var out strings.Builder
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if err := html.Render(&out, child); err != nil {
			return ""
		}
	}
	return CleanHTML(out.String())
}

// fillNode fills the subtree and reports whether a placeholder in it got an empty value.
func fillNode(node *html.Node, values SignatureValues) bool {
	emptied := false
	fill := func(text string) string {
		return placeholder.ReplaceAllStringFunc(text, func(key string) string {
			value := values.of(key)
			if strings.TrimSpace(value) == "" {
				emptied = true
			}
			return value
		})
	}
	for i := range node.Attr {
		node.Attr[i].Val = fill(node.Attr[i].Val)
	}
	for child := node.FirstChild; child != nil; {
		next := child.NextSibling
		switch child.Type {
		case html.TextNode:
			before := emptied
			emptied = false
			child.Data = fill(child.Data)
			if emptied && strings.TrimSpace(child.Data) == "" {
				removeWithBreak(node, child, &next)
			}
			emptied = emptied || before
		case html.ElementNode:
			if fillNode(child, values) {
				emptied = true
				if emptiedTags[child.Data] && isBlank(child) {
					removeWithBreak(node, child, &next)
				}
			}
		}
		child = next
	}
	return emptied
}

// removeWithBreak removes child, and the `br` right after it (skipping white space).
func removeWithBreak(parent, child *html.Node, next **html.Node) {
	after := child.NextSibling
	for after != nil && after.Type == html.TextNode && strings.TrimSpace(after.Data) == "" {
		after = after.NextSibling
	}
	parent.RemoveChild(child)
	if after != nil && after.Type == html.ElementNode && after.DataAtom == atom.Br {
		if *next == after {
			*next = after.NextSibling
		}
		parent.RemoveChild(after)
	}
}

// isBlank: no text and no image in the subtree.
func isBlank(node *html.Node) bool {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		switch child.Type {
		case html.TextNode:
			if strings.TrimSpace(strings.ReplaceAll(child.Data, " ", " ")) != "" {
				return false
			}
		case html.ElementNode:
			if child.DataAtom == atom.Img || !isBlank(child) {
				return false
			}
		}
	}
	return true
}
