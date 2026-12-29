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

#[derive(Clone, Debug, PartialEq)]
pub enum Tool {
    Open(String),
    Navigate(String),
    /// `all`: every item of long lists (0.1.29; else the first 20 of each and a count).
    Snapshot { all: bool },
    Click(String),
    Type { target: String, text: String, submit: bool },
    Select { target: String, value: String },
    Scroll { up: bool },
    Screenshot,
    /// The page's text, or the text of one element (a ref: a form, the main part, a list; 0.1.29).
    Extract(Option<String>),
    Back,
    Close,
    // 0.1.18: waiting, the agent's tabs, dialogs, more input, uploads, downloads and read-only DevTools.
    WaitFor { target: Option<String>, text: Option<String>, state: Option<WaitState>, timeout_ms: u64 },
    Tabs(TabsAction),
    Dialog { accept: bool, text: Option<String> },
    Hover(String),
    DoubleClick(String),
    Press(Keys),
    Drag { from: String, to: String },
    ClickAt { x: f64, y: f64 },
    Upload { target: String, source: UploadSource },
    /// `None`: the list of the run's downloads; `Some(name)`: read one, after the driver's yes.
    Downloads(Option<String>),
    Console,
    Inspect(String),
    Performance,
    // 0.1.19
    ExtractTable(TableRead),
    // 0.1.20: only on sites the driver lets agents read ("data" in the command)
    NetworkRequests { filter: Option<String>, limit: u32 },
    NetworkResponse(u32),
    /// JavaScript for the page, the body of an async function; the driver says yes each time, seeing the code.
    Eval(String),
    /// 0.1.32: the new OAuth client a provider's console shows (its hosts, the client ID's and secret's shapes), read
    /// by the page script for Orbit only: the result's `capture`, never its text.
    SaveOAuthClient { hosts: Vec<String>, client_id_pattern: String, secret_pattern: String },
}

/// browser_extract_table: which table (a ref of the snapshot, or the n-th table; none: the one with the most rows),
/// how many pages to follow with the page's Next control, whether to scroll a virtual list, to open rows that expand,
/// CSV instead of JSON, and at most how many rows.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct TableRead {
    pub target: Option<String>,
    pub index: Option<u32>,
    pub pages: u32,
    pub scroll: bool,
    pub expand: bool,
    pub csv: bool,
    pub max_rows: u32,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum WaitState {
    /// The page finished loading.
    Load,
    /// Loaded, and no new network request for 500 ms.
    Idle,
}

/// The agent's own tabs only (never the person's): list them, bring one to the front, close one.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum TabsAction {
    List,
    Switch(u32),
    Close(u32),
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Keys {
    pub key: String,
    pub ctrl: bool,
    pub shift: bool,
    pub alt: bool,
    pub meta: bool,
}

/// Where an uploaded file comes from: the driver picks it on the PC (the picker is the yes), or a Drive file the
/// driver may read (Orbit signed its download; the driver says yes first).
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum UploadSource {
    Pc,
    Drive { url: String, name: String },
}

/// Keys an agent may press: these named keys, or one character (with modifiers: a shortcut such as Ctrl+A).
const KEYS: &[&str] = &["Enter", "Tab", "Escape", "Backspace", "Delete", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Home", "End", "PageUp", "PageDown", "Space", "F5"];

/// The longest JavaScript an agent may run (browser_eval).
pub const MAX_CODE: usize = 10_000;

/// A wait gives up after this long at most.
pub const MAX_WAIT_MS: u64 = 30_000;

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
#[derive(Clone, Debug, PartialEq)]
pub struct Command {
    pub id: String,
    pub tool: Tool,
    /// The run: its conversation and thread. Consent is per run.
    pub run: String,
    pub agent: String,
    /// The agent's Orbit user id (0.1.30; "" for the default agent): the Orbit page shows its avatar on its tab.
    pub agent_id: String,
    /// The step in plain words ("Opening example.com").
    pub label: String,
    pub allow: Vec<String>,
    pub deny: Vec<String>,
    /// Sites whose data responses agents may read and where they may run JavaScript (with a yes each time).
    pub data: Vec<String>,
    /// A routine's browser access (0.1.21): the server sends it for read-only steps of the routine's runs only.
    pub routine: Option<RoutineGrant>,
    /// The driver's "Never ask" for this agent (0.1.24): no question at all. Deny-listed sites, Orbit itself and
    /// password and payment fields stay refused.
    pub never_ask: bool,
    /// The driver chose "Always allow" on the run's question for this agent (0.1.24).
    pub runs_allowed: bool,
    /// Sites where the driver always allows this agent's JavaScript (0.1.24, "Always allow (risky)").
    pub eval_sites: Vec<String>,
    /// The server asks the driver with an approval card in the chat (0.1.31): a question ends the step with status
    /// "ask" instead of waiting in the agent bar.
    pub chat: bool,
    /// The key of the question (`Question::ask`) the driver allowed for this call; "" for none.
    pub approved: String,
}

/// A routine the driver gave browser access: its name (for the bar) and the sites its read-only steps may use without
/// a question.
#[derive(Clone, Debug, PartialEq, Eq, Deserialize)]
pub struct RoutineGrant {
    pub name: String,
    pub sites: Vec<String>,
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
    agent_id: String,
    #[serde(default)]
    label: String,
    #[serde(default)]
    allow: Vec<String>,
    #[serde(default)]
    deny: Vec<String>,
    #[serde(default)]
    data: Vec<String>,
    #[serde(default)]
    routine: Option<RoutineGrant>,
    #[serde(default)]
    never_ask: bool,
    #[serde(default)]
    runs_allowed: bool,
    #[serde(default)]
    eval_sites: Vec<String>,
    #[serde(default)]
    chat: bool,
    #[serde(default)]
    approved: String,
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
        "browser_snapshot" => Tool::Snapshot { all: wire.args.get("all").and_then(Value::as_bool).unwrap_or(false) },
        "browser_click" => Tool::Click(target()?),
        "browser_type" => Tool::Type { target: target()?, text: text_arg("text", MAX_TEXT)?, submit: wire.args.get("submit").and_then(Value::as_bool).unwrap_or(false) },
        "browser_select" => Tool::Select { target: target()?, value: text_arg("value", 500)? },
        "browser_scroll" => Tool::Scroll { up: text_arg("direction", 4)? == "up" },
        "browser_screenshot" => Tool::Screenshot,
        "browser_extract" => Tool::Extract(match wire.args.get("ref") {
            Some(_) => Some(target()?),
            None => None,
        }),
        "browser_back" => Tool::Back,
        "browser_close" => Tool::Close,
        "browser_wait_for" => {
            let state = match text_arg("state", 8).as_deref() {
                None => None,
                Some("load") => Some(WaitState::Load),
                Some("idle") => Some(WaitState::Idle),
                Some(_) => return None,
            };
            // a ref given must be a ref; a text, at most 500 characters
            let target = match wire.args.get("ref") {
                Some(_) => Some(target()?),
                None => None,
            };
            let text = text_arg("text", 500);
            if target.is_none() && text.is_none() && state.is_none() {
                return None;
            }
            let timeout_ms = wire.args.get("timeout_ms").and_then(Value::as_u64).unwrap_or(10_000).clamp(500, MAX_WAIT_MS);
            Tool::WaitFor { target, text, state, timeout_ms }
        }
        "browser_tabs" => Tool::Tabs(match text_arg("action", 8)?.as_str() {
            "list" => TabsAction::List,
            "switch" => TabsAction::Switch(u32::try_from(wire.args.get("tab")?.as_u64()?).ok()?),
            "close" => TabsAction::Close(u32::try_from(wire.args.get("tab")?.as_u64()?).ok()?),
            _ => return None,
        }),
        "browser_dialog" => Tool::Dialog { accept: wire.args.get("accept")?.as_bool()?, text: text_arg("text", 500) },
        "browser_hover" => Tool::Hover(target()?),
        "browser_double_click" => Tool::DoubleClick(target()?),
        "browser_press" => {
            let key = text_arg("key", 12)?;
            if !(KEYS.contains(&key.as_str()) || key.chars().count() == 1 && !key.chars().all(char::is_control)) {
                return None;
            }
            let flag = |name: &str| wire.args.get(name).and_then(Value::as_bool).unwrap_or(false);
            Tool::Press(Keys { key: if key == "Space" { " ".into() } else { key }, ctrl: flag("ctrl"), shift: flag("shift"), alt: flag("alt"), meta: flag("meta") })
        }
        "browser_drag" => Tool::Drag { from: target()?, to: text_arg("to", 8).filter(|r| r.len() > 1 && r.starts_with('e') && r[1..].chars().all(|c| c.is_ascii_digit()))? },
        "browser_click_at" => {
            let point = |name: &str| wire.args.get(name).and_then(Value::as_f64).filter(|v| v.is_finite() && (0.0..=20_000.0).contains(v));
            Tool::ClickAt { x: point("x")?, y: point("y")? }
        }
        "browser_upload" => Tool::Upload {
            target: target()?,
            source: match text_arg("source", 8)?.as_str() {
                "pc" => UploadSource::Pc,
                "drive" => UploadSource::Drive {
                    url: text_arg("file_url", MAX_URL).filter(|u| u.starts_with("https://") || u.starts_with("http://"))?,
                    name: text_arg("file_name", 255).map(|n| file_name(&n)).filter(|n| !n.is_empty())?,
                },
                _ => return None,
            },
        },
        "browser_downloads" => Tool::Downloads(text_arg("read", 255)),
        "browser_console" => Tool::Console,
        "browser_inspect" => Tool::Inspect(target()?),
        "browser_performance" => Tool::Performance,
        "browser_network_requests" => Tool::NetworkRequests {
            filter: text_arg("filter", 200),
            limit: wire.args.get("limit").and_then(Value::as_u64).unwrap_or(50).clamp(1, 200) as u32,
        },
        "browser_network_response" => Tool::NetworkResponse(u32::try_from(wire.args.get("id")?.as_u64()?).ok()?),
        "browser_eval" => Tool::Eval(text_arg("code", MAX_CODE).filter(|c| !c.trim().is_empty())?),
        "browser_save_oauth_client" => Tool::SaveOAuthClient {
            hosts: wire.args.get("hosts")?.as_array()?.iter().map(|h| h.as_str().filter(|h| site(&format!("https://{h}")).as_deref() == Some(*h)).map(str::to_owned)).collect::<Option<Vec<_>>>().filter(|h| !h.is_empty() && h.len() <= 5)?,
            client_id_pattern: text_arg("client_id_pattern", 300)?,
            secret_pattern: text_arg("secret_pattern", 300)?,
        },
        "browser_extract_table" => {
            let target = match wire.args.get("ref") {
                Some(_) => Some(target()?),
                None => None,
            };
            let flag = |name: &str| wire.args.get(name).and_then(Value::as_bool).unwrap_or(false);
            let number = |name: &str, default: u64, max: u64| wire.args.get(name).and_then(Value::as_u64).unwrap_or(default).clamp(1, max) as u32;
            Tool::ExtractTable(TableRead {
                target,
                index: wire.args.get("index").and_then(Value::as_u64).and_then(|i| u32::try_from(i).ok()).filter(|i| *i < 1_000),
                pages: number("pages", 1, 10),
                scroll: flag("scroll"),
                expand: flag("expand"),
                csv: text_arg("format", 4).as_deref() == Some("csv"),
                max_rows: number("max_rows", 500, 5_000),
            })
        }
        _ => return None,
    };
    let clip = |s: String, n: usize| s.chars().take(n).collect::<String>();
    let hosts = |list: Vec<String>| list.into_iter().take(1_000).map(|h| h.to_ascii_lowercase()).collect();
    Some(Command {
        id: wire.id,
        tool,
        run: clip(wire.run, 200),
        agent: clip(if wire.agent.trim().is_empty() { "Your Orbit agent".into() } else { wire.agent }, 80),
        // an id only (hex digits and dashes)
        agent_id: Some(wire.agent_id).filter(|id| id.len() <= 40 && id.chars().all(|c| c.is_ascii_hexdigit() || c == '-')).unwrap_or_default(),
        label: clip(wire.label, 200),
        allow: hosts(wire.allow),
        deny: hosts(wire.deny),
        data: hosts(wire.data),
        routine: wire.routine.map(|r| RoutineGrant { name: clip(r.name, 80), sites: hosts(r.sites) }),
        never_ask: wire.never_ask,
        runs_allowed: wire.runs_allowed,
        eval_sites: hosts(wire.eval_sites),
        chat: wire.chat,
        approved: clip(wire.approved, 600),
    })
}

/// A file name without any folder part or control character ("../../x" → "x").
pub fn file_name(name: &str) -> String {
    let last = name.rsplit(['/', '\\']).next().unwrap_or_default();
    let clean: String = last.chars().filter(|c| !c.is_control() && !matches!(c, ':' | '*' | '?' | '"' | '<' | '>' | '|')).collect();
    match clean.trim() {
        "." | ".." => String::new(),
        name => name.chars().take(200).collect(),
    }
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

/// This computer and local networks (a router, a NAS, a dev server): risky, so their question says so.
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
    if command.never_ask || listed(&command.allow, host) || run_sites.contains(host) {
        return Gate::Go;
    }
    Gate::Ask
}

/// The steps a routine's browser access covers (the server's `routineBrowserTools`): reading, waiting, tabs, and clicks
/// on links, tabs and page controls (the page script checks the target). No typing, uploads or JavaScript.
pub fn unattended(tool: &Tool) -> bool {
    matches!(
        tool,
        Tool::Open(_)
            | Tool::Navigate(_)
            | Tool::Snapshot { .. }
            | Tool::Extract(_)
            | Tool::ExtractTable(_)
            | Tool::NetworkRequests { .. }
            | Tool::NetworkResponse(_)
            | Tool::WaitFor { .. }
            | Tool::Tabs(_)
            | Tool::Scroll { .. }
            | Tool::Screenshot
            | Tool::Back
            | Tool::Close
            | Tool::Click(_)
            | Tool::Hover(_)
            | Tool::Console
            | Tool::Inspect(_)
            | Tool::Performance
    )
}

/// Whether a routine's grant covers a site (a rule covers its subdomains; a denied site never).
pub fn granted(host: &str, command: &Command) -> bool {
    let Some(routine) = &command.routine else { return false };
    !host.is_empty() && !listed(&command.deny, host) && listed(&routine.sites, host)
}

/// Whether the driver lets agents read the data responses of a site and run JavaScript there (a rule covers its
/// subdomains, as for allowed sites).
pub fn reads_data(host: &str, command: &Command) -> bool {
    !host.is_empty() && !listed(&command.deny, host) && listed(&command.data, host)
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
    /// Upload a file to a site: the driver chooses it on the PC (`None`), or says yes to a Drive file.
    Upload { site: String, drive_file: Option<String> },
    /// Read a file the agent downloaded in this run.
    ReadDownload(String),
    /// Run JavaScript on a site: the code shows in the question.
    Eval { site: String, code: String },
}

impl Question {
    pub fn text(&self, agent: &str) -> String {
        match self {
            Question::Run => format!("{agent} wants to use your Orbit browser for this task."),
            Question::Site(host) if private(host) => format!("{agent} wants to open {host}, on this computer or your local network (risky)."),
            Question::Site(host) => format!("{agent} wants to open {host}."),
            Question::Upload { site, drive_file: None } => format!("{agent} wants to upload a file of your PC to {site}."),
            Question::Upload { site, drive_file: Some(name) } => format!("{agent} wants to upload {name} from Orbit Drive to {site}."),
            Question::ReadDownload(name) => format!("{agent} wants to read the download {name}."),
            // the code itself shows in a box under the question (`code`)
            Question::Eval { site, .. } => format!("{agent} wants to run this JavaScript on {site}:"),
        }
    }

    /// The question as an approval card in the chat (0.1.31; the server's `desktopAsk`): kind, site, name and the key
    /// that the next call's `approved` names after the driver's yes. `host`: the step's site (the run's question);
    /// `new_site`: the run's question is also a new site's (one card). None: only the person at the PC can answer
    /// (choosing a file of the PC).
    pub fn ask(&self, host: &str, new_site: bool) -> Option<Value> {
        Some(match self {
            Question::Run => json!({ "kind": if new_site { "site" } else { "run" }, "host": host, "key": format!("site:{host}") }),
            Question::Site(site) => json!({ "kind": "site", "host": site, "key": format!("site:{site}") }),
            Question::Upload { drive_file: None, .. } => return None,
            Question::Upload { site, drive_file: Some(name) } => json!({ "kind": "upload", "host": site, "name": name, "key": format!("upload:{site}:{name}") }),
            Question::ReadDownload(name) => json!({ "kind": "read", "name": name, "key": format!("read:{name}") }),
            Question::Eval { site, code } => {
                use std::hash::{Hash, Hasher};
                let mut hasher = std::collections::hash_map::DefaultHasher::new();
                code.hash(&mut hasher);
                let shown: String = code.chars().take(2_000).collect();
                json!({ "kind": "eval", "host": site, "name": shown, "key": format!("eval:{site}:{:016x}", hasher.finish()) })
            }
        })
    }

    /// The bar's answer that the driver's yes on the card stands for.
    pub fn yes(&self) -> &'static str {
        match self {
            Question::Site(_) => "once",
            _ => "allow",
        }
    }

    /// Code the person must see to answer (browser_eval): the panel shows all of it under the question.
    pub fn code(&self) -> Option<&str> {
        match self {
            Question::Eval { code, .. } => Some(code),
            _ => None,
        }
    }

    /// The buttons: (answer, label).
    pub fn buttons(&self) -> &'static [(&'static str, &'static str)] {
        match self {
            Question::Run => &[("allow", "Allow for this task"), ("always", "Always allow"), ("deny", "Deny")],
            Question::Site(host) if private(host) => &[("once", "Allow once"), ("always", "Always allow (risky)"), ("deny", "Deny")],
            Question::Site(_) => &[("once", "Allow once"), ("always", "Always allow"), ("deny", "Deny")],
            Question::Upload { drive_file: None, .. } => &[("choose", "Choose a file…"), ("deny", "Deny")],
            Question::Upload { drive_file: Some(_), .. } | Question::ReadDownload(_) => &[("allow", "Allow"), ("deny", "Deny")],
            Question::Eval { .. } => &[("allow", "Run it"), ("always", "Always allow (risky)"), ("deny", "Deny")],
        }
    }
}

/// A sign-in page by its address: a session may have run out.
pub fn looks_like_login(url: &str) -> bool {
    let path = url.split_once("://").map_or(url, |(_, rest)| rest).to_ascii_lowercase();
    ["login", "signin", "sign-in", "sign_in", "/auth", "oauth", "sso", "account/verify"].iter().any(|word| path.contains(word))
}

/// What the agent learns when a step does not finish: what the tab shows, instead of "did not answer in time".
pub fn diagnosis(loading: bool, url: Option<&str>, status: u16, popup: Option<&str>) -> String {
    let mut parts = Vec::new();
    match url {
        Some(url) if load_failed(url) => parts.push("the page did not load (the site was not found or did not answer)".to_owned()),
        Some(url) => parts.push(format!("the tab is at {url}")),
        None => parts.push("the agent's tab is closed".to_owned()),
    }
    if loading {
        parts.push("it is still loading".into());
    }
    if status >= 400 {
        parts.push(format!("the site answered HTTP {status}"));
    }
    if url.is_some_and(looks_like_login) {
        parts.push("it looks like a sign-in page: the session may have run out, so ask the driver to sign in (Take control)".into());
    }
    if let Some(popup) = popup {
        parts.push(format!("a new tab opened at {popup} (browser_tabs lists your tabs)"));
    }
    let mut text = parts.join("; ");
    if let Some(first) = text.get_mut(..1) {
        first.make_ascii_uppercase();
    }
    text + "."
}

/// How the agent may read a downloaded file: as text in the app, or as a document Orbit's server reads (PDF, Word,
/// Excel); `None`: not at all.
#[derive(Debug, PartialEq, Eq)]
pub enum Readable {
    Text,
    Document(&'static str),
}

pub fn readable(name: &str) -> Option<Readable> {
    let ext = name.rsplit_once('.').map(|(_, e)| e.to_ascii_lowercase()).unwrap_or_default();
    match ext.as_str() {
        "txt" | "csv" | "tsv" | "json" | "md" | "xml" | "html" | "htm" | "log" | "ics" => Some(Readable::Text),
        "pdf" => Some(Readable::Document("application/pdf")),
        "docx" => Some(Readable::Document("application/vnd.openxmlformats-officedocument.wordprocessingml.document")),
        "xlsx" => Some(Readable::Document("application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn command(tool: &str, args: Value) -> Option<Command> {
        parse(&json!({ "id": "ab12", "tool": tool, "args": args, "run": "c1/r1", "agent": "Donna", "allow": ["Example.com"], "deny": ["ads.test"] }).to_string())
    }

    #[test]
    fn a_snapshot_may_list_every_item_and_extract_may_read_one_region() {
        assert_eq!(command("browser_snapshot", json!({})).unwrap().tool, Tool::Snapshot { all: false });
        assert_eq!(command("browser_snapshot", json!({ "all": true })).unwrap().tool, Tool::Snapshot { all: true });
        assert_eq!(command("browser_extract", json!({})).unwrap().tool, Tool::Extract(None));
        assert_eq!(command("browser_extract", json!({ "ref": "e12" })).unwrap().tool, Tool::Extract(Some("e12".into())));
        assert!(command("browser_extract", json!({ "ref": "main" })).is_none(), "a ref given must be a ref");
        assert!(command("browser_steps", json!({ "steps": [] })).is_none(), "the sidecar runs browser_steps");
    }

    #[test]
    fn save_oauth_client_needs_hosts_and_shapes() {
        let recipe = json!({ "provider": "google", "hosts": ["console.cloud.google.com"], "client_id_pattern": "[0-9]+-x", "secret_pattern": "GOCSPX-[a-z]+" });
        assert_eq!(
            command("browser_save_oauth_client", recipe).unwrap().tool,
            Tool::SaveOAuthClient { hosts: vec!["console.cloud.google.com".into()], client_id_pattern: "[0-9]+-x".into(), secret_pattern: "GOCSPX-[a-z]+".into() }
        );
        assert!(command("browser_save_oauth_client", json!({ "hosts": [], "client_id_pattern": "a", "secret_pattern": "b" })).is_none(), "no site");
        assert!(command("browser_save_oauth_client", json!({ "hosts": ["https://evil.example/x"], "client_id_pattern": "a", "secret_pattern": "b" })).is_none(), "a host, not an address");
        assert!(command("browser_save_oauth_client", json!({ "hosts": ["console.cloud.google.com"] })).is_none(), "no shapes");
    }

    #[test]
    fn a_routine_grant_covers_its_sites_and_read_only_steps() {
        let wire = |tool: &str, args: Value| {
            parse(&json!({ "id": "ab12", "tool": tool, "args": args, "run": "c1/r1", "agent": "Donna", "deny": ["ads.shop.example"],
                "routine": { "name": "Morning check", "sites": ["Shop.example"] } }).to_string()).unwrap()
        };
        let snapshot = wire("browser_snapshot", json!({}));
        assert_eq!(snapshot.routine, Some(RoutineGrant { name: "Morning check".into(), sites: vec!["shop.example".into()] }));
        assert!(granted("shop.example", &snapshot) && granted("eu.shop.example", &snapshot));
        assert!(!granted("ads.shop.example", &snapshot), "a denied site never");
        assert!(!granted("bank.example", &snapshot));
        assert!(unattended(&snapshot.tool) && unattended(&wire("browser_click", json!({ "ref": "e1" })).tool));
        for tool in [wire("browser_type", json!({ "ref": "e1", "text": "x" })), wire("browser_eval", json!({ "code": "1" })), wire("browser_press", json!({ "key": "a" }))] {
            assert!(!unattended(&tool.tool), "{:?} asks as usual", tool.tool);
        }
        assert!(!granted("shop.example", &command("browser_snapshot", json!({})).unwrap()), "no routine, no grant");
    }

    #[test]
    fn data_reads_and_javascript_only_on_sites_the_driver_lets_agents_read() {
        let mut eval = command("browser_eval", json!({ "code": "return document.title" })).unwrap();
        assert_eq!(eval.tool, Tool::Eval("return document.title".into()));
        assert!(command("browser_eval", json!({ "code": "  " })).is_none());
        assert!(command("browser_eval", json!({ "code": "x".repeat(MAX_CODE + 1) })).is_none());
        assert_eq!(command("browser_network_response", json!({ "id": 7 })).unwrap().tool, Tool::NetworkResponse(7));
        assert_eq!(command("browser_network_requests", json!({ "limit": 9_999 })).unwrap().tool, Tool::NetworkRequests { filter: None, limit: 200 });
        eval.data = vec!["shop.example".into(), "ads.test".into()];
        assert!(reads_data("shop.example", &eval) && reads_data("eu.shop.example", &eval));
        assert!(!reads_data("example.com", &eval) && !reads_data("", &eval));
        assert!(!reads_data("ads.test", &eval), "a denied site never");
        let code = format!("return 1;\n{}", "x".repeat(400));
        let question = Question::Eval { site: "shop.example".into(), code: code.clone() };
        assert_eq!(question.text("Donna"), "Donna wants to run this JavaScript on shop.example:");
        assert_eq!(question.code(), Some(code.as_str()), "all of the code, in the box under the question");
    }

    #[test]
    fn a_table_read_takes_checked_limits() {
        let read = |args: Value| match command("browser_extract_table", args).map(|c| c.tool) {
            Some(Tool::ExtractTable(read)) => Some(read),
            _ => None,
        };
        assert_eq!(
            read(json!({})).unwrap(),
            TableRead { target: None, index: None, pages: 1, scroll: false, expand: false, csv: false, max_rows: 500 }
        );
        let wide = read(json!({ "ref": "e4", "pages": 99, "scroll": true, "format": "csv", "max_rows": 1_000_000 })).unwrap();
        assert_eq!((wide.target.as_deref(), wide.pages, wide.scroll, wide.csv, wide.max_rows), (Some("e4"), 10, true, true, 5_000));
        assert!(read(json!({ "ref": "table" })).is_none(), "a ref is a ref");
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
    fn the_new_steps_take_only_checked_arguments() {
        assert_eq!(command("browser_wait_for", json!({ "text": "Done", "timeout_ms": 999_999 })).unwrap().tool, Tool::WaitFor { target: None, text: Some("Done".into()), state: None, timeout_ms: MAX_WAIT_MS });
        assert_eq!(command("browser_wait_for", json!({ "ref": "e4", "state": "idle" })).unwrap().tool, Tool::WaitFor { target: Some("e4".into()), text: None, state: Some(WaitState::Idle), timeout_ms: 10_000 });
        assert_eq!(command("browser_wait_for", json!({})), None, "something to wait for");
        assert_eq!(command("browser_wait_for", json!({ "ref": "button" })), None);
        assert_eq!(command("browser_wait_for", json!({ "state": "forever" })), None);
        assert_eq!(command("browser_tabs", json!({ "action": "switch", "tab": 3 })).unwrap().tool, Tool::Tabs(TabsAction::Switch(3)));
        assert_eq!(command("browser_tabs", json!({ "action": "close" })), None);
        assert_eq!(command("browser_dialog", json!({ "accept": true, "text": "Ada" })).unwrap().tool, Tool::Dialog { accept: true, text: Some("Ada".into()) });
        assert_eq!(command("browser_press", json!({ "key": "a", "ctrl": true })).unwrap().tool, Tool::Press(Keys { key: "a".into(), ctrl: true, shift: false, alt: false, meta: false }));
        assert_eq!(command("browser_press", json!({ "key": "Space" })).unwrap().tool, Tool::Press(Keys { key: " ".into(), ctrl: false, shift: false, alt: false, meta: false }));
        for key in ["F12", "ab", "\u{7}", ""] {
            assert_eq!(command("browser_press", json!({ "key": key })), None, "{key:?}");
        }
        assert_eq!(command("browser_drag", json!({ "ref": "e1", "to": "e9" })).unwrap().tool, Tool::Drag { from: "e1".into(), to: "e9".into() });
        assert_eq!(command("browser_click_at", json!({ "x": 10.5, "y": 20 })).unwrap().tool, Tool::ClickAt { x: 10.5, y: 20.0 });
        assert_eq!(command("browser_click_at", json!({ "x": -1, "y": 20 })), None);
        assert_eq!(command("browser_upload", json!({ "ref": "e2", "source": "pc" })).unwrap().tool, Tool::Upload { target: "e2".into(), source: UploadSource::Pc });
        assert_eq!(
            command("browser_upload", json!({ "ref": "e2", "source": "drive", "file_url": "https://files.example/x?sig=1", "file_name": "../../report.pdf" })).unwrap().tool,
            Tool::Upload { target: "e2".into(), source: UploadSource::Drive { url: "https://files.example/x?sig=1".into(), name: "report.pdf".into() } }
        );
        assert_eq!(command("browser_upload", json!({ "ref": "e2", "source": "drive", "file_url": "file:///etc/passwd", "file_name": "x" })), None);
        assert_eq!(command("browser_downloads", json!({})).unwrap().tool, Tool::Downloads(None));
        assert_eq!(command("browser_downloads", json!({ "read": "orders.csv" })).unwrap().tool, Tool::Downloads(Some("orders.csv".into())));
        assert_eq!(file_name(r"C:\Users\ada\report?.pdf"), "report.pdf");
        assert_eq!(file_name(".."), "");
    }

    #[test]
    fn a_step_that_does_not_finish_says_what_the_tab_shows() {
        assert_eq!(diagnosis(true, Some("https://shop.example/orders"), 0, None), "The tab is at https://shop.example/orders; it is still loading.");
        let login = diagnosis(false, Some("https://accounts.example/signin?next=/orders"), 0, None);
        assert!(login.contains("sign-in page"), "{login}");
        assert!(diagnosis(false, Some("chrome-error://chromewebdata/"), 0, None).starts_with("The page did not load"));
        assert!(diagnosis(false, Some("https://a.example/"), 503, Some("https://pay.example/")).contains("HTTP 503; a new tab opened at https://pay.example/"));
        assert_eq!(diagnosis(false, None, 0, None), "The agent's tab is closed.");
        assert!(!looks_like_login("https://shop.example/orders"));
    }

    #[test]
    fn downloads_are_read_as_text_or_by_orbit_or_not_at_all() {
        assert_eq!(readable("orders.CSV"), Some(Readable::Text));
        assert_eq!(readable("invoice.pdf"), Some(Readable::Document("application/pdf")));
        assert_eq!(readable("setup.exe"), None);
        assert_eq!(readable("README"), None);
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
        assert_eq!(gate("192.168.1.1", &c, &none, "orbit.test"), Gate::Ask, "a local network asks (risky)");
        assert_eq!(Question::Site("192.168.1.1".into()).buttons()[1], ("always", "Always allow (risky)"));
        let mut lan = c.clone();
        lan.allow.push("192.168.1.1".into());
        assert_eq!(gate("192.168.1.1", &lan, &none, "orbit.test"), Gate::Go, "after an Always allow");
        // Never ask: every site goes, but a never-allowed site and Orbit itself stay refused
        let mut never = c.clone();
        never.never_ask = true;
        assert_eq!(gate("news.test", &never, &none, "orbit.test"), Gate::Go);
        assert_eq!(gate("192.168.1.1", &never, &none, "orbit.test"), Gate::Go);
        assert!(matches!(gate("ads.test", &never, &none, "orbit.test"), Gate::Refuse(_)));
        assert!(matches!(gate("orbit.test", &never, &none, "orbit.test"), Gate::Refuse(_)));
    }

    #[test]
    fn every_question_but_uploads_offers_always_allow_and_the_server_sends_the_rules() {
        assert!(Question::Run.buttons().contains(&("always", "Always allow")));
        assert!(Question::Eval { site: "a.test".into(), code: "1".into() }.buttons().contains(&("always", "Always allow (risky)")));
        let c = command("browser_open", json!({ "url": "https://example.com", "never_ask": true })).unwrap();
        assert!(!c.never_ask, "the flags are beside args, not in them");
        let wire = json!({ "id": "c1", "tool": "browser_snapshot", "never_ask": true, "runs_allowed": true, "eval_sites": ["Shop.test"] });
        let c = parse(&wire.to_string()).unwrap();
        assert!(c.never_ask && c.runs_allowed);
        assert_eq!(c.eval_sites, vec!["shop.test".to_owned()]);
    }

    #[test]
    fn questions_go_to_the_chat_with_keys_the_next_call_names() {
        let c = parse(&json!({ "id": "c1", "tool": "browser_snapshot", "chat": true, "approved": "upload:shop.test:a.jpg" }).to_string()).unwrap();
        assert!(c.chat);
        assert_eq!(c.approved, "upload:shop.test:a.jpg");
        let old = parse(&json!({ "id": "c1", "tool": "browser_snapshot" }).to_string()).unwrap();
        assert!(!old.chat && old.approved.is_empty(), "an older server asks in the bar");
        let upload = Question::Upload { site: "shop.test".into(), drive_file: Some("a.jpg".into()) };
        assert_eq!(upload.ask("", false).unwrap()["key"], "upload:shop.test:a.jpg");
        assert_eq!(upload.ask("", false).unwrap()["kind"], "upload");
        assert!(Question::Upload { site: "shop.test".into(), drive_file: None }.ask("", false).is_none(), "the PC's file chooser stays in the bar");
        // the run's question on a new site is the site's card; both pass with its key
        assert_eq!(Question::Run.ask("news.test", true).unwrap(), json!({ "kind": "site", "host": "news.test", "key": "site:news.test" }));
        assert_eq!(Question::Run.ask("news.test", false).unwrap()["kind"], "run");
        assert_eq!(Question::Site("news.test".into()).ask("", false).unwrap()["key"], "site:news.test");
        assert_eq!(Question::ReadDownload("r.pdf".into()).ask("", false).unwrap()["key"], "read:r.pdf");
        let eval = |code: &str| Question::Eval { site: "a.test".into(), code: code.into() }.ask("", false).unwrap()["key"].as_str().unwrap().to_owned();
        assert_eq!(eval("1"), eval("1"));
        assert_ne!(eval("1"), eval("2"), "a yes is for that code only");
        assert_eq!(Question::Site("a".into()).yes(), "once");
        assert_eq!(Question::Run.yes(), "allow");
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
