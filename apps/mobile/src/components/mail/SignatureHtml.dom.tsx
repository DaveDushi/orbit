'use dom'

// The signature of the compose screen as it is sent: its colours, table and logo (the web composer's signature block).
// The server sanitizes every signature; this second pass, the web's `cleanSignatureHtml`, keeps old or pasted HTML from
// running anything here: an allowlist of tags and attributes, and links and images with safe URLs only. Links do not
// open (the signature is a preview, not a page).
import type { DOMProps } from 'expo/dom'
import { useEffect, useMemo, useRef } from 'react'

const TAGS = new Set(['a', 'abbr', 'b', 'big', 'blockquote', 'br', 'center', 'code', 'div', 'em', 'font', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'hr', 'i', 'img', 'li', 'ol', 'p', 'pre', 's', 'small', 'span', 'strike', 'strong', 'sub', 'sup', 'table', 'tbody', 'td', 'tfoot', 'th', 'thead', 'tr', 'u', 'ul'])
/** Elements dropped with their content. */
const DROPPED = new Set(['script', 'style', 'template', 'iframe', 'object', 'embed', 'svg', 'math', 'noscript', 'title', 'textarea', 'select'])
const ATTRIBUTES = new Set(['style', 'href', 'src', 'alt', 'title', 'width', 'height', 'align', 'valign', 'cellpadding', 'cellspacing', 'border', 'bgcolor', 'colspan', 'rowspan', 'color', 'size', 'face', 'dir', 'lang'])
const LINK = /^(https?:|mailto:|tel:)/i
const IMAGE = /^https?:/i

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
    clean(element, copy)
    into.appendChild(copy)
  }
}

function cleanSignatureHtml(html: string): string {
  const source = document.createElement('template')
  source.innerHTML = html
  const out = document.createElement('div')
  clean(source.content, out)
  return out.innerHTML
}

export interface SignatureHtmlProps {
  html: string
  /** The text colour of a signature without its own, and the page behind it. */
  color: string
  background: string
  onHeight: (height: number) => Promise<void>
  dom?: DOMProps
}

export default function SignatureHtml({ html, color, background, onHeight }: SignatureHtmlProps) {
  const box = useRef<HTMLDivElement>(null)
  const clean = useMemo(() => cleanSignatureHtml(html), [html])
  const report = useRef(onHeight)
  report.current = onHeight
  useEffect(() => {
    const element = box.current
    if (!element) return
    const send = () => void report.current(Math.ceil(element.getBoundingClientRect().height))
    send()
    const observer = new ResizeObserver(send)
    observer.observe(element)
    // a logo that loads later changes the height
    element.querySelectorAll('img').forEach((image) => image.addEventListener('load', send))
    return () => observer.disconnect()
  }, [clean])
  return (
    // the web view's #root is a flex row: the root must grow (see .ai/lessons.md)
    <div style={{ flex: 1, margin: 0, background }}>
      <div
        ref={box}
        onClickCapture={(event) => event.preventDefault()}
        style={{ color, fontFamily: '-apple-system, system-ui, sans-serif', fontSize: 14, lineHeight: 1.45, overflowWrap: 'anywhere', paddingBottom: 1 }}
        dangerouslySetInnerHTML={{ __html: clean }}
      />
    </div>
  )
}
