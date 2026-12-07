package agent

// Whether a GraphQL request over POST only reads (Rust agent/graphql.rs), for an integration that lets such reads
// run without the driver's approval. It fails closed: anything not clearly one query needs approval. The agent's
// claims count for nothing: only the parsed document that Orbit sends is checked. Rust uses apollo-parser; this is a
// parser of executable documents with the same limits.

import (
	"errors"
	"slices"
	"strings"
)

const (
	gqlRecursionLimit = 128
	gqlTokenLimit     = 32_768
)

// gqlWriteRootTypes are the root types of writes. A fragment on one of them is never part of a plain read.
var gqlWriteRootTypes = []string{"Mutation", "Subscription"}

var errGraphQL = errors.New("graphql syntax")

type gqlToken struct {
	kind  byte // 'n' name, 'p' punctuator, 's' string, '#' number, 0 end
	value string
}

func gqlLex(text string) ([]gqlToken, error) {
	var tokens []gqlToken
	i := 0
	isName := func(c byte, first bool) bool {
		return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (!first && c >= '0' && c <= '9')
	}
	for i < len(text) {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',':
			i++
		case strings.HasPrefix(text[i:], "\uFEFF"):
			i += len("\uFEFF")
		case c == '#':
			for i < len(text) && text[i] != '\n' && text[i] != '\r' {
				i++
			}
		case strings.HasPrefix(text[i:], "..."):
			tokens = append(tokens, gqlToken{'p', "..."})
			i += 3
		case strings.IndexByte("!$&()::=@[]{|}", c) >= 0:
			tokens = append(tokens, gqlToken{'p', string(c)})
			i++
		case isName(c, true):
			start := i
			for i < len(text) && isName(text[i], false) {
				i++
			}
			tokens = append(tokens, gqlToken{'n', text[start:i]})
		case c == '-' || (c >= '0' && c <= '9'):
			start := i
			if c == '-' {
				i++
			}
			digits := i
			for i < len(text) && text[i] >= '0' && text[i] <= '9' {
				i++
			}
			if i == digits {
				return nil, errGraphQL
			}
			if i < len(text) && text[i] == '.' {
				i++
				fraction := i
				for i < len(text) && text[i] >= '0' && text[i] <= '9' {
					i++
				}
				if i == fraction {
					return nil, errGraphQL
				}
			}
			if i < len(text) && (text[i] == 'e' || text[i] == 'E') {
				i++
				if i < len(text) && (text[i] == '+' || text[i] == '-') {
					i++
				}
				exponent := i
				for i < len(text) && text[i] >= '0' && text[i] <= '9' {
					i++
				}
				if i == exponent {
					return nil, errGraphQL
				}
			}
			if i < len(text) && (isName(text[i], true) || text[i] == '.') {
				return nil, errGraphQL
			}
			tokens = append(tokens, gqlToken{'#', text[start:i]})
		case strings.HasPrefix(text[i:], `"""`):
			end := strings.Index(text[i+3:], `"""`)
			for end >= 0 && end > 0 && text[i+3+end-1] == '\\' {
				next := strings.Index(text[i+3+end+3:], `"""`)
				if next < 0 {
					end = -1
					break
				}
				end += 3 + next
			}
			if end < 0 {
				return nil, errGraphQL
			}
			tokens = append(tokens, gqlToken{'s', text[i+3 : i+3+end]})
			i += 3 + end + 3
		case c == '"':
			i++
			start := i
			for {
				if i >= len(text) || text[i] == '\n' || text[i] == '\r' {
					return nil, errGraphQL
				}
				if text[i] == '\\' {
					i += 2
					continue
				}
				if text[i] == '"' {
					break
				}
				i++
			}
			tokens = append(tokens, gqlToken{'s', text[start:i]})
			i++
		default:
			return nil, errGraphQL
		}
		if len(tokens) > gqlTokenLimit {
			return nil, errGraphQL
		}
	}
	return tokens, nil
}

// gqlOperation is one operation definition of a document.
type gqlOperation struct {
	kind       string // query, mutation, subscription
	name       string
	directives bool
	// fields are the root selections: names of fields; "" marks a fragment spread or inline fragment.
	fields          []string
	fieldDirectives bool
}

type gqlDocument struct {
	operations []gqlOperation
	fragments  int
	// order is 'o' operation or 'f' fragment, per definition.
	order string
	// typeConditions are the type names of every type condition.
	typeConditions []string
}

type gqlParser struct {
	tokens []gqlToken
	at     int
	depth  int
	doc    *gqlDocument
}

func (p *gqlParser) peek() gqlToken {
	if p.at < len(p.tokens) {
		return p.tokens[p.at]
	}
	return gqlToken{}
}

func (p *gqlParser) is(kind byte, value string) bool {
	t := p.peek()
	return t.kind == kind && t.value == value
}

func (p *gqlParser) expect(kind byte, value string) error {
	if !p.is(kind, value) {
		return errGraphQL
	}
	p.at++
	return nil
}

func (p *gqlParser) name() (string, error) {
	t := p.peek()
	if t.kind != 'n' {
		return "", errGraphQL
	}
	p.at++
	return t.value, nil
}

func (p *gqlParser) enter() error {
	p.depth++
	if p.depth > gqlRecursionLimit {
		return errGraphQL
	}
	return nil
}

func (p *gqlParser) value(constant bool) error {
	if err := p.enter(); err != nil {
		return err
	}
	defer func() { p.depth-- }()
	t := p.peek()
	switch {
	case t.kind == 'p' && t.value == "$":
		if constant {
			return errGraphQL
		}
		p.at++
		_, err := p.name()
		return err
	case t.kind == '#' || t.kind == 's' || t.kind == 'n':
		p.at++
		return nil
	case t.kind == 'p' && t.value == "[":
		p.at++
		for !p.is('p', "]") {
			if p.peek().kind == 0 {
				return errGraphQL
			}
			if err := p.value(constant); err != nil {
				return err
			}
		}
		p.at++
		return nil
	case t.kind == 'p' && t.value == "{":
		p.at++
		for !p.is('p', "}") {
			if _, err := p.name(); err != nil {
				return err
			}
			if err := p.expect('p', ":"); err != nil {
				return err
			}
			if err := p.value(constant); err != nil {
				return err
			}
		}
		p.at++
		return nil
	}
	return errGraphQL
}

func (p *gqlParser) arguments() error {
	if !p.is('p', "(") {
		return nil
	}
	p.at++
	if p.is('p', ")") {
		return errGraphQL
	}
	for !p.is('p', ")") {
		if _, err := p.name(); err != nil {
			return err
		}
		if err := p.expect('p', ":"); err != nil {
			return err
		}
		if err := p.value(false); err != nil {
			return err
		}
	}
	p.at++
	return nil
}

// directives parses directives; true when there was one.
func (p *gqlParser) directives() (bool, error) {
	found := false
	for p.is('p', "@") {
		p.at++
		found = true
		if _, err := p.name(); err != nil {
			return false, err
		}
		if err := p.arguments(); err != nil {
			return false, err
		}
	}
	return found, nil
}

func (p *gqlParser) typeRef() error {
	if err := p.enter(); err != nil {
		return err
	}
	defer func() { p.depth-- }()
	if p.is('p', "[") {
		p.at++
		if err := p.typeRef(); err != nil {
			return err
		}
		if err := p.expect('p', "]"); err != nil {
			return err
		}
	} else if _, err := p.name(); err != nil {
		return err
	}
	if p.is('p', "!") {
		p.at++
	}
	return nil
}

func (p *gqlParser) typeCondition() error {
	if !p.is('n', "on") {
		return errGraphQL
	}
	p.at++
	name, err := p.name()
	if err != nil {
		return err
	}
	p.doc.typeConditions = append(p.doc.typeConditions, name)
	return nil
}

// selectionSet parses { … }; root collects the root selections of an operation.
func (p *gqlParser) selectionSet(root *gqlOperation) error {
	if err := p.enter(); err != nil {
		return err
	}
	defer func() { p.depth-- }()
	if err := p.expect('p', "{"); err != nil {
		return err
	}
	if p.is('p', "}") {
		return errGraphQL
	}
	for !p.is('p', "}") {
		if p.is('p', "...") {
			p.at++
			if root != nil {
				root.fields = append(root.fields, "")
			}
			switch {
			case p.is('n', "on"):
				if err := p.typeCondition(); err != nil {
					return err
				}
				fallthrough
			case p.is('p', "@") || p.is('p', "{"):
				if _, err := p.directives(); err != nil {
					return err
				}
				if err := p.selectionSet(nil); err != nil {
					return err
				}
			default:
				if _, err := p.name(); err != nil {
					return err
				}
				if _, err := p.directives(); err != nil {
					return err
				}
			}
			continue
		}
		name, err := p.name()
		if err != nil {
			return err
		}
		if p.is('p', ":") {
			p.at++
			if name, err = p.name(); err != nil {
				return err
			}
		}
		if root != nil {
			root.fields = append(root.fields, name)
		}
		if err := p.arguments(); err != nil {
			return err
		}
		directive, err := p.directives()
		if err != nil {
			return err
		}
		if directive && root != nil {
			root.fieldDirectives = true
		}
		if p.is('p', "{") {
			if err := p.selectionSet(nil); err != nil {
				return err
			}
		}
	}
	p.at++
	return nil
}

func parseGraphQL(text string) (*gqlDocument, error) {
	tokens, err := gqlLex(text)
	if err != nil {
		return nil, err
	}
	p := &gqlParser{tokens: tokens, doc: &gqlDocument{}}
	if len(tokens) == 0 {
		return nil, errGraphQL
	}
	for p.peek().kind != 0 {
		t := p.peek()
		switch {
		case t.kind == 'p' && t.value == "{":
			operation := gqlOperation{kind: "query"}
			if err := p.selectionSet(&operation); err != nil {
				return nil, err
			}
			p.doc.operations = append(p.doc.operations, operation)
			p.doc.order += "o"
		case t.kind == 'n' && (t.value == "query" || t.value == "mutation" || t.value == "subscription"):
			p.at++
			operation := gqlOperation{kind: t.value}
			if p.peek().kind == 'n' {
				operation.name, _ = p.name()
			}
			if p.is('p', "(") {
				p.at++
				if p.is('p', ")") {
					return nil, errGraphQL
				}
				for !p.is('p', ")") {
					if err := p.expect('p', "$"); err != nil {
						return nil, err
					}
					if _, err := p.name(); err != nil {
						return nil, err
					}
					if err := p.expect('p', ":"); err != nil {
						return nil, err
					}
					if err := p.typeRef(); err != nil {
						return nil, err
					}
					if p.is('p', "=") {
						p.at++
						if err := p.value(true); err != nil {
							return nil, err
						}
					}
					if _, err := p.directives(); err != nil {
						return nil, err
					}
				}
				p.at++
			}
			directive, err := p.directives()
			if err != nil {
				return nil, err
			}
			operation.directives = directive
			if err := p.selectionSet(&operation); err != nil {
				return nil, err
			}
			p.doc.operations = append(p.doc.operations, operation)
			p.doc.order += "o"
		case t.kind == 'n' && t.value == "fragment":
			p.at++
			name, err := p.name()
			if err != nil || name == "on" {
				return nil, errGraphQL
			}
			if err := p.typeCondition(); err != nil {
				return nil, err
			}
			if _, err := p.directives(); err != nil {
				return nil, err
			}
			if err := p.selectionSet(nil); err != nil {
				return nil, err
			}
			p.doc.fragments++
			p.doc.order += "f"
		default:
			// Schema definitions and anything else do not belong in a request.
			return nil, errGraphQL
		}
	}
	return p.doc, nil
}

// gqlRequest is the parsed document and the operationName of a JSON object with a query string, and only the keys
// variables and operationName beside it. Other keys, such as a persisted query id, could change what runs.
func gqlRequest(body any) (*gqlDocument, *string, bool) {
	request, ok := body.(map[string]any)
	if !ok {
		return nil, nil, false
	}
	query, ok := request["query"].(string)
	if !ok {
		return nil, nil, false
	}
	for key := range request {
		if key != "query" && key != "variables" && key != "operationName" {
			return nil, nil, false
		}
	}
	if variables, present := request["variables"]; present && variables != nil {
		if _, isObject := variables.(map[string]any); !isObject {
			return nil, nil, false
		}
	}
	var operationName *string
	switch name := request["operationName"].(type) {
	case nil:
	case string:
		operationName = &name
	default:
		return nil, nil, false
	}
	document, err := parseGraphQL(query)
	if err != nil {
		return nil, nil, false
	}
	return document, operationName, true
}

// IsReadOnlyGraphQL is true only for a JSON object with a query string that holds exactly one query operation (and
// fragments), and only the keys variables and operationName beside it.
func IsReadOnlyGraphQL(body any) bool {
	document, operationName, ok := gqlRequest(body)
	if !ok {
		return false
	}
	for _, operation := range document.operations {
		if operation.kind != "query" || operation.directives ||
			(operationName != nil && operation.name != *operationName) {
			return false
		}
	}
	for _, condition := range document.typeConditions {
		if slices.Contains(gqlWriteRootTypes, condition) {
			return false
		}
	}
	return len(document.operations) == 1
}

// MutationFields is the root fields of a request that is exactly one mutation, by their names (not their aliases);
// nil (fail closed) for anything else: another operation beside it, a fragment, a directive.
func MutationFields(body any) []string {
	document, operationName, ok := gqlRequest(body)
	if !ok || document.order != "o" {
		return nil
	}
	operation := document.operations[0]
	if operation.directives || operation.kind != "mutation" || operation.fieldDirectives ||
		(operationName != nil && operation.name != *operationName) {
		return nil
	}
	for _, field := range operation.fields {
		if field == "" {
			return nil
		}
	}
	if len(operation.fields) == 0 {
		return nil
	}
	return operation.fields
}
