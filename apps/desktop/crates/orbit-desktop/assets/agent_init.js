// Runs before the page's own scripts in the agent's tab only (src/panel.rs, 0.1.18). It answers the page's dialogs so
// they never block the agent, and keeps them and the console for the agent to read (assets/agent.js drains them):
// - alert: accepted; confirm and prompt: dismissed, unless the agent armed an answer for the next one with
//   browser_dialog; a prompt that asks for a password, a code or card details is never answered by the agent.
// - console messages, uncaught errors and rejected promises: the last 200.
// - the page's fetch and XMLHttpRequest calls (0.1.20): address, method, status, type, timing, size, and the body of a
//   JSON or text answer (256 KB each, 4 MB in all, the last 100). No request or response headers are kept (no
//   Authorization, Cookie or Set-Cookie). The app gives them to the agent only on sites the driver lets it read
//   ("Let agents read this site's data responses"), redacted (assets/agent.js).
;(() => {
  const DIALOGS = Symbol.for('orbit.agent.dialogs')
  const ARMED = Symbol.for('orbit.agent.armed')
  const CONSOLE = Symbol.for('orbit.agent.console')
  if (window[DIALOGS]) return
  const hidden = (value) => Object.defineProperty(window, value[0], { value: value[1], configurable: true })
  hidden([DIALOGS, []])
  hidden([CONSOLE, []])
  const text = (value) => String(value == null ? '' : value).slice(0, 500)
  const record = (type, message, answer) => {
    const list = window[DIALOGS]
    list.push({ type, message: text(message), answer })
    if (list.length > 20) list.shift()
  }
  const take = () => {
    const armed = window[ARMED]
    window[ARMED] = null
    return armed
  }
  const sensitive = (message) => /pass(word|code|phrase)?|\bpin\b|one-?time|\botp\b|verification code|security code|card|cvv|cvc|iban|ssn|social security|secret/i.test(String(message))
  window.alert = function (message) {
    take()
    record('alert', message, 'accepted')
  }
  window.confirm = function (message) {
    const armed = take()
    const ok = Boolean(armed && armed.accept)
    record('confirm', message, ok ? 'accepted' : 'dismissed')
    return ok
  }
  window.prompt = function (message, value) {
    const armed = take()
    if (armed && armed.accept && sensitive(message)) {
      record('prompt', message, 'refused: it asks for a password, a code or card details, which the driver types')
      return null
    }
    const answer = armed && armed.accept ? (armed.text != null ? armed.text : value == null ? '' : String(value)) : null
    record('prompt', message, answer == null ? 'dismissed' : 'answered')
    return answer
  }
  const keep = (level, parts) => {
    const list = window[CONSOLE]
    list.push({ level, text: parts.map((part) => {
      try {
        return typeof part === 'string' ? part : part instanceof Error ? `${part.name}: ${part.message}` : JSON.stringify(part)
      } catch {
        return String(part)
      }
    }).join(' ').slice(0, 1000), at: Date.now() })
    if (list.length > 200) list.shift()
  }
  for (const level of ['log', 'info', 'warn', 'error', 'debug']) {
    const original = console[level]
    console[level] = function (...parts) {
      keep(level, parts)
      return original.apply(this, parts)
    }
  }
  const NET = Symbol.for('orbit.agent.network')
  hidden([NET, { next: 1, list: [] }])
  const MAX_BODY = 256 * 1024
  const textual = (type) => /json|text|xml|javascript|csv|graphql/i.test(type || '')
  const add = (entry) => {
    const net = window[NET]
    entry.id = net.next++
    net.list.push(entry)
    if (net.list.length > 100) net.list.shift()
    // bodies: 4 MB in all, the oldest go first
    let total = 0
    for (let i = net.list.length - 1; i >= 0; i--) {
      total += (net.list[i].body || '').length
      if (total > 4 * 1024 * 1024) net.list[i].body = null
    }
    return entry
  }
  const nativeFetch = window.fetch
  if (nativeFetch) {
    window.fetch = function (input, init) {
      const url = String(input && input.url ? input.url : input)
      const method = String((init && init.method) || (input && input.method) || 'GET').toUpperCase()
      const entry = add({ type: 'fetch', url: url.slice(0, 2000), method, status: 0, started: Date.now(), ms: null, size: null, content_type: '', body: null })
      const promise = nativeFetch.apply(this, arguments)
      promise.then((response) => {
        entry.status = response.status
        entry.ms = Date.now() - entry.started
        entry.url = String(response.url || entry.url).slice(0, 2000)
        entry.content_type = (response.headers.get('content-type') || '').slice(0, 100)
        if (textual(entry.content_type)) {
          response.clone().text().then((text) => {
            entry.size = text.length
            entry.body = text.slice(0, MAX_BODY)
          }, () => {})
        }
      }, (error) => {
        entry.ms = Date.now() - entry.started
        entry.error = String(error && error.message ? error.message : error).slice(0, 200)
      })
      return promise
    }
  }
  const XHR = window.XMLHttpRequest
  if (XHR) {
    const open = XHR.prototype.open
    const send = XHR.prototype.send
    XHR.prototype.open = function (method, url) {
      this[NET] = { type: 'xhr', url: String(url).slice(0, 2000), method: String(method || 'GET').toUpperCase() }
      return open.apply(this, arguments)
    }
    XHR.prototype.send = function () {
      const info = this[NET]
      if (info) {
        const entry = add(Object.assign(info, { status: 0, started: Date.now(), ms: null, size: null, content_type: '', body: null }))
        this.addEventListener('loadend', () => {
          entry.status = this.status
          entry.ms = Date.now() - entry.started
          entry.url = String(this.responseURL || entry.url).slice(0, 2000)
          entry.content_type = (this.getResponseHeader('content-type') || '').slice(0, 100)
          if (textual(entry.content_type) && (this.responseType === '' || this.responseType === 'text')) {
            entry.size = this.responseText.length
            entry.body = this.responseText.slice(0, MAX_BODY)
          } else if (textual(entry.content_type) && this.responseType === 'json' && this.response != null) {
            try {
              const text = JSON.stringify(this.response)
              entry.size = text.length
              entry.body = text.slice(0, MAX_BODY)
            } catch {}
          }
        })
      }
      return send.apply(this, arguments)
    }
  }
  window.addEventListener('error', (event) => keep('error', [`${event.message} (${event.filename}:${event.lineno})`]))
  window.addEventListener('unhandledrejection', (event) => keep('error', ['Unhandled promise rejection:', event.reason]))
})()
