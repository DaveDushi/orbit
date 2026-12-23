package doc

import (
	"strings"

	ygo "github.com/Deln0r/ygo"
)

// Anchor is the text of a document that carries one thread's comment mark (BlockNote's `comment` mark, attribute
// `{threadId, orphan}` on the text runs).
type Anchor struct {
	// Text is the marked text in document order; the parts of different blocks are joined with "\n".
	Text string
	// Blocks is how many blocks the marked text spans (0: the thread has no anchor in the document).
	Blocks int
}

// AnchorOf finds the anchor of threadID in the document (it takes a read transaction).
func AnchorOf(d *ygo.Doc, threadID string) Anchor {
	fragment := ygo.NewXmlFragment(d, Fragment)
	txn := d.ReadTxn()
	defer txn.Close()
	var parts []string
	var current strings.Builder
	lastBlock := -1
	block := 0
	var walk func(parent xmlParent, depth int)
	walk = func(parent xmlParent, depth int) {
		if depth > MaxXMLDepth {
			return
		}
		for _, child := range children(parent) {
			switch c := child.(type) {
			case *ygo.XmlElement:
				if c.NodeName() == "blockContainer" {
					block++
				}
				walk(c, depth+1)
			case *ygo.XmlText:
				c.Range(func(kind ygo.ChunkKind, value any, attrs ygo.Attrs) bool {
					text, ok := value.(string)
					if kind != ygo.ChunkString || !ok || !marked(attrs, threadID) {
						return true
					}
					if lastBlock != block && lastBlock >= 0 {
						parts = append(parts, current.String())
						current.Reset()
					}
					lastBlock = block
					current.WriteString(text)
					return true
				})
			}
		}
	}
	walk(fragment, 0)
	if lastBlock < 0 {
		return Anchor{}
	}
	parts = append(parts, current.String())
	return Anchor{Text: strings.Join(parts, "\n"), Blocks: len(parts)}
}

// marked: the run carries the comment mark of threadID. y-prosemirror keeps a mark that may overlap others of its
// type under `comment--<hash of its attributes>`, so every such key counts.
func marked(attrs ygo.Attrs, threadID string) bool {
	for key, value := range attrs {
		if key != "comment" && !strings.HasPrefix(key, "comment--") {
			continue
		}
		if mark, ok := fromY(value).(map[string]any); ok && mark["threadId"] == threadID {
			return true
		}
	}
	return false
}

// SameText: two texts are the same apart from runs of white space (the editor and the server may break lines
// differently).
func SameText(a, b string) bool {
	return strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ")
}

// MarkComment gives the first run of text in the document the comment mark of threadID, as an editor does when a
// thread starts (under a `comment--…` key, like y-prosemirror; fixtures and tests); false when the text is not in one
// text run.
func MarkComment(d *ygo.Doc, text, threadID string) bool {
	fragment := ygo.NewXmlFragment(d, Fragment)
	txn := d.WriteTxn()
	defer txn.Commit()
	var found bool
	var walk func(parent xmlParent)
	walk = func(parent xmlParent) {
		for _, child := range children(parent) {
			if found {
				return
			}
			switch c := child.(type) {
			case *ygo.XmlElement:
				walk(c)
			case *ygo.XmlText:
				whole := c.String()
				if index := strings.Index(whole, text); index >= 0 {
					found = c.Format(txn, uint64(utf16Len(whole[:index])), uint64(utf16Len(text)),
						ygo.Attrs{"comment--" + threadID: map[string]any{"threadId": threadID, "orphan": false}}) == nil
				}
			}
		}
	}
	walk(fragment)
	return found
}
