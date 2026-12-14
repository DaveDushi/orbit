//! An Orbit agent uses the person's Orbit browser (0.1.13; the runner is `agent_run.rs`, the design
//! `/root/ops/desktop-browser/agent-control-design.md`, the server side `server/internal/agent/browser.go`).
//!
//! The server sends a command to the person's own live socket; the Orbit page hands it to the app (`bridge.js`, Orbit's
//! own pages only). This file holds the rules, all with tests: which commands the app takes (a fixed list, checked
//! arguments, no JavaScript and no DevTools call from outside), which sites an agent may open without a question, the
//! person's consent for each run, and the result the page posts back.

use std::collections::{HashMap, HashSet};
use std::time::{Duration, Instant};

use serde::Deserialize;
use serde_json::{Value, json};

const AGENT_JS: &str = include_str!("../assets/agent.js");
const MAX_TEXT: usize = 2_000;
const MAX_URL: usize = 2_048;
/// A run's consent ends after this long without a command (the server has no "run ended" signal for the app).
pub const RUN_IDLE: Duration = Duration::from_secs(15 * 60);

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Tool {
    Open(String),
    Navigate(String),
    Snapshot,
    Click(String),
    Type { target: String, text: String, submit: bool },
    Select { target: String, value: String },
    Scroll { up: bool },
    Screenshot,
    Extract,
    Back,
    Close,
}

impl Tool {
    /// The address a step opens, if it opens one.
    pub fn url(&self) -> Option<&str> {
        match self {
            Tool::Open(url) | Tool::Navigate(url) => Some(url),
            _ => None,
        }
    }
}

/// A command of the server for this app.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Command {
    pub id: String,
    pub tool: Tool,
    /// The run: its conversation and thread. Consent is per run.
    pub run: String,
    pub agent: String,
    /// The step in plain words ("Opening example.com").
    pub label: String,
    pub allow: Vec<String>,
    pub deny: Vec<String>,
}

#[derive(Deserialize)]
struct Wire {
    id: String,
    tool: String,
    #[serde(default)]
    args: serde_json::Map<String, Value>,
    #[serde(default)]
    run: String,
    #[serde(default)]
    agent: String,
    #[serde(default)]
    label: String,
    #[serde(default)]
    allow: Vec<String>,
    #[serde(default)]
    deny: Vec<String>,
}

/// A command from the bridge; `None` for anything else (the app checks again what the server checked).
pub fn parse(text: &str) -> Option<Command> {
    let wire: Wire = serde_json::from_str(text).ok()?;
    if wire.id.is_empty() || wire.id.len() > 64 || !wire.id.chars().all(|c| c.is_ascii_alphanumeric()) {
        return None;
    }
    let text_arg = |name: &str, max: usize| wire.args.get(name).and_then(Value::as_str).filter(|s| s.chars().count() <= max).map(str::to_owned);
    let target = || text_arg("ref", 8).filter(|r| r.len() > 1 && r.starts_with('e') && r[1..].chars().all(|c| c.is_ascii_digit()));
    let web = || text_arg("url", MAX_URL).filter(|u| site(u).is_some() && (u.starts_with("https://") || u.starts_with("http://")));
    let tool = match wire.tool.as_str() {
        "browser_open" => Tool::Open(web()?),
        "browser_navigate" => Tool::Navigate(web()?),
        "browser_snapshot" => Tool::Snapshot,
        "browser_click" => Tool::Click(target()?),
        "browser_type" => Tool::Type { target: target()?, text: text_arg("text", MAX_TEXT)?, submit: wire.args.get("submit").and_then(Value::as_bool).unwrap_or(false) },
        "browser_select" => Tool::Select { target: target()?, value: text_arg("value", 500)? },
        "browser_scroll" => Tool::Scroll { up: text_arg("direction", 4)? == "up" },
        "browser_screenshot" => Tool::Screenshot,
        "browser_extract" => Tool::Extract,
        "browser_back" => Tool::Back,
        "browser_close" => Tool::Close,
        _ => return None,
    };
    let clip = |s: String, n: usize| s.chars().take(n).collect::<String>();
    let hosts = |list: Vec<String>| list.into_iter().take(1_000).map(|h| h.to_ascii_lowercase()).collect();
    Some(Command {
        id: wire.id,
        tool,
        run: clip(wire.run, 200),
        agent: clip(if wire.agent.trim().is_empty() { "Your Orbit agent".into() } else { wire.agent }, 80),
        label: clip(wire.label, 200),
        allow: hosts(wire.allow),
        deny: hosts(wire.deny),
    })
}

/// The site of an `http(s)` address: its lowercase host without "www." and without a port.
pub fn site(url: &str) -> Option<String> {
    let rest = url.split_once("://").map(|(scheme, rest)| (scheme.to_ascii_lowercase(), rest)).filter(|(s, _)| s == "http" || s == "https")?.1;
    let authority = rest.split(['/', '?', '#']).next()?;
    let host = authority.rsplit_once('@').map_or(authority, |(_, h)| h);
    let host = if host.starts_with('[') { host.split_once(']').map(|(h, _)| &h[1..])? } else { host.rsplit_once(':').map_or(host, |(h, _)| h) };
    let host = host.to_ascii_lowercase();
    let host = host.strip_prefix("www.").unwrap_or(&host).to_owned();
    (!host.is_empty()).then_some(host)
}

/// This computer and local networks (a router, a NAS, a dev server): only after an "Always allow".
pub fn private(host: &str) -> bool {
    if host == "localhost" || [".localhost", ".local", ".internal", ".lan", ".home"].iter().any(|s| host.ends_with(s)) {
        return true;
    }
    match host.parse::<std::net::IpAddr>() {
        Ok(std::net::IpAddr::V4(ip)) => ip.is_loopback() || ip.is_private() || ip.is_link_local() || ip.is_unspecified(),
        Ok(std::net::IpAddr::V6(ip)) => ip.is_loopback() || ip.is_unspecified() || (ip.segments()[0] & 0xfe00) == 0xfc00 || (ip.segments()[0] & 0xffc0) == 0xfe80,
        // a name without a dot (`intranet`) is a local one too
        Err(_) => !host.contains('.'),
    }
}

/// A site rule matches the host and its subdomains (`example.com` covers `shop.example.com`).
fn listed(list: &[String], host: &str) -> bool {
    list.iter().any(|rule| host == rule || host.ends_with(&format!(".{rule}")))
}

/// What happens before the agent opens a site.
#[derive(Debug, PartialEq, Eq)]
pub enum Gate {
    Go,
    /// Ask the person: Allow once / Always allow this site / Deny.
    Ask,
    Refuse(String),
}

/// `orbit`: the Orbit server's host, never for agents (its session is not the browser's, and the agent has its tools).
pub fn gate(host: &str, command: &Command, run_sites: &HashSet<String>, orbit: &str) -> Gate {
    if !orbit.is_empty() && (host == orbit || host.ends_with(&format!(".{orbit}"))) {
        return Gate::Refuse("The browser does not open Orbit itself; use your Orbit tools.".into());
    }
    if listed(&command.deny, host) {
        return Gate::Refuse(format!("The driver never allows agents on {host}."));
    }
    if listed(&command.allow, host) || run_sites.contains(host) {
        return Gate::Go;
    }
    if private(host) {
        return Gate::Refuse(format!("{host} is on this computer or a local network: agents go there only after the driver adds it to their allowed sites (Settings → Agentic → Your Orbit browser)."));
    }
    Gate::Ask
}

/// The person's consent for each run, and the sites allowed once in it.
#[derive(Default)]
pub struct Consent {
    runs: HashMap<String, Run>,
}

struct Run {
    allowed: bool,
    sites: HashSet<String>,
    last: Instant,
}

#[derive(Debug, PartialEq, Eq)]
pub enum RunState {
    Allowed,
    Denied,
    /// Not asked yet (or the run was idle past `RUN_IDLE`).
    Unknown,
}

impl Consent {
    pub fn state(&mut self, run: &str, now: Instant) -> RunState {
        self.runs.retain(|_, r| now.duration_since(r.last) < RUN_IDLE);
        match self.runs.get_mut(run) {
            Some(r) => {
                r.last = now;
                if r.allowed { RunState::Allowed } else { RunState::Denied }
            }
            None => RunState::Unknown,
        }
    }

    pub fn answer(&mut self, run: &str, allowed: bool, now: Instant) {
        self.runs.insert(run.to_owned(), Run { allowed, sites: HashSet::new(), last: now });
    }

    pub fn allow_site(&mut self, run: &str, host: &str) {
        if let Some(r) = self.runs.get_mut(run) {
            r.sites.insert(host.to_owned());
        }
    }

    pub fn sites(&self, run: &str) -> HashSet<String> {
        self.runs.get(run).map(|r| r.sites.clone()).unwrap_or_default()
    }
}

/// The agent tab's navigations while the agent drives it: a click that leads to a site the run may not use is stopped
/// (the step then says so, and the agent asks with browser_navigate). While the person has control, anything goes.
#[derive(Default)]
pub struct Guard {
    pub active: bool,
    pub command: Option<Command>,
    pub sites: HashSet<String>,
    pub orbit: String,
    /// The site a navigation was stopped at, for the step's answer.
    pub blocked: Option<String>,
}

impl Guard {
    pub fn allows(&mut self, url: &str) -> bool {
        let (true, Some(host), Some(command)) = (self.active, site(url), self.command.as_ref()) else { return true };
        if gate(&host, command, &self.sites, &self.orbit) == Gate::Go {
            return true;
        }
        self.blocked = Some(host);
        false
    }
}

/// A page that did not load: WebView2 shows its own error page at `chrome-error://chromewebdata/` (and WebKit at
/// `about:` or empty), and the agent and the preview must see the address that failed, not "chromewebdata".
pub fn load_failed(url: &str) -> bool {
    let lower = url.trim().to_ascii_lowercase();
    !(lower.starts_with("https://") || lower.starts_with("http://"))
}

/// The page's script for one step: `op` and its arguments (`assets/agent.js`). A page that throws still answers (WebView2
/// does not call back after an exception).
pub fn script(op: &str, args: &Value) -> String {
    format!(
        "(function () {{ try {{ return ({AGENT_JS})({}, {}) }} catch (e) {{ return JSON.stringify({{ error: 'The page stopped the step: ' + e }}) }} }})()",
        serde_json::to_string(op).expect("a string"),
        args
    )
}

/// What the script answered (a JSON text; WebView2 gives it JSON-encoded once more).
pub fn page_answer(raw: &str) -> Option<Value> {
    let value: Value = serde_json::from_str(raw).ok()?;
    match value {
        Value::String(inner) => serde_json::from_str(&inner).ok(),
        Value::Object(_) => Some(value),
        _ => None,
    }
}

/// The result the page posts to the server.
pub fn refused(detail: &str) -> Value {
    json!({ "status": "refused", "detail": detail })
}

pub fn failed(detail: &str) -> Value {
    json!({ "status": "failed", "detail": detail })
}

/// A question in the panel's agent bar, answered with one of its buttons (`browser.html`).
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Question {
    Run,
    Site(String),
}

impl Question {
    pub fn text(&self, agent: &str) -> String {
        match self {
            Question::Run => format!("{agent} wants to use your Orbit browser for this task."),
            Question::Site(host) => format!("{agent} wants to open {host}."),
        }
    }

    /// The buttons: (answer, label).
    pub fn buttons(&self) -> &'static [(&'static str, &'static str)] {
        match self {
            Question::Run => &[("allow", "Allow for this task"), ("deny", "Deny")],
            Question::Site(_) => &[("once", "Allow once"), ("always", "Always allow"), ("deny", "Deny")],
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn command(tool: &str, args: Value) -> Option<Command> {
        parse(&json!({ "id": "ab12", "tool": tool, "args": args, "run": "c1/r1", "agent": "Donna", "allow": ["Example.com"], "deny": ["ads.test"] }).to_string())
    }

    #[test]
    fn only_known_steps_with_checked_arguments_come_in() {
        let open = command("browser_open", json!({ "url": "https://shop.example.com/a" })).unwrap();
        assert_eq!(open.tool, Tool::Open("https://shop.example.com/a".into()));
        assert_eq!(open.allow, vec!["example.com".to_owned()], "hosts are lowercase");
        assert_eq!(command("browser_type", json!({ "ref": "e3", "text": "orbit", "submit": true })).unwrap().tool, Tool::Type { target: "e3".into(), text: "orbit".into(), submit: true });
        assert_eq!(command("browser_scroll", json!({ "direction": "up" })).unwrap().tool, Tool::Scroll { up: true });
        assert_eq!(command("browser_close", json!({})).unwrap().tool, Tool::Close);
        for (tool, args) in [
            ("browser_open", json!({ "url": "file:///C:/secret.txt" })),
            ("browser_open", json!({ "url": "javascript:alert(1)" })),
            ("browser_navigate", json!({})),
            ("browser_click", json!({ "ref": "e" })),
            ("browser_click", json!({ "ref": "button" })),
            ("browser_type", json!({ "ref": "e1", "text": "x".repeat(MAX_TEXT + 1) })),
            ("browser_evaluate", json!({ "code": "document.cookie" })),
            ("Runtime.evaluate", json!({})),
        ] {
            assert_eq!(command(tool, args.clone()), None, "{tool} {args}");
        }
        assert_eq!(parse(r#"{"id":"../x","tool":"browser_snapshot"}"#), None, "ids are plain");
        assert_eq!(parse(r#"{"id":"a1","tool":"browser_snapshot"}"#).unwrap().agent, "Your Orbit agent");
    }

    #[test]
    fn sites_are_hosts_without_www_or_port() {
        assert_eq!(site("https://www.Example.com:8443/x?y").as_deref(), Some("example.com"));
        assert_eq!(site("http://user@127.0.0.1:3000/").as_deref(), Some("127.0.0.1"));
        assert_eq!(site("https://[::1]:8080/").as_deref(), Some("::1"));
        assert_eq!(site("ftp://example.com"), None);
        assert_eq!(site("about:blank"), None);
    }

    #[test]
    fn local_networks_are_private() {
        for host in ["localhost", "127.0.0.1", "10.0.0.8", "192.168.1.1", "172.20.0.1", "169.254.1.1", "::1", "fd00::1", "nas.local", "router.lan", "intranet"] {
            assert!(private(host), "{host}");
        }
        for host in ["example.com", "8.8.8.8", "2001:4860::8888", "shop.example.co.uk"] {
            assert!(!private(host), "{host}");
        }
    }

    #[test]
    fn a_new_site_asks_a_listed_one_goes_and_some_never_do() {
        let c = command("browser_open", json!({ "url": "https://example.com" })).unwrap();
        let none = HashSet::new();
        assert_eq!(gate("example.com", &c, &none, "orbit.test"), Gate::Go, "always allowed");
        assert_eq!(gate("shop.example.com", &c, &none, "orbit.test"), Gate::Go, "a subdomain of an allowed site");
        assert_eq!(gate("news.test", &c, &none, "orbit.test"), Gate::Ask);
        assert_eq!(gate("news.test", &c, &HashSet::from(["news.test".to_owned()]), "orbit.test"), Gate::Go, "allowed once in this run");
        assert!(matches!(gate("ads.test", &c, &none, "orbit.test"), Gate::Refuse(why) if why.contains("never")));
        assert!(matches!(gate("cdn.ads.test", &c, &none, "orbit.test"), Gate::Refuse(_)));
        assert!(matches!(gate("orbit.test", &c, &none, "orbit.test"), Gate::Refuse(why) if why.contains("Orbit itself")));
        assert!(matches!(gate("192.168.1.1", &c, &none, "orbit.test"), Gate::Refuse(why) if why.contains("local network")));
        let mut lan = c.clone();
        lan.allow.push("192.168.1.1".into());
        assert_eq!(gate("192.168.1.1", &lan, &none, "orbit.test"), Gate::Go, "after an Always allow");
    }

    #[test]
    fn consent_is_per_run_and_ends_when_the_run_goes_quiet() {
        let mut consent = Consent::default();
        let now = Instant::now();
        assert_eq!(consent.state("c1/r1", now), RunState::Unknown);
        consent.answer("c1/r1", true, now);
        consent.allow_site("c1/r1", "news.test");
        assert_eq!(consent.state("c1/r1", now), RunState::Allowed);
        assert!(consent.sites("c1/r1").contains("news.test"));
        assert_eq!(consent.state("c1/r2", now), RunState::Unknown, "another run asks again");
        assert!(consent.sites("c1/r2").is_empty());
        consent.answer("c2/", false, now);
        assert_eq!(consent.state("c2/", now), RunState::Denied);
        assert_eq!(consent.state("c1/r1", now + RUN_IDLE + Duration::from_secs(1)), RunState::Unknown, "idle: ask again");
    }

    #[test]
    fn a_click_to_a_site_the_run_may_not_use_is_stopped_while_the_agent_drives() {
        let c = command("browser_click", json!({ "ref": "e1" })).unwrap();
        let mut guard = Guard { active: true, command: Some(c), sites: HashSet::from(["news.test".to_owned()]), orbit: "orbit.test".into(), blocked: None };
        assert!(guard.allows("https://www.example.com/next"), "always allowed");
        assert!(guard.allows("https://news.test/a"), "allowed once in the run");
        assert!(guard.allows("about:blank"));
        assert!(!guard.allows("https://evil.test/login"));
        assert_eq!(guard.blocked.as_deref(), Some("evil.test"));
        assert!(!guard.allows("https://orbit.test/"), "never Orbit itself");
        guard.active = false;
        assert!(guard.allows("https://evil.test/login"), "the person has control");
    }

    #[test]
    fn an_error_page_is_a_page_that_could_not_load() {
        assert!(load_failed("chrome-error://chromewebdata/"));
        assert!(load_failed("about:blank"));
        assert!(load_failed(""));
        assert!(!load_failed("https://etm.example.com/"));
        assert!(!load_failed("HTTP://localhost:3000/"));
    }

    #[test]
    fn the_page_script_gets_its_step_as_data() {
        let js = script("type", &json!({ "ref": "e1", "text": "\"); alert(1); (\"" }));
        assert!(js.contains("(function (op, args)"));
        assert!(js.contains(r#"("type", {"ref":"e1","text":"\"); alert(1); (\""}) }"#), "text stays a JSON string");
        assert_eq!(page_answer(r#""{\"url\":\"https://a.test/\"}""#).unwrap()["url"], "https://a.test/", "WebView2 encodes the string once more");
        assert_eq!(page_answer(r#"{"url":"https://a.test/"}"#).unwrap()["url"], "https://a.test/");
        assert_eq!(page_answer("null"), None);
    }
}
