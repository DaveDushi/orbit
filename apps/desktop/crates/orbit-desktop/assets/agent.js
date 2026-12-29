// The agent's hands in its tab of the Orbit browser (src/agent_run.rs runs it with `(…)(op, args)` and reads the JSON
// it returns). It reads the page as an outline with refs (like Vercel's agent-browser and Playwright's AI snapshot),
// finds an element by ref, marks it, and, where the app has no trusted input (Linux), clicks and types itself. On
// Windows the app clicks and types with the DevTools protocol at the point this script returns. Refs live in a map on
// the page's window under a symbol and end with the next snapshot or page.
(function (op, args) {
  const REFS = Symbol.for('orbit.agent.refs')
  const MAX_LINES = 400
  const MAX_NAME = 100
  // the outline's size at most (about 5,000 tokens), a text line's, and the items of one list it shows
  const MAX_CHARS = 20000
  const MAX_TEXT = 160
  const LIST_KEEP = 20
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
  // File fields: sites often hide the real <input type=file> (display:none, opacity:0, 0×0, off-screen …) and show
  // their own button, a label or a plain clickable text ("Upload New Images"). The outline lists the hidden fields
  // too, and browser_upload finds the field behind such a button.
  const isFile = (el) => Boolean(el && el.tagName === 'INPUT' && String(el.type).toLowerCase() === 'file')
  const hiddenWhy = (el) => {
    const view = el.ownerDocument.defaultView || window
    if (el.hidden) return 'hidden attribute'
    const style = view.getComputedStyle(el)
    if (style.display === 'none') return 'display:none'
    if (style.visibility === 'hidden') return 'visibility:hidden'
    if (Number(style.opacity) === 0) return 'opacity:0'
    const r = el.getBoundingClientRect()
    if (r.width < 1 || r.height < 1) return el.getClientRects().length ? '0×0' : 'inside a hidden part'
    if (r.width <= 2 && r.height <= 2) return 'tiny'
    if (r.right + view.scrollX <= 0 || r.bottom + view.scrollY <= 0 || r.left + view.scrollX >= Math.max(view.document.documentElement.scrollWidth, view.innerWidth)) return 'off-screen'
    return ''
  }
  // every file field of the page: also in open shadow roots and same-origin frames
  const fileInputs = () => {
    const found = []
    const walk = (root, depth) => {
      if (depth > 4 || found.length >= 30) return
      for (const el of root.querySelectorAll('input[type=file]')) found.push(el)
      for (const el of root.querySelectorAll('*')) {
        if (el.shadowRoot) walk(el.shadowRoot, depth + 1)
        if (el.tagName === 'IFRAME' || el.tagName === 'FRAME') {
          let doc = null
          try {
            doc = el.contentDocument
          } catch {}
          if (doc) walk(doc, depth + 1)
        }
      }
    }
    walk(document, 0)
    return found.slice(0, 30)
  }
  const parentOf = (el) => el.parentElement || (el.getRootNode && el.getRootNode().host) || null
  // the file field behind an element: itself, its label's field, a field inside it or near it (an ancestor with one
  // field), or the page's only field
  const uploadField = (el) => {
    if (isFile(el)) return el
    if (el.tagName === 'LABEL' && isFile(el.control)) return el.control
    const label = el.closest('label')
    if (label && isFile(label.control)) return label.control
    const inside = el.querySelector('input[type=file]') || (el.shadowRoot && el.shadowRoot.querySelector('input[type=file]'))
    if (inside) return inside
    for (let up = parentOf(el), i = 0; up && up.querySelectorAll && i < 3; up = parentOf(up), i++) {
      const near = up.querySelectorAll('input[type=file]')
      if (near.length === 1) return near[0]
      if (near.length > 1) break
    }
    const all = fileInputs()
    return all.length === 1 ? all[0] : null
  }
  // the text a person sees for a file field: its label, else the nearest short text around it (the site's button)
  const fieldTrigger = (input) => {
    const label = input.labels && input.labels[0]
    if (label && clip(label.innerText, MAX_NAME)) return label
    for (let up = parentOf(input), i = 0; up && i < 4 && up !== up.ownerDocument.body; up = parentOf(up), i++) {
      // not a box of several file fields: its text is not this field's button
      if (up.querySelectorAll('input[type=file]').length > 1) return null
      const text = clip(up.innerText, 81)
      if (text) return text.length <= 80 ? up : null
    }
    return null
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
  // OAuth client secrets a console shows (Google's GOCSPX-…): never in anything an agent reads or sees; only the
  // oauth_client op reads them, for Orbit (Orbit hides them in every text again).
  const APP_SECRETS = [/GOCSPX-[A-Za-z0-9_-]{20,48}/g]
  const appSecret = (text) => APP_SECRETS.some((shape) => new RegExp(shape.source).test(String(text || '')))
  // The values of password and payment fields now on the page: never in anything an agent reads.
  const scrub = (text) => {
    let out = String(text)
    for (const field of document.querySelectorAll('input, textarea')) {
      if (secret(field) && field.value && field.value.length >= 4) out = out.split(field.value).join('••••')
    }
    for (const shape of APP_SECRETS) out = out.replace(shape, '[client secret hidden]')
    return out
  }
  const fire = (target, type, init, Kind = MouseEvent) => target.dispatchEvent(new Kind(type, Object.assign({ bubbles: true, cancelable: true, view: window }, init)))
  const missing = () => answer({ error: 'That ref is not on the page any more: take a new snapshot.' })

  // Tables (browser_extract_table): <table> and ARIA grids, their header and body rows and cells.
  const TABLES = 'table,[role=table],[role=grid],[role=treegrid]'
  const outerTable = (el) => {
    let top = el
    for (let up = el.parentElement && el.parentElement.closest(TABLES); up; up = up.parentElement && up.parentElement.closest(TABLES)) top = up
    return top
  }
  const tableName = (t) => {
    const caption = t.tagName === 'TABLE' && t.caption ? t.caption.innerText : ''
    return clip(caption || t.getAttribute('aria-label') || (t.getAttribute('aria-labelledby') && labelOf(t)) || '', MAX_NAME)
  }
  const allRows = (t) => (t.tagName === 'TABLE' ? Array.from(t.rows) : Array.from(t.querySelectorAll('[role=row]'))).filter((row) => row.closest(TABLES) === t)
  const cellsOf = (row) => (row.tagName === 'TR' ? Array.from(row.cells) : Array.from(row.querySelectorAll('[role=cell],[role=gridcell],[role=columnheader],[role=rowheader]')))
  const isHeader = (row) => {
    const cells = cellsOf(row)
    return cells.length > 0 && ((row.parentElement && row.parentElement.tagName === 'THEAD') || cells.every((c) => c.tagName === 'TH' && !(c.getAttribute('scope') === 'row') || c.getAttribute('role') === 'columnheader'))
  }
  const headerCells = (t) => {
    const heads = allRows(t).filter(isHeader)
    return heads.length ? cellsOf(heads[heads.length - 1]) : []
  }
  const bodyRows = (t) => allRows(t).filter((row) => !isHeader(row))
  const cellText = (cell) => clip(scrub(cell.innerText || cell.textContent || ''), 500)
  // "$1,234.50", "(12.30)", "€1.234,50", "-4%", "1.2K", "12,5 zł" → a number, its currency, percent; else null
  const CURRENCIES = [['US$', 'USD'], ['C$', 'CAD'], ['A$', 'AUD'], ['R$', 'BRL'], ['$', 'USD'], ['€', 'EUR'], ['£', 'GBP'], ['¥', 'JPY'], ['₪', 'ILS'], ['₹', 'INR'], ['zł', 'PLN']]
  const number = (raw) => {
    let t = String(raw).replace(/[\u00a0\u202f]/g, ' ').trim()
    if (!t || t.length > 40) return null
    let negative = false
    let currency = null
    if (/^\(.*\)$/.test(t)) (negative = true), (t = t.slice(1, -1).trim())
    const code = /\b(USD|EUR|GBP|ILS|CAD|AUD|JPY|INR|BRL|PLN|MXN|CHF|SEK)\b/i.exec(t)
    if (code) (currency = code[1].toUpperCase()), (t = t.replace(code[0], '').trim())
    if (/^[-−–]/.test(t)) (negative = !negative), (t = t.slice(1).trim())
    for (const [symbol, iso] of CURRENCIES) {
      if (t.includes(symbol)) {
        currency = currency || iso
        t = t.split(symbol).join('').trim()
        break
      }
    }
    if (/^[-−–]/.test(t)) (negative = !negative), (t = t.slice(1).trim())
    if (/[-−]$/.test(t)) (negative = !negative), (t = t.slice(0, -1).trim())
    let percent = false
    if (t.endsWith('%')) (percent = true), (t = t.slice(0, -1).trim())
    let scale = 1
    const suffix = /^(.*\d)\s*([KMB])$/i.exec(t)
    if (suffix) (scale = { k: 1e3, m: 1e6, b: 1e9 }[suffix[2].toLowerCase()]), (t = suffix[1])
    if (!/^(\d[\d.,' ]*|\.\d+)$/.test(t)) return null
    t = t.replace(/[' ]/g, '')
    const comma = t.lastIndexOf(',')
    const dot = t.lastIndexOf('.')
    let decimal = '.'
    if (comma > -1 && dot > -1) decimal = comma > dot ? ',' : '.'
    else if (comma > -1) decimal = (t.match(/,/g) || []).length === 1 && /,\d{1,2}$/.test(t) ? ',' : 'none'
    t = decimal === ',' ? t.replace(/\./g, '').replace(',', '.') : t.replace(/,/g, '')
    if ((t.match(/\./g) || []).length > 1) {
      if (decimal !== '.' || !/^\d{1,3}(\.\d{3})+$/.test(t)) return null
      t = t.replace(/\./g, '')
    }
    const value = Number(t)
    if (!Number.isFinite(value)) return null
    return { value: Math.round((negative ? -1 : 1) * value * scale * 1e6) / 1e6, currency, percent }
  }
  // the page's next-page control: rel=next, or a link or button named Next, ›, », > (not disabled)
  const nextControl = () => {
    for (const el of document.querySelectorAll('a[rel=next], a[href], button, [role=button], [role=link]')) {
      const label = clip(el.getAttribute('aria-label') || el.getAttribute('title') || el.innerText || '', 40)
      const named = el.matches('a[rel=next]') || /^(next|next page|›|»|>|→|older|load more|show more)$/i.test(label) || /\bnext page\b|go to next/i.test(label)
      const off = el.disabled || el.getAttribute('aria-disabled') === 'true' || /\bdisabled\b/.test(String(el.className))
      if (named && !off && visible(el)) return el
    }
    return null
  }
  const pageInfo = () => {
    const text = document.body ? document.body.innerText : ''
    const range = /(\d[\d,.]*)\s*[-–]\s*(\d[\d,.]*)\s+(?:of|von|de|sur)\s+(\d[\d,.]*)/i.exec(text) || /page\s+(\d+)\s+of\s+(\d+)/i.exec(text)
    return range ? range[0] : ''
  }
  // the element that scrolls the table's rows (a virtual list renders only what is in view)
  const scroller = (t) => {
    for (let el = t; el && el !== document.body; el = el.parentElement) {
      const style = getComputedStyle(el)
      if (/(auto|scroll)/.test(style.overflowY) && el.scrollHeight > el.clientHeight + 4) return el
    }
    return document.scrollingElement || document.documentElement
  }
  if (op === 'table') {
    const STATE = Symbol.for('orbit.agent.table')
    let state = window[STATE]
    // after a Next that loaded a new page: the rows read so far come back from the app
    if (!state && args.carry) state = window[STATE] = Object.assign({}, args.carry, { seen: new Set(args.carry.seen) })
    if (args.reset || !state) {
      const list = Array.from(document.querySelectorAll(TABLES)).filter((t) => outerTable(t) === t)
      let index = args.index != null ? Number(args.index) : -1
      if (args.ref) {
        // the table's ref, or the ref of anything in it
        const el = find(args.ref)
        const inside = el && el.closest(TABLES)
        index = inside ? list.indexOf(outerTable(inside)) : -2
        if (index < 0) return answer({ error: 'That ref is not a table: take a snapshot, tables are listed as `table … [ref=eN]`.' })
      }
      if (index < 0) {
        // no ref: the table with the most rows
        index = list.reduce((best, t, i) => (bodyRows(t).length > (best < 0 ? -1 : bodyRows(list[best]).length) ? i : best), -1)
      }
      if (!list[index]) return answer({ error: list.length ? 'No such table: take a snapshot, tables have refs there.' : 'This page has no table (no <table> or ARIA grid). Use browser_extract or browser_snapshot.' })
      state = window[STATE] = { index, headers: null, rows: [], seen: new Set(), pages: 1, hidden: 0 }
    }
    const t = Array.from(document.querySelectorAll(TABLES)).filter((el) => outerTable(el) === el)[state.index]
    if (!t) return answer({ error: 'The table is gone from the page.' })
    if (args.expand) {
      // rows that open on a click (aria-expanded=false): open them all (at most 50), then read
      let opened = 0
      for (const toggle of t.querySelectorAll('[aria-expanded=false]')) {
        if (opened >= 50) break
        toggle.click()
        opened++
      }
      if (opened) return answer({ wait: true, opened })
    }
    if (args.turn) {
      const next = nextControl()
      if (!next) return answer({ next: false })
      mark(next)
      state.pages++
      const carry = Object.assign({}, state, { seen: Array.from(state.seen) })
      next.click()
      return answer({ next: true, carry })
    }
    if (!args.finish) {
      const heads = headerCells(t).map(cellText)
      if (heads.length && !state.headers) state.headers = heads
      let added = 0
      for (const row of bodyRows(t)) {
        const cells = cellsOf(row)
        if (!cells.length) continue
        const values = cells.map(cellText)
        const hidden = !visible(row)
        // a detail row (one wide cell after an expanded row) belongs to the row before it
        const width = state.headers ? state.headers.length : 0
        if (cells.length === 1 && width > 1 && state.rows.length) {
          const before = state.rows[state.rows.length - 1]
          if (!before.details) (before.details = values[0]), added++
          continue
        }
        const key = row.getAttribute('aria-rowindex') || values.join('\u0001')
        if (state.seen.has(key)) continue
        state.seen.add(key)
        state.rows.push({ values, hidden })
        if (hidden) state.hidden++
        added++
      }
      let more = false
      if (args.scroll) {
        const box = scroller(t)
        const before = box.scrollTop
        box.scrollTop = before + Math.max(200, box.clientHeight * 0.8)
        more = box.scrollTop > before
      }
      return answer({ added, total: state.rows.length, more, next: Boolean(nextControl()) })
    }
    // finish: columns (a number column has numbers in 80 % of its filled cells), rows, JSON or CSV
    const max = Math.max(1, Math.min(Number(args.max_rows) || 500, 5000))
    const width = Math.max(state.headers ? state.headers.length : 0, ...state.rows.map((r) => r.values.length), 0)
    const names = []
    for (let i = 0; i < width; i++) {
      let name = (state.headers && state.headers[i]) || `Column ${i + 1}`
      while (names.includes(name)) name += ' (2)'
      names.push(name)
    }
    const rows = state.rows.slice(0, max)
    const columns = names.map((name, i) => {
      const filled = rows.map((r) => r.values[i]).filter((v) => v)
      const parsed = filled.map(number).filter(Boolean)
      const id = /(^|\b)(id|#|no\.?|sku|asin|order|zip|phone|ean|upc|code)(\b|$)/i.test(name)
      const numeric = !id && filled.length > 0 && parsed.length >= filled.length * 0.8
      const currencies = new Set(parsed.map((p) => p.currency).filter(Boolean))
      const column = { name, type: numeric ? 'number' : 'text' }
      if (numeric && currencies.size === 1) column.currency = [...currencies][0]
      if (numeric && parsed.every((p) => p.percent)) column.percent = true
      return column
    })
    const next = nextControl()
    let nextRef = null
    if (next) {
      const map = refs()
      for (const [ref, el] of map) if (el === next) nextRef = ref
      if (!nextRef) {
        let n = 0
        for (const ref of map.keys()) n = Math.max(n, Number(ref.slice(1)) || 0)
        nextRef = 'e' + (n + 1)
        map.set(nextRef, next)
        window[REFS] = map
      }
    }
    const truncated = state.rows.length > rows.length
    let text
    if (args.csv) {
      const quote = (v) => (/[",\n]/.test(v) ? '"' + v.replace(/"/g, '""') + '"' : v)
      text = [names, ...rows.map((r) => names.map((_, i) => r.values[i] || ''))].map((line) => line.map(quote).join(',')).join('\n')
    } else {
      const out = rows.map((r) => {
        const row = {}
        columns.forEach((c, i) => {
          const raw = r.values[i] == null ? '' : r.values[i]
          const n = c.type === 'number' ? number(raw) : null
          row[c.name] = n ? n.value : raw
        })
        if (r.details) row._details = r.details
        if (r.hidden) row._hidden = true
        return row
      })
      // the summary first: a cut text still says how many rows and pages
      text = JSON.stringify({ row_count: rows.length, pages_read: state.pages, page_info: pageInfo() || null,
        next_page: nextRef ? { ref: nextRef, label: clip(next.getAttribute('aria-label') || next.innerText || 'Next', 40) } : null,
        truncated, columns, rows: out })
    }
    if (text.length > 55000) text = text.slice(0, 55000) + '\n… (cut at 55 000 characters: use max_rows or format csv)'
    delete window[STATE]
    return answer({ text, rows: rows.length })
  }
  // Network data and JavaScript results (0.1.20; only on sites the driver lets agents read): secrets redacted. A key or
  // query parameter is secret when one of its words is (accessToken, api_key, session-id, card_number …).
  const SECRET_WORDS = new Set(['token', 'secret', 'password', 'passwd', 'pwd', 'key', 'apikey', 'session', 'sessionid', 'auth', 'authorization', 'card', 'cardnumber', 'ssn', 'cvv', 'cvc', 'iban', 'cookie', 'otp', 'pin', 'jwt', 'bearer', 'credential', 'credentials', 'signature', 'sig'])
  const secretKey = (name) => String(name).replace(/([a-z0-9])([A-Z])/g, '$1 $2').toLowerCase().split(/[^a-z0-9]+/).some((word) => SECRET_WORDS.has(word))
  const redactValue = (value, depth = 0) => {
    if (depth > 30) return '…'
    if (Array.isArray(value)) return value.map((v) => redactValue(v, depth + 1))
    if (value && typeof value === 'object') {
      const out = {}
      for (const [k, v] of Object.entries(value)) out[k] = secretKey(k) ? '[redacted]' : redactValue(v, depth + 1)
      return out
    }
    return typeof value === 'string' ? redactText(value) : value
  }
  const redactText = (text) => scrub(String(text)).replace(/\bBearer\s+[\w.~+/-]+=*/gi, 'Bearer [redacted]').replace(/\beyJ[\w-]{8,}\.[\w-]{8,}\.[\w-]+/g, '[redacted jwt]')
  const redactUrl = (raw) => {
    try {
      const url = new URL(raw, location.href)
      for (const name of Array.from(url.searchParams.keys())) if (secretKey(name)) url.searchParams.set(name, 'redacted')
      url.username = ''
      url.password = ''
      return redactText(url.href)
    } catch {
      return redactText(raw)
    }
  }
  const redactBody = (body, type) => {
    if (/json/i.test(type || '') || /^\s*[[{]/.test(body)) {
      try {
        return JSON.stringify(redactValue(JSON.parse(body)), null, 1)
      } catch {}
    }
    return redactText(body)
  }
  const NET = Symbol.for('orbit.agent.network')
  if (op === 'requests') {
    const recorded = (window[NET] || { list: [] }).list
    const seen = new Set(recorded.map((r) => r.url))
    const filter = String(args.filter || '').toLowerCase()
    const rows = recorded.map((r) => ({ id: r.id, type: r.type, method: r.method, status: r.status, url: redactUrl(r.url), ms: r.ms, size: r.size, content_type: r.content_type, body: r.body != null, error: r.error }))
    // the page's other loads (scripts, images, styles): no id, no body
    for (const entry of performance.getEntriesByType('resource')) {
      if (seen.has(entry.name) || entry.initiatorType === 'fetch' || entry.initiatorType === 'xmlhttprequest') continue
      rows.push({ type: entry.initiatorType, method: 'GET', status: entry.responseStatus || null, url: redactUrl(entry.name), ms: Math.round(entry.duration), size: entry.transferSize || null })
    }
    const shown = rows.filter((r) => !filter || r.url.toLowerCase().includes(filter) || String(r.type).includes(filter)).slice(-Math.min(Number(args.limit) || 50, 200))
    return answer({ text: shown.length ? shown.map((r) => JSON.stringify(r)).join('\n') : 'No requests recorded yet (since the agent tab opened this page).' })
  }
  if (op === 'response') {
    const entry = ((window[NET] || { list: [] }).list).find((r) => r.id === Number(args.id))
    if (!entry) return answer({ error: 'No such request: browser_network_requests lists them (the last 100 of this page).' })
    if (entry.body == null) return answer({ error: entry.status ? `That answer has no text to read (${entry.content_type || 'no type'}).` : 'That request has no answer yet.' })
    const text = redactBody(entry.body, entry.content_type)
    const max = 50000
    return answer({ text: `${entry.method} ${redactUrl(entry.url)} → ${entry.status} ${entry.content_type}\n` + (text.length > max ? text.slice(0, max) + `\n… (cut at ${max} of ${text.length} characters)` : text) })
  }
  // browser_eval: may it run here? Not while a password field has a value (the driver typed or the browser filled it).
  if (op === 'eval_check') {
    const filled = Array.from(document.querySelectorAll('input, textarea')).some((field) => secret(field) && field.value)
    return answer({ filled })
  }
  if (op === 'eval_result') {
    const result = window[Symbol.for('orbit.agent.eval')]
    if (!result || !result.done) return answer({ done: false })
    delete window[Symbol.for('orbit.agent.eval')]
    if (result.error) return answer({ done: true, error: 'The code failed: ' + redactText(result.error).slice(0, 1000) })
    let text
    try {
      const value = result.value
      text = value === undefined ? 'undefined (use return to give a value)' : value instanceof Node ? clip(value.outerHTML || value.textContent, 4000) : JSON.stringify(redactValue(value), null, 1)
    } catch (error) {
      text = 'The value cannot be shown as JSON: ' + String(error)
    }
    text = redactText(String(text))
    return answer({ done: true, text: text.length > 50000 ? text.slice(0, 50000) + '\n… (cut at 50 000 characters)' : text })
  }
  if (op === 'info') return answer({})
  // browser_save_oauth_client: the new client a provider's console shows (its "client created" dialog, or the client's
  // page right after "Add secret"), by the shapes Orbit sends. Only on the provider's console; the answer goes to
  // Orbit (which checks the site and https again), never to the agent. In a dialog: only the dialog's client (the list behind it names other clients).
  if (op === 'oauth_client') {
    const hosts = Array.isArray(args.hosts) ? args.hosts.map((h) => String(h).toLowerCase()) : []
    const here = location.hostname.toLowerCase()
    if (!hosts.some((h) => here === h || here.endsWith('.' + h))) return answer({ error: `Orbit reads a new client only on ${hosts.join(', ')}: open the client there first.` })
    let idShape, secretShape
    try {
      idShape = new RegExp(String(args.client_id_pattern), 'g')
      secretShape = new RegExp(String(args.secret_pattern), 'g')
    } catch {
      return answer({ error: 'This app has no client recipe.' })
    }
    // every text and field value, with its element: the page, open shadow roots and same-origin frames
    const found = []
    const walk = (root, depth) => {
      if (depth > 4 || found.length > 5000) return
      const walker = (root.ownerDocument || root).createTreeWalker(root, NodeFilter.SHOW_TEXT)
      for (let node = walker.nextNode(); node; node = walker.nextNode()) if (node.parentElement && node.data.trim()) found.push([node.parentElement, node.data])
      for (const el of root.querySelectorAll('*')) {
        if ((el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') && el.value) found.push([el, el.value])
        // a copy button names the value only in its label (Google's client page after "Add client secret")
        for (const name of ['aria-label', 'title', 'data-clipboard-text']) {
          const value = el.getAttribute(name)
          if (value) found.push([el, value])
        }
        if (el.shadowRoot) walk(el.shadowRoot, depth + 1)
        if (el.tagName === 'IFRAME') {
          let doc = null
          try {
            doc = el.contentDocument
          } catch {}
          if (doc && doc.body) walk(doc.body, depth + 1)
        }
      }
    }
    walk(document.body || document.documentElement, 0)
    const matches = (shape, list) => {
      const all = new Map()
      for (const [el, text] of list) for (const m of String(text).matchAll(shape)) if (!all.has(m[0])) all.set(m[0], el)
      return all
    }
    const secrets = matches(secretShape, found)
    if (secrets.size === 0) return answer({ error: 'The page shows no whole client secret. A console shows it once, when the client (or a new secret) is made: if that dialog is closed, open the client, add a new secret, and try again while it shows.' })
    if (secrets.size > 1) return answer({ error: 'The page shows more than one client secret: close the others so only the new client shows.' })
    const [[secretValue, secretEl]] = secrets
    const box = (el) => {
      for (let up = el; up; up = up.parentElement || (up.getRootNode && up.getRootNode().host) || null) {
        if (up.matches && up.matches('[role=dialog],[role=alertdialog],dialog,mat-dialog-container,.cdk-overlay-pane')) return up
      }
      return null
    }
    const dialog = box(secretEl)
    const inside = (el) => {
      if (!dialog) return true
      for (let up = el; up; up = up.parentElement || (up.getRootNode && up.getRootNode().host) || null) if (up === dialog) return true
      return false
    }
    let ids = matches(idShape, found.filter(([el]) => inside(el)))
    // a side panel with only the secrets: the page's one client ID (a list of clients names more, and is refused)
    if (ids.size === 0 && dialog) ids = matches(idShape, found)
    if (ids.size !== 1) return answer({ error: ids.size ? 'The page shows more than one client ID next to the secret: open only the new client.' : 'The page shows no client ID next to the secret.' })
    const [[idValue]] = ids
    return answer({ client_id: idValue, client_secret: secretValue })
  }
  // Before a picture: password and payment fields show discs only, also a pre-filled one or one shown as text; after
  // it, they look as before. (Their values never go into a snapshot either.)
  const MASKED = Symbol.for('orbit.agent.masked')
  if (op === 'mask') {
    const masked = []
    // an OAuth client secret shown as text (a console's "client created" dialog): its element shows discs too
    const shown = new Set()
    const walker = document.createTreeWalker(document.body || document.documentElement, NodeFilter.SHOW_TEXT)
    for (let node = walker.nextNode(); node; node = walker.nextNode()) if (node.parentElement && appSecret(node.data)) shown.add(node.parentElement)
    for (const el of document.querySelectorAll('input, textarea')) if (appSecret(el.value)) shown.add(el)
    for (const el of shown) {
      masked.push([el, el.style.getPropertyValue('-webkit-text-security'), el.style.getPropertyPriority('-webkit-text-security')])
      el.style.setProperty('-webkit-text-security', 'disc', 'important')
    }
    for (const el of document.querySelectorAll('input, textarea')) {
      if (!secret(el) || shown.has(el)) continue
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
    // Refs stay with their element while it is on the page (0.1.29): a new snapshot keeps them, so the agent's refs
    // of an earlier outline still work and the sidecar can send only what changed. New elements get new numbers.
    const known = new Map()
    let n = 0
    for (const [ref, el] of refs()) {
      if (el.isConnected) known.set(el, ref)
      n = Math.max(n, Number(ref.slice(1)) || 0)
    }
    const map = new Map()
    const refOf = (el) => {
      const ref = known.get(el) || 'e' + ++n
      map.set(ref, el)
      return ref
    }
    const lines = []
    let chars = 0
    let cut = 0
    const push = (line) => {
      if (lines.length >= MAX_LINES || chars + line.length > MAX_CHARS) return void cut++
      lines.push(line)
      chars += line.length + 1
    }
    const seen = new Set()
    const links = new Set()
    // long lists: the first LIST_KEEP items, then one "N more" line (all: true lists everything)
    const lists = new Map()
    const listed = (el) => {
      const item = !args.all && el.closest('li,[role=listitem],[role=option],[role=menuitem],[role=row],[role=article]')
      if (!item || !item.parentElement) return true
      const box = item.parentElement
      let list = lists.get(box)
      if (!list) {
        const items = Array.from(box.children).filter((c) => c.tagName === item.tagName && c.getAttribute('role') === item.getAttribute('role'))
        list = { items, told: false }
        lists.set(box, list)
      }
      if (list.items.length <= LIST_KEEP + 3 || list.items.indexOf(item) < LIST_KEEP) return true
      if (!list.told) push(`- … ${list.items.length - LIST_KEEP} more items in this list (browser_snapshot with all: true lists them; browser_extract reads their text)`)
      list.told = true
      return false
    }
    const TEXT = 'p,dd,dt,figcaption,blockquote,[role=status],[role=note],li'
    const LANDMARKS = 'main,article,form,nav,[role=main],[role=search],[role=form],[role=navigation],[role=region][aria-label]'
    const width = Math.max(document.documentElement.scrollWidth, innerWidth)
    const focused = document.activeElement
    const OUTLINE = INTERACTIVE + ',h1,h2,h3,h4,h5,h6,img[alt]:not([alt=""]),[role=heading],[role=alert],[role=dialog],' + TABLES + ',' + TEXT + ',' + LANDMARKS
    // Clickable elements without a role (a <div>, <span> or <a> without href with an onclick or a pointer cursor, a
    // label of a file field): sites build buttons such as "Upload New Images" this way. Only the outermost one, with
    // a short text and no real control inside it (a hidden file field may be inside).
    const CLICKY = '[onclick],label,div,span,li,p,i,em,b,strong,img,td,dt,dd,a:not([href])'
    const INSIDE_CONTROL = 'a[href],button,summary,label,[onclick],[role=button],[role=link],[role=tab],[role=menuitem],[role=option]'
    // drag and drop zones of the common upload libraries (Dropzone.js, FilePond, Uppy, Fine Uploader) and of most sites
    const DROP_ZONE = /(^|[\s_-])(dropzone|drop-?zone|drop-?area|file-?drop|drag-?(and-?)?drop|dz-clickable|filepond--drop-label|uppy-DragDrop|qq-upload-drop-area)/i
    const dropZone = (el) => DROP_ZONE.test(typeof el.className === 'string' ? el.className : '') || DROP_ZONE.test(el.id || '')
    let probes = 0
    const clickable = (el) => {
      if (el.matches(INTERACTIVE) || probes++ > 6000) return false
      if (el.parentElement && el.parentElement.closest(INSIDE_CONTROL)) return false
      // a drop zone may have a long hint text and controls inside
      if (dropZone(el)) return true
      if (!el.hasAttribute('onclick') && !(el.tagName === 'LABEL' && isFile(el.control))) {
        if (el.tagName === 'LABEL' || getComputedStyle(el).cursor !== 'pointer') return false
        if (el.parentElement && getComputedStyle(el.parentElement).cursor === 'pointer') return false
      }
      const text = clip(el.innerText || el.getAttribute('aria-label') || el.getAttribute('title') || el.getAttribute('alt') || '', 81)
      if (!text || text.length > 80) return false
      for (const inner of el.querySelectorAll(INTERACTIVE)) if (!isFile(inner)) return false
      return true
    }
    for (const el of document.querySelectorAll(OUTLINE + ',' + CLICKY)) {
      const outlined = el.matches(OUTLINE)
      const click = (!outlined || el.matches(TEXT)) && !seen.has(el) && clickable(el)
      if (!outlined && !click) continue
      if (seen.has(el) || el.closest('[aria-hidden=true],[inert]') || !visible(el)) continue
      // a carousel's slides beside the page are not on it
      const box = el.getBoundingClientRect()
      if (box.right + scrollX < 0 || box.left + scrollX > width) continue
      seen.add(el)
      if (!listed(el)) continue
      if (click) {
        push(`- ${dropZone(el) ? 'drop-zone' : 'clickable'} ${JSON.stringify(clip(scrub(el.innerText || el.getAttribute('aria-label') || el.getAttribute('title') || el.getAttribute('alt') || ''), MAX_NAME))} [ref=${refOf(el)}]`)
        continue
      }
      // a table: browser_extract_table reads it (its rows are not listed here)
      if (el.matches(TABLES)) {
        if (outerTable(el) !== el) continue
        const heads = headerCells(el).map((c) => clip(c.innerText, 30)).filter(Boolean).slice(0, 6).join(', ')
        push(`- table ${JSON.stringify(clip(tableName(el) || heads, MAX_NAME))} rows=${bodyRows(el).length} [ref=${refOf(el)}]`)
        continue
      }
      if (el.closest(TABLES) && !el.matches(INTERACTIVE)) continue
      // a region the agent can read alone (browser_extract with its ref)
      if (el.matches(LANDMARKS) && !el.matches(INTERACTIVE)) {
        const tag = el.getAttribute('role') || el.tagName.toLowerCase()
        const name = clip(el.getAttribute('aria-label') || (el.getAttribute('aria-labelledby') && labelOf(el)) || '', 60)
        push(`- ${tag === 'navigation' ? 'nav' : tag}${name ? ' ' + JSON.stringify(name) : ''} [ref=${refOf(el)}]`)
        continue
      }
      // plain text near the controls: a paragraph, a list item's own text, a status line (not text inside a control
      // or inside a text block already listed)
      if (el.matches(TEXT) && !el.matches(INTERACTIVE)) {
        if (el.parentElement && el.parentElement.closest('p,dd,dt,figcaption,blockquote,[role=status],[role=note],a,button,label,summary')) continue
        if (el.tagName === 'LI' && el.querySelector(INTERACTIVE + ',p,ul,ol')) continue
        const text = clip(scrub(el.innerText || ''), MAX_TEXT)
        if (text) push(`- text ${JSON.stringify(text)}`)
        continue
      }
      const r = role(el)
      const name = clip(scrub(labelOf(el)), MAX_NAME)
      if (r === 'heading' || r === 'img' || r === 'alert' || r === 'dialog') {
        if (name) push(`- ${r} ${JSON.stringify(name)}`)
        continue
      }
      // the same link twice (a card's picture and its title): once
      if (el.tagName === 'A') {
        const key = el.href + '\u0001' + name
        if (links.has(key) || (!name && links.has(el.href))) continue
        links.add(key)
        links.add(el.href)
      }
      let line = `- ${r}${name ? ' ' + JSON.stringify(name) : ''} [ref=${refOf(el)}]`
      if ((el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') && !secret(el) && el.value && r !== 'button') line += ` value=${JSON.stringify(clip(scrub(el.value), 60))}`
      if (el.tagName === 'SELECT' && el.selectedOptions[0]) line += ` value=${JSON.stringify(clip(el.selectedOptions[0].text, 60))}`
      if (((r === 'checkbox' || r === 'radio') && el.checked) || el.getAttribute('aria-checked') === 'true') line += ' checked'
      if (el.getAttribute('aria-selected') === 'true') line += ' selected'
      if (el.getAttribute('aria-expanded')) line += el.getAttribute('aria-expanded') === 'true' ? ' expanded' : ' collapsed'
      if (el.getAttribute('aria-current') && el.getAttribute('aria-current') !== 'false') line += ' current'
      if (el.required || el.getAttribute('aria-required') === 'true') line += ' required'
      if (el.getAttribute('aria-invalid') === 'true') line += ' invalid'
      if (el.disabled || el.getAttribute('aria-disabled') === 'true') line += ' disabled'
      if (el === focused) line += ' focused'
      if (secret(el)) line += ` (${secret(el)} field: the driver types it)`
      if (isFile(el)) line += (el.accept ? ` accepts ${JSON.stringify(clip(el.accept, 60))}` : '') + (el.multiple ? ' multiple' : ' one file')
      push(line)
    }
    if (cut) lines.push(`- … ${cut} more not shown (scroll, then take a new snapshot; or browser_extract for text)`)
    // file fields the outline above does not show (hidden, in a frame or a shadow root): always listed, with the
    // page's button for them
    let fields = 0
    const shown = new Set(map.values())
    for (const input of fileInputs()) {
      if (shown.has(input)) continue
      if (input.disabled || fields++ >= 10) continue
      const trigger = fieldTrigger(input)
      let near = ''
      if (trigger) {
        for (const [ref, el] of map) if (!near && (el === trigger || (trigger.contains(el) && el !== input))) near = ref
        near = ` near ${JSON.stringify(clip(scrub(trigger.innerText), 60))}${near ? ` (ref=${near})` : ''}`
      }
      const where = input.ownerDocument !== document ? ' in a frame' : input.getRootNode() !== document ? ' in a shadow root' : ''
      const why = hiddenWhy(input)
      const name = clip(labelOf(input), MAX_NAME)
      lines.push(`- file-field${name ? ' ' + JSON.stringify(name) : ''} [ref=${refOf(input)}]${why ? ` hidden (${why})` : ''}${where}` +
        (input.accept ? ` accepts ${JSON.stringify(clip(input.accept, 60))}` : '') + (input.multiple ? ' multiple' : ' one file') + near)
    }
    if (fields) lines.push('- (browser_upload takes a file-field ref, also a hidden one, or the ref of the page\'s upload button)')
    window[REFS] = map
    return answer({ text: lines.join('\n') || '(nothing to use on this page)' })
  }
  // the page's text, or one region's (a ref of the snapshot: a form, the main part, a list, a table)
  if (op === 'extract') {
    const root = args.ref ? find(args.ref) : document.body
    if (args.ref && !root) return missing()
    return answer({ text: scrub(((root && root.innerText) || '').slice(0, 50000)) })
  }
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
  // a routine's unattended click (0.1.21): links, tabs and page controls only; anything else asks the driver
  if (args.readonly && (op === 'locate' || op === 'click')) {
    const target = el.closest('a[href], [role=tab], [role=link], summary, [aria-expanded], button, [role=button], input') || el
    const label = clip(target.getAttribute('aria-label') || target.getAttribute('title') || target.innerText || target.value || '', 40)
    const control = target.matches('a[href]')
      ? !/^\s*javascript:/i.test(target.getAttribute('href'))
      : target.matches('[role=tab], [role=link], summary, [aria-expanded]') ||
        (/^(next|previous|prev|next page|previous page|first|last|›|‹|»|«|>|<|→|←|\d{1,4}|load more|show more|more)$/i.test(label) && !(target.form && target.type === 'submit'))
    if (!control) return answer({ blocked: 'A button or field that may change something: the routine\'s browser access covers links, tabs and page controls.' })
  }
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
  // the file field of ref (itself, or the field behind the page's upload button): marked for the app, and kept for the
  // cloud browser's host (also a field in a frame or a shadow root)
  if (op === 'mark_upload') {
    const field = uploadField(el)
    if (!field) return answer({ error: 'That ref is not a file field (<input type=file>), and no file field is near it.' })
    const token = Math.random().toString(36).slice(2)
    field.setAttribute('data-orbit-upload', token)
    window[Symbol.for('orbit.agent.upload')] = field
    const hidden = hiddenWhy(field)
    if (!hidden && field.ownerDocument === document) mark(field)
    return answer({ token, site: location.hostname.replace(/^www\./, ''), accept: field.accept || '', multiple: field.multiple, trigger: field !== el, hidden })
  }
  // a drop zone without a file field (Dropzone.js, FilePond, Uppy …): the files the host put into a holder field drop
  // on ref as a page drag and drop would (dragenter, dragover, drop with the files). Not a drop zone when no handler
  // takes the dragover.
  if (op === 'drop') {
    const holder = window[Symbol.for('orbit.agent.drop')]
    delete window[Symbol.for('orbit.agent.drop')]
    if (!holder || !holder.files || !holder.files.length) return answer({ error: 'The files did not reach the page.' })
    const data = new DataTransfer()
    for (const file of holder.files) data.items.add(file)
    const at = center(el)
    const hit = document.elementFromPoint(at.x, at.y)
    const target = hit && el.contains(hit) ? hit : el
    const drag = (type) => {
      const event = new DragEvent(type, { bubbles: true, cancelable: true, composed: true, view: window, clientX: at.x, clientY: at.y, dataTransfer: data })
      target.dispatchEvent(event)
      return event.defaultPrevented
    }
    drag('dragenter')
    if (!drag('dragover')) {
      drag('dragleave')
      return answer({ error: 'not a drop zone' })
    }
    mark(el)
    drag('drop')
    return answer({ x: at.x, y: at.y, dropped: data.files.length })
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
