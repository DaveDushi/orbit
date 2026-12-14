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
      // browser_upload takes it
      if (type === 'file') return 'file-field'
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
  const INTERACTIVE = 'a[href],button,input:not([type=hidden]),select,textarea,summary,[role=button],[role=link],[role=checkbox],[role=radio],[role=tab],[role=menuitem],[role=switch],[role=option],[role=combobox],[role=textbox],[role=searchbox],[contenteditable=true],[tabindex]:not([tabindex="-1"]),[draggable=true]'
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
  // the page's HTTP status (Chromium; 0 where the browser does not tell), for the agent's diagnostics
  const status = () => {
    try {
      const nav = performance.getEntriesByType('navigation')[0]
      return nav && nav.responseStatus ? nav.responseStatus : 0
    } catch {
      return 0
    }
  }
  // Dialogs the page opened since the last step (assets/agent_init.js answers them).
  const dialogs = () => {
    const list = window[Symbol.for('orbit.agent.dialogs')] || []
    return list.splice(0, list.length)
  }
  const page = () => ({ url: location.href, title: document.title, w: innerWidth, h: innerHeight, status: status(), ready: document.readyState })
  const answer = (value) => JSON.stringify(Object.assign(page(), value, { dialogs: dialogs() }))
  // The values of password and payment fields now on the page: never in anything an agent reads.
  const scrub = (text) => {
    let out = String(text)
    for (const field of document.querySelectorAll('input, textarea')) {
      if (secret(field) && field.value && field.value.length >= 4) out = out.split(field.value).join('••••')
    }
    return out
  }
  const fire = (target, type, init, Kind = MouseEvent) => target.dispatchEvent(new Kind(type, Object.assign({ bubbles: true, cancelable: true, view: window }, init)))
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
  if (op === 'extract') return answer({ text: scrub((document.body ? document.body.innerText : '').slice(0, 50000)) })
  // browser_wait_for: every condition given holds (the app asks again until its timeout).
  if (op === 'wait') {
    const IDLE = Symbol.for('orbit.agent.idle')
    let met = true
    const missing_ = []
    if (args.ref) {
      const target = find(args.ref)
      if (!target || !visible(target)) (met = false), missing_.push(`${args.ref} visible`)
    }
    if (args.text && !(document.body ? document.body.innerText : '').includes(args.text)) (met = false), missing_.push(`the text ${JSON.stringify(args.text)}`)
    if (args.state === 'load' && document.readyState !== 'complete') (met = false), missing_.push('the page loaded')
    if (args.state === 'idle') {
      const count = performance.getEntriesByType('resource').length
      const last = window[IDLE]
      const now = Date.now()
      if (!last || last.count !== count) window[IDLE] = { count, since: now }
      if (document.readyState !== 'complete' || now - window[IDLE].since < 500) (met = false), missing_.push('the network idle')
    }
    return answer({ met, waiting: missing_.join(', ') })
  }
  if (op === 'console') {
    const entries = (window[Symbol.for('orbit.agent.console')] || []).slice(-100)
    return answer({ text: entries.map((e) => `[${e.level}] ${scrub(e.text)}`).join('\n') || '(no console messages since the page loaded)' })
  }
  if (op === 'performance') {
    const nav = performance.getEntriesByType('navigation')[0]
    const resources = performance.getEntriesByType('resource')
    const ms = (v) => Math.round(v || 0)
    const timing = nav
      ? { status: nav.responseStatus || 0, ttfb_ms: ms(nav.responseStart - nav.requestStart), dom_content_loaded_ms: ms(nav.domContentLoadedEventEnd), load_ms: ms(nav.loadEventEnd), transfer_bytes: nav.transferSize || 0 }
      : {}
    const slowest = resources.slice().sort((a, b) => b.duration - a.duration).slice(0, 5).map((r) => `${ms(r.duration)} ms ${r.initiatorType} ${r.name.slice(0, 150)}`)
    return answer({ text: JSON.stringify(Object.assign(timing, { resources: resources.length, slowest }), null, 1) })
  }
  if (op === 'dialog') {
    window[Symbol.for('orbit.agent.armed')] = { accept: Boolean(args.accept), text: args.text == null ? null : String(args.text) }
    return answer({})
  }
  if (op === 'click_at') {
    const target = document.elementFromPoint(args.x, args.y)
    if (!target) return answer({ error: 'Nothing is at that point of the page.' })
    for (const type of ['pointerdown', 'mousedown', 'pointerup', 'mouseup']) fire(target, type, { clientX: args.x, clientY: args.y })
    target.click()
    return answer({ x: args.x, y: args.y, target: `${role(target)} ${JSON.stringify(clip(labelOf(target), 60))}` })
  }
  // keys go to the focused element: never into a password or payment field (only Tab and Escape leave it)
  if (op === 'focused' || op === 'press') {
    const target = document.activeElement || document.body
    const kind = secret(target)
    if (kind && !['Tab', 'Escape'].includes(args.key)) return answer({ secret: kind })
    if (op === 'focused') return answer({})
    const init = { key: args.key, code: args.key.length === 1 ? 'Key' + args.key.toUpperCase() : args.key, ctrlKey: !!args.ctrl, shiftKey: !!args.shift, altKey: !!args.alt, metaKey: !!args.meta }
    const go = fire(target, 'keydown', init, KeyboardEvent)
    if (go && args.key === 'Enter' && target.form && !args.ctrl) target.form.requestSubmit ? target.form.requestSubmit() : target.form.submit()
    if (go && args.key === 'Tab') {
      const all = Array.from(document.querySelectorAll(INTERACTIVE)).filter(visible)
      const next = all[(all.indexOf(target) + (args.shift ? -1 : 1) + all.length) % all.length]
      if (next) next.focus()
    }
    fire(target, 'keyup', init, KeyboardEvent)
    return answer({})
  }
  if (op === 'scroll') {
    scrollBy({ top: (args.direction === 'up' ? -0.8 : 0.8) * innerHeight, behavior: 'instant' })
    return answer({})
  }
  const el = find(args.ref)
  if (!el) return missing()
  // a click on a file field opens the computer's file picker, which the agent cannot use
  if (['locate', 'click', 'dblclick'].includes(op) && el.tagName === 'INPUT' && el.type === 'file') {
    return answer({ error: 'That is a file field: use browser_upload (the driver chooses the file or allows a Drive file).' })
  }
  if (op === 'hover') {
    const at = center(el)
    mark(el)
    for (const type of ['pointerover', 'pointerenter', 'mouseover', 'mouseenter', 'pointermove', 'mousemove']) fire(el, type, { clientX: at.x, clientY: at.y })
    return answer({ x: at.x, y: at.y })
  }
  if (op === 'dblclick') {
    const at = center(el)
    mark(el)
    el.click()
    el.click()
    fire(el, 'dblclick', { clientX: at.x, clientY: at.y, detail: 2 })
    return answer({ x: at.x, y: at.y })
  }
  if (op === 'drag') {
    const to = find(args.to)
    if (!to) return missing()
    const a = center(el)
    const b = (() => {
      const r = to.getBoundingClientRect()
      return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + r.height / 2) }
    })()
    mark(el)
    mark(to)
    // pointer events (sortable lists) and HTML drag and drop, both
    fire(el, 'pointerdown', { clientX: a.x, clientY: a.y })
    fire(el, 'mousedown', { clientX: a.x, clientY: a.y })
    const data = typeof DataTransfer === 'function' ? new DataTransfer() : null
    const dnd = (target, type, at) => fire(target, type, { clientX: at.x, clientY: at.y, dataTransfer: data }, typeof DragEvent === 'function' ? DragEvent : MouseEvent)
    dnd(el, 'dragstart', a)
    for (const type of ['pointermove', 'mousemove']) fire(to, type, { clientX: b.x, clientY: b.y })
    dnd(to, 'dragenter', b)
    dnd(to, 'dragover', b)
    dnd(to, 'drop', b)
    dnd(el, 'dragend', b)
    fire(to, 'pointerup', { clientX: b.x, clientY: b.y })
    fire(to, 'mouseup', { clientX: b.x, clientY: b.y })
    return answer({ x: b.x, y: b.y, from: a })
  }
  if (op === 'inspect') {
    const r = el.getBoundingClientRect()
    const style = getComputedStyle(el)
    const at = { x: r.left + r.width / 2, y: r.top + r.height / 2 }
    const top = document.elementFromPoint(at.x, at.y)
    const copy = el.cloneNode(true)
    for (const field of [copy, ...copy.querySelectorAll('input, textarea')]) {
      if (field.matches && field.matches('input, textarea') && secret(field)) field.removeAttribute('value')
    }
    const html = copy.outerHTML
    return answer({ text: JSON.stringify({
      ref: args.ref, role: role(el), name: clip(labelOf(el), MAX_NAME),
      box: { x: Math.round(r.left), y: Math.round(r.top), width: Math.round(r.width), height: Math.round(r.height) },
      visible: visible(el), display: style.display, visibility: style.visibility, opacity: style.opacity, pointer_events: style.pointerEvents,
      disabled: Boolean(el.disabled), in_viewport: r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth,
      clickable: Boolean(top && (top === el || el.contains(top))), covered_by: top && top !== el && !el.contains(top) ? `${role(top)} ${clip(labelOf(top), 40)}` : null,
      html: scrub(html.length > 4000 ? html.slice(0, 4000) + '…' : html),
    }, null, 1) })
  }
  if (op === 'mark_upload') {
    if (el.tagName !== 'INPUT' || el.type !== 'file') return answer({ error: 'That ref is not a file field (<input type=file>).' })
    const token = Math.random().toString(36).slice(2)
    el.setAttribute('data-orbit-upload', token)
    mark(el)
    return answer({ token, site: location.hostname.replace(/^www\./, ''), accept: el.accept || '', multiple: el.multiple })
  }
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
