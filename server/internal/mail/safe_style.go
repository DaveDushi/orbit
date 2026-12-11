package mail

// The safe CSS of the HTML a member writes (signatures, snippets, outgoing mail): a `style` attribute keeps only
// the declarations of an allowlist, each value checked for its property, and is written again from the checked
// parts. Nothing of the original text passes unchecked, so url(), expression(), @import, escapes, comments and
// broken quotes cannot reach the output. Received mail is shown with its own filter (html.go).

import (
	"strings"
)

// safeFontFamilies are the font families a style may name: web-safe families and the generic ones.
var safeFontFamilies = map[string]bool{
	"arial": true, "helvetica": true, "helvetica neue": true, "verdana": true, "tahoma": true, "trebuchet ms": true,
	"georgia": true, "times new roman": true, "times": true, "courier new": true, "courier": true, "garamond": true,
	"palatino": true, "palatino linotype": true, "book antiqua": true, "lucida sans unicode": true,
	"lucida grande": true, "lucida console": true, "segoe ui": true, "calibri": true, "cambria": true, "candara": true,
	"impact": true, "comic sans ms": true, "system-ui": true, "-apple-system": true, "roboto": true,
	"sans-serif": true, "serif": true, "monospace": true, "cursive": true,
}

var borderStyles = keywords("none", "hidden", "solid", "dashed", "dotted", "double", "groove", "ridge", "inset", "outset")

// safeProperties checks the value of each allowed property and returns it as written to the output.
var safeProperties = map[string]func(string) (string, bool){
	"color":            colourValue,
	"background-color": colourValue,
	"font-size": oneOf(keywords("xx-small", "x-small", "small", "medium", "large", "x-large", "xx-large",
		"smaller", "larger"), lengthValue),
	"font-weight":     keywordValue(keywords("normal", "bold", "bolder", "lighter", "100", "200", "300", "400", "500", "600", "700", "800", "900")),
	"font-style":      keywordValue(keywords("normal", "italic", "oblique")),
	"font-family":     fontFamilyValue,
	"line-height":     oneOf(keywords("normal"), numberValue, lengthValue),
	"letter-spacing":  oneOf(keywords("normal"), lengthValue),
	"text-align":      keywordValue(keywords("left", "right", "center", "justify", "start", "end")),
	"text-transform":  keywordValue(keywords("none", "uppercase", "lowercase", "capitalize")),
	"text-decoration": textDecorationValue,
	"vertical-align": oneOf(keywords("baseline", "top", "middle", "bottom", "text-top", "text-bottom", "sub",
		"super"), lengthValue),
	"padding":              boxValue(lengthValue),
	"padding-top":          lengthValue,
	"padding-right":        lengthValue,
	"padding-bottom":       lengthValue,
	"padding-left":         lengthValue,
	"margin":               boxValue(oneOf(keywords("auto"), lengthValue)),
	"margin-top":           oneOf(keywords("auto"), lengthValue),
	"margin-right":         oneOf(keywords("auto"), lengthValue),
	"margin-bottom":        oneOf(keywords("auto"), lengthValue),
	"margin-left":          oneOf(keywords("auto"), lengthValue),
	"border":               borderValue,
	"border-top":           borderValue,
	"border-right":         borderValue,
	"border-bottom":        borderValue,
	"border-left":          borderValue,
	"border-width":         boxValue(lengthValue),
	"border-style":         boxValue(keywordValue(borderStyles)),
	"border-color":         boxValue(colourValue),
	"border-radius":        boxValue(lengthValue),
	"border-collapse":      keywordValue(keywords("collapse", "separate")),
	"width":                oneOf(keywords("auto"), sizeValue),
	"max-width":            oneOf(keywords("none"), sizeValue),
	"min-width":            sizeValue,
	"height":               oneOf(keywords("auto"), sizeValue),
	"max-height":           oneOf(keywords("none"), sizeValue),
	"min-height":           sizeValue,
	"display":              keywordValue(keywords("block", "inline", "inline-block", "table", "table-row", "table-cell", "none")),
	"white-space":          keywordValue(keywords("normal", "nowrap", "pre", "pre-wrap", "pre-line")),
	"text-indent":          lengthValue,
	"background":           colourValue,
	"word-break":           keywordValue(keywords("normal", "break-all", "keep-all", "break-word")),
	"overflow-wrap":        keywordValue(keywords("normal", "anywhere", "break-word")),
	"list-style-type":      keywordValue(keywords("none", "disc", "circle", "square", "decimal")),
	"table-layout":         keywordValue(keywords("auto", "fixed")),
	"outline":              keywordValue(keywords("none")),
	"mso-line-height-rule": keywordValue(keywords("exactly", "at-least")),
}

// SafeStyle filters a `style` attribute: the allowed declarations, `name: value` joined with `; `. "" when none
// is left. A style with a backslash (CSS escapes), a comment or an angle bracket is dropped whole.
func SafeStyle(style string) string {
	if strings.ContainsAny(style, "\\<>@") || strings.Contains(style, "/*") {
		return ""
	}
	var out []string
	for _, declaration := range strings.Split(style, ";") {
		name, value, ok := strings.Cut(declaration, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(value)
		if lower := strings.ToLower(value); strings.HasSuffix(lower, "!important") {
			value = strings.TrimSpace(value[:len(value)-len("!important")])
		}
		check, ok := safeProperties[name]
		if !ok || value == "" || len(value) > 200 || hasControl(value) {
			continue
		}
		if clean, ok := check(value); ok {
			out = append(out, name+": "+clean)
		}
	}
	return strings.Join(out, "; ")
}

func hasControl(value string) bool {
	for _, c := range value {
		if c < 0x20 || c == 0x7f || c > 0x7e {
			return true
		}
	}
	return false
}

func keywords(words ...string) map[string]bool {
	set := make(map[string]bool, len(words))
	for _, word := range words {
		set[word] = true
	}
	return set
}

func keywordValue(set map[string]bool) func(string) (string, bool) {
	return func(value string) (string, bool) {
		value = strings.ToLower(value)
		return value, set[value]
	}
}

// oneOf takes a keyword of set, else the first check that passes.
func oneOf(set map[string]bool, checks ...func(string) (string, bool)) func(string) (string, bool) {
	return func(value string) (string, bool) {
		if lower := strings.ToLower(value); set[lower] {
			return lower, true
		}
		for _, check := range checks {
			if clean, ok := check(value); ok {
				return clean, true
			}
		}
		return "", false
	}
}

// boxValue is one to four values of check (padding, margin, border sides).
func boxValue(check func(string) (string, bool)) func(string) (string, bool) {
	return func(value string) (string, bool) {
		parts := splitValue(value)
		if len(parts) == 0 || len(parts) > 4 {
			return "", false
		}
		for i, part := range parts {
			clean, ok := check(part)
			if !ok {
				return "", false
			}
			parts[i] = clean
		}
		return strings.Join(parts, " "), true
	}
}

// borderValue is a width, a style and a colour, each at most once, in any order.
func borderValue(value string) (string, bool) {
	parts := splitValue(value)
	if len(parts) == 0 || len(parts) > 3 {
		return "", false
	}
	for i, part := range parts {
		if clean, ok := lengthValue(part); ok {
			parts[i] = clean
		} else if lower := strings.ToLower(part); borderStyles[lower] {
			parts[i] = lower
		} else if clean, ok := colourValue(part); ok {
			parts[i] = clean
		} else {
			return "", false
		}
	}
	return strings.Join(parts, " "), true
}

var decorationLines = keywords("none", "underline", "overline", "line-through", "solid", "double", "dotted", "dashed", "wavy")

func textDecorationValue(value string) (string, bool) {
	parts := splitValue(value)
	if len(parts) == 0 || len(parts) > 4 {
		return "", false
	}
	for i, part := range parts {
		if lower := strings.ToLower(part); decorationLines[lower] {
			parts[i] = lower
		} else if clean, ok := colourValue(part); ok {
			parts[i] = clean
		} else {
			return "", false
		}
	}
	return strings.Join(parts, " "), true
}

// splitValue splits a value at spaces outside parentheses (`1px solid rgb(0, 0, 0)` has three parts).
func splitValue(value string) []string {
	var parts []string
	depth, start := 0, -1
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c == '(':
			depth++
		case c == ')':
			depth--
		}
		if c == ' ' || c == '\t' {
			if depth == 0 && start >= 0 {
				parts = append(parts, value[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		parts = append(parts, value[start:])
	}
	return parts
}

// numberValue is a plain number (line-height: 1.4).
func numberValue(value string) (string, bool) {
	number, rest := cutNumber(value)
	return number, number != "" && rest == "" && !strings.HasPrefix(number, "-")
}

// lengthValue is a number with px, em, rem, pt or %, or 0.
func lengthValue(value string) (string, bool) {
	return unitValue(value, "px", "em", "rem", "pt", "%")
}

// sizeValue is a width or a height: px or %, or 0.
func sizeValue(value string) (string, bool) {
	clean, ok := unitValue(value, "px", "%")
	return clean, ok && !strings.HasPrefix(clean, "-")
}

func unitValue(value string, units ...string) (string, bool) {
	number, unit := cutNumber(strings.ToLower(value))
	if number == "" {
		return "", false
	}
	if unit == "" {
		return number, strings.Trim(number, "-0.") == ""
	}
	for _, allowed := range units {
		if unit == allowed {
			return number + unit, true
		}
	}
	return "", false
}

// cutNumber splits `-1.5px` into `-1.5` and `px`; number is "" when value does not start with a number.
func cutNumber(value string) (number, rest string) {
	i := 0
	if i < len(value) && (value[i] == '-' || value[i] == '+') {
		i++
	}
	digits, dot := 0, false
	for ; i < len(value); i++ {
		c := value[i]
		if c >= '0' && c <= '9' {
			digits++
		} else if c == '.' && !dot {
			dot = true
		} else {
			break
		}
	}
	if digits == 0 || digits > 8 {
		return "", value
	}
	return strings.TrimPrefix(value[:i], "+"), value[i:]
}

// colourValue is #hex (3, 4, 6 or 8 digits), rgb()/rgba() of numbers, or a colour name (letters only).
func colourValue(value string) (string, bool) {
	value = strings.ToLower(value)
	if hex, ok := strings.CutPrefix(value, "#"); ok {
		switch len(hex) {
		case 3, 4, 6, 8:
		default:
			return "", false
		}
		for i := 0; i < len(hex); i++ {
			if !isHex(hex[i]) {
				return "", false
			}
		}
		return value, true
	}
	for _, function := range []string{"rgb(", "rgba("} {
		args, ok := strings.CutPrefix(value, function)
		if !ok {
			continue
		}
		args, ok = strings.CutSuffix(args, ")")
		if !ok {
			return "", false
		}
		fields := strings.FieldsFunc(args, func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
		if len(fields) < 3 || len(fields) > 4 {
			return "", false
		}
		for i, field := range fields {
			number, unit := cutNumber(field)
			if number == "" || strings.HasPrefix(number, "-") || unit != "" && unit != "%" {
				return "", false
			}
			fields[i] = number + unit
		}
		return function + strings.Join(fields, ", ") + ")", true
	}
	if len(value) < 3 || len(value) > 20 {
		return "", false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 'a' || value[i] > 'z' {
			return "", false
		}
	}
	return value, true
}

// fontFamilyValue is a list of families of safeFontFamilies; multi-word names are quoted again.
func fontFamilyValue(value string) (string, bool) {
	var families []string
	for _, family := range strings.Split(value, ",") {
		family = strings.TrimSpace(family)
		if len(family) >= 2 && (family[0] == '"' || family[0] == '\'') && family[len(family)-1] == family[0] {
			family = family[1 : len(family)-1]
		}
		family = strings.ToLower(strings.Join(strings.Fields(family), " "))
		if !safeFontFamilies[family] {
			continue
		}
		if strings.Contains(family, " ") {
			family = "'" + family + "'"
		}
		families = append(families, family)
	}
	return strings.Join(families, ", "), len(families) > 0
}

// SignatureClass marks the signature in a message the web composer wrote (`<div class="orbit-signature">`), so a
// saved draft opens with its signature as one block again. It is the only class that stays.
const SignatureClass = "orbit-signature"

// safeHTMLAttribute checks the presentation attributes of tables and images that mail apps need (width, height,
// align, valign, cellpadding, cellspacing, border, bgcolor) and filters `style`; other attributes pass as they are.
func safeHTMLAttribute(_, attribute, value string) (string, bool) {
	switch attribute {
	case "width", "height", "cellpadding", "cellspacing", "border", "align", "valign", "bgcolor":
		value = strings.TrimSpace(value)
	}
	switch attribute {
	case "style":
		clean := SafeStyle(value)
		return clean, clean != ""
	case "width", "height":
		number, unit := cutNumber(value)
		return number + unit, number != "" && !strings.HasPrefix(number, "-") && (unit == "" || unit == "%" || unit == "px")
	case "cellpadding", "cellspacing", "border":
		number, rest := cutNumber(value)
		return number, number != "" && rest == "" && !strings.ContainsAny(number, "-.")
	case "align":
		return keywordValue(keywords("left", "right", "center", "justify", "top", "middle", "bottom"))(value)
	case "valign":
		return keywordValue(keywords("top", "middle", "bottom", "baseline"))(value)
	case "bgcolor":
		return colourValue(value)
	case "class":
		return value, value == SignatureClass
	}
	return value, true
}
