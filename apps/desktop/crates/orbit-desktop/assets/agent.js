// The agent's hands in its tab of the Orbit browser (src/agent_run.rs runs it with `(…)(op, args)` and reads the JSON
// it returns). It reads the page as an outline with refs (like Vercel's agent-browser and Playwright's AI snapshot),
// finds an element by ref, marks it, and, where the app has no trusted input (Linux), clicks and types itself. On
// Windows the app clicks and types with the DevTools protocol at the point this script returns. Refs live in a map on
// the page's window under a symbol and end with the next snapshot or page.
(function (op, args) {
  const REFS = Symbol.for('orbit.agent.refs')
  const MAX_LINES = 400
  const MAX_NAME = 100
  const refs = () => window[REFS] || new Map()
  const clip = (text, max) => {
    const t = String(text || '').replace(/\s+/g, ' ').trim()
    return t.length > max ? t.slice(0, max) + '…' : t
  }
  const visible = (el) => {
    const rect = el.getBoundingClientRect()
    if (rect.width < 1 || rect.height < 1) return false
    const style = getComputedStyle(el)
    return style.visibility !== 'hidden' && style.display !== 'none' && style.opacity !== '0'
  }
  const role = (el) => {
    const explicit = el.getAttribute('role')
    if (explicit) return explicit.split(' ')[0]
    const tag = el.tagName.toLowerCase()
    if (tag === 'a') return 'link'
    if (tag === 'button' || tag === 'summary') return 'button'
    if (/^h[1-6]$/.test(tag)) return 'heading'
    if (tag === 'select') return 'combobox'
    if (tag === 'textarea') return 'textbox'
    if (tag === 'img') return 'img'
    if (tag === 'input') {
      const type = (el.getAttribute('type') || 'text').toLowerCase()
      if (type === 'checkbox' || type === 'radio') return type
      if (type === 'submit' || type === 'button' || type === 'reset' || type === 'image') return 'button'
      if (type === 'search') return 'searchbox'
      if (type === 'range') return 'slider'
      return 'textbox'
    }
    return tag
  }
  const labelOf = (el) => {
    const by = el.getAttribute('aria-labelledby')
    if (by) {
      const text = by.split(/\s+/).map((id) => document.getElementById(id)).filter(Boolean).map((n) => n.textContent).join(' ')
      if (text.trim()) return text
    }
    if (el.getAttribute('aria-label')) return el.getAttribute('aria-label')
    // a label's own text, without the text of the field inside it (a <select>'s options)
    if (el.labels && el.labels.length)
      return Array.from(el.labels)
        .map((l) => Array.from(l.childNodes).filter((n) => !(n.nodeType === 1 && n.matches('input,select,textarea,button'))).map((n) => n.textContent).join(''))
        .join(' ')
    if (el.tagName === 'IMG') return el.getAttribute('alt') || ''
    if (el.tagName === 'INPUT' && /^(submit|button|reset)$/i.test(el.type)) return el.value
    const text = el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' ? '' : el.innerText || el.textContent
    return text || el.getAttribute('placeholder') || el.getAttribute('title') || el.getAttribute('name') || ''
  }
  // Fields an agent must never type into: passwords and payment details.
  const secret = (el) => {
    if (el.tagName !== 'INPUT' && el.tagName !== 'TEXTAREA') return ''
    const type = (el.getAttribute('type') || '').toLowerCase()
    const auto = (el.getAttribute('autocomplete') || '').toLowerCase()
    const named = [el.name, el.id, el.getAttribute('aria-label'), el.getAttribute('placeholder')].join(' ')
    if (type === 'password' || /current-password|new-password|one-time-code/.test(auto)) return 'password'
    if (/\bcc-|\bcard/.test(auto) || /(card|cc)[ _-]?(num|number|no)|cvv|cvc|csc|security code|iban|expir/i.test(named)) return 'payment'
    return ''
  }
  const INTERACTIVE = 'a[href],button,input:not([type=hidden]),select,textarea,summary,[role=button],[role=link],[role=checkbox],[role=radio],[role=tab],[role=menuitem],[role=switch],[role=option],[role=combobox],[role=textbox],[role=searchbox],[contenteditable=true],[tabindex]:not([tabindex="-1"])'
  const find = (ref) => {
    const el = refs().get(String(ref))
    return el && el.isConnected ? el : null
  }
  const center = (el) => {
    el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' })
    const r = el.getBoundingClientRect()
    return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + r.height / 2), w: innerWidth, h: innerHeight }
  }
  const mark = (el) => {
    const r = el.getBoundingClientRect()
    const ring = document.createElement('div')
    ring.setAttribute('aria-hidden', 'true')
    ring.style.cssText = `position:fixed;z-index:2147483647;pointer-events:none;left:${r.left - 4}px;top:${r.top - 4}px;width:${r.width + 8}px;height:${r.height + 8}px;border:3px solid #e11d74;border-radius:6px;box-shadow:0 0 0 4px #e11d7433;transition:opacity .4s`
    document.documentElement.append(ring)
    setTimeout(() => (ring.style.opacity = '0'), 700)
    setTimeout(() => ring.remove(), 1200)
  }
  const page = () => ({ url: location.href, title: document.title, w: innerWidth, h: innerHeight })
  const answer = (value) => JSON.stringify(Object.assign(page(), value))
  const missing = () => answer({ error: 'That ref is not on the page any more: take a new snapshot.' })

  if (op === 'info') return answer({})
  // Before a picture: password and payment fields show discs only, also a pre-filled one or one shown as text; after
  // it, they look as before. (Their values never go into a snapshot either.)
  const MASKED = Symbol.for('orbit.agent.masked')
  if (op === 'mask') {
    const masked = []
    for (const el of document.querySelectorAll('input, textarea')) {
      if (!secret(el)) continue
      masked.push([el, el.style.getPropertyValue('-webkit-text-security'), el.style.getPropertyPriority('-webkit-text-security')])
      el.style.setProperty('-webkit-text-security', 'disc', 'important')
    }
    window[MASKED] = masked
    return answer({ masked: masked.length })
  }
  if (op === 'unmask') {
    for (const [el, value, priority] of window[MASKED] || []) el.style.setProperty('-webkit-text-security', value, priority)
    window[MASKED] = []
    return answer({})
  }
  if (op === 'snapshot') {
    const map = new Map()
    const lines = []
    let n = 0
    const seen = new Set()
    for (const el of document.querySelectorAll(INTERACTIVE + ',h1,h2,h3,h4,h5,h6,img[alt]:not([alt=""]),[role=heading],[role=alert],[role=dialog]')) {
      if (lines.length >= MAX_LINES) {
        lines.push('- … (more: scroll, then take a new snapshot)')
        break
      }
      if (seen.has(el) || !visible(el) || el.closest('[aria-hidden=true]')) continue
      seen.add(el)
      const r = role(el)
      const name = clip(labelOf(el), MAX_NAME)
      if (r === 'heading' || r === 'img' || r === 'alert' || r === 'dialog') {
        if (name) lines.push(`- ${r} ${JSON.stringify(name)}`)
        continue
      }
      const ref = 'e' + ++n
      map.set(ref, el)
      let line = `- ${r}${name ? ' ' + JSON.stringify(name) : ''} [ref=${ref}]`
      if ((el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') && !secret(el) && el.value && r !== 'button') line += ` value=${JSON.stringify(clip(el.value, 60))}`
      if (el.tagName === 'SELECT' && el.selectedOptions[0]) line += ` value=${JSON.stringify(clip(el.selectedOptions[0].text, 60))}`
      if ((r === 'checkbox' || r === 'radio') && el.checked) line += ' checked'
      if (el.disabled) line += ' disabled'
      if (secret(el)) line += ` (${secret(el)} field: the driver types it)`
      lines.push(line)
    }
    window[REFS] = map
    return answer({ text: lines.join('\n') || '(nothing to use on this page)' })
  }
  if (op === 'extract') return answer({ text: (document.body ? document.body.innerText : '').slice(0, 50000) })
  if (op === 'scroll') {
    scrollBy({ top: (args.direction === 'up' ? -0.8 : 0.8) * innerHeight, behavior: 'instant' })
    return answer({})
  }
  const el = find(args.ref)
  if (!el) return missing()
  if (op === 'locate') {
    const at = center(el)
    mark(el)
    return answer({ x: at.x, y: at.y, secret: secret(el) })
  }
  if (op === 'click') {
    const at = center(el)
    mark(el)
    el.focus && el.focus()
    el.click()
    return answer({ x: at.x, y: at.y })
  }
  if (op === 'focus' || op === 'type') {
    const kind = secret(el)
    const at = center(el)
    if (kind) return answer({ x: at.x, y: at.y, secret: kind })
    mark(el)
    el.focus()
    if (el.isContentEditable) document.execCommand('selectAll')
    else if (el.select) el.select()
    if (op === 'type') {
      if (el.isContentEditable) document.execCommand('insertText', false, args.text)
      else {
        const proto = el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype
        Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, args.text)
        el.dispatchEvent(new Event('input', { bubbles: true }))
        el.dispatchEvent(new Event('change', { bubbles: true }))
      }
      if (args.submit) {
        el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, bubbles: true }))
        if (el.form) el.form.requestSubmit ? el.form.requestSubmit() : el.form.submit()
      }
    }
    return answer({ x: at.x, y: at.y })
  }
  if (op === 'select') {
    if (el.tagName !== 'SELECT') return answer({ error: 'That ref is not a list field (<select>): click it open, take a snapshot and click the option.' })
    const wanted = String(args.value).trim().toLowerCase()
    const option = Array.from(el.options).find((o) => o.value.toLowerCase() === wanted || o.text.trim().toLowerCase() === wanted)
    if (!option) return answer({ error: 'No such option. The options: ' + Array.from(el.options).map((o) => o.text.trim()).join(', ').slice(0, 500) })
    const at = center(el)
    mark(el)
    el.value = option.value
    el.dispatchEvent(new Event('input', { bubbles: true }))
    el.dispatchEvent(new Event('change', { bubbles: true }))
    return answer({ x: at.x, y: at.y })
  }
  return answer({ error: 'unknown step' })
})
