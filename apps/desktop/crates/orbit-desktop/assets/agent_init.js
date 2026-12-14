// Runs before the page's own scripts in the agent's tab only (src/panel.rs, 0.1.18). It answers the page's dialogs so
// they never block the agent, and keeps them and the console for the agent to read (assets/agent.js drains them):
// - alert: accepted; confirm and prompt: dismissed, unless the agent armed an answer for the next one with
//   browser_dialog; a prompt that asks for a password, a code or card details is never answered by the agent.
// - console messages, uncaught errors and rejected promises: the last 200.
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
  window.addEventListener('error', (event) => keep('error', [`${event.message} (${event.filename}:${event.lineno})`]))
  window.addEventListener('unhandledrejection', (event) => keep('error', ['Unhandled promise rejection:', event.reason]))
})()
