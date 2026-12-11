// Signature HTML shown in the app (the composer, settings previews). The server sanitizes every signature already;
// this second pass keeps pasted or old HTML from running anything in the app's page: an allowlist of tags and
// attributes, links and images with safe URLs only.

const TAGS = new Set(['a', 'abbr', 'b', 'big', 'blockquote', 'br', 'center', 'code', 'div', 'em', 'font', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'hr', 'i', 'img', 'li', 'ol', 'p', 'pre', 's', 'small', 'span', 'strike', 'strong', 'sub', 'sup', 'table', 'tbody', 'td', 'tfoot', 'th', 'thead', 'tr', 'u', 'ul'])
/** Elements dropped with their content. */
const DROPPED = new Set(['script', 'style', 'template', 'iframe', 'object', 'embed', 'svg', 'math', 'noscript', 'title', 'textarea', 'select'])
const ATTRIBUTES = new Set(['style', 'href', 'src', 'alt', 'title', 'width', 'height', 'align', 'valign', 'cellpadding', 'cellspacing', 'border', 'bgcolor', 'colspan', 'rowspan', 'color', 'size', 'face', 'dir', 'lang'])
const LINK = /^(https?:|mailto:|tel:)/i
const IMAGE = /^(https?:|cid:)/i

function clean(node: Node, into: Node) {
  for (const child of Array.from(node.childNodes)) {
    if (child.nodeType === 3) {
      into.appendChild(document.createTextNode(child.textContent ?? ''))
      continue
    }
    if (child.nodeType !== 1) continue
    const element = child as Element
    const tag = element.tagName.toLowerCase()
    if (DROPPED.has(tag)) continue
    if (!TAGS.has(tag)) {
      clean(element, into)
      continue
    }
    const copy = document.createElement(tag)
    for (const { name, value } of Array.from(element.attributes)) {
      const key = name.toLowerCase()
      if (!ATTRIBUTES.has(key)) continue
      if (key === 'href' && !LINK.test(value.trim())) continue
      if (key === 'src' && !IMAGE.test(value.trim())) continue
      if (key === 'style' && /url\s*\(|expression|javascript:|@import|\\/i.test(value)) continue
      copy.setAttribute(key, value)
    }
    if (tag === 'a') copy.setAttribute('rel', 'noopener noreferrer')
    clean(element, copy)
    into.appendChild(copy)
  }
}

/** Signature HTML without scripts, handlers, forms or style sheets; inline styles, tables and images stay. */
export function cleanSignatureHtml(html: string): string {
  const source = document.createElement('template')
  source.innerHTML = html
  const out = document.createElement('div')
  clean(source.content, out)
  return out.innerHTML
}

/** HTML that the mail text editor would lose (a table, an image, colours): edit it as HTML. */
export function needsHtmlEditing(html: string): boolean {
  return /<(table|img|font)\b|\sstyle=/i.test(html)
}
