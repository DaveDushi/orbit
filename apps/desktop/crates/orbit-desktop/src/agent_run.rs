//! Runs an agent's browser commands in the Orbit browser panel, one at a time (the rules are in `agent.rs`).
//!
//! A command goes: the person's consent for the run (a question in the panel's agent bar, the first time) → for an
//! address, the site's gate (allowed, denied, or a question: Allow once / Always allow this site / Deny) → the step in
//! the agent's tab (its page script `assets/agent.js` finds the element by ref and marks it; Windows clicks and types
//! with the tab's own DevTools protocol, so the page gets trusted input; Linux and macOS let the script click and type)
//! → a wait for the page to load → a small picture of the tab and its address → the result goes to the Orbit page,
//! which posts it to the server (`bridge.js`). The agent bar shows who uses the tab, the step, Take control and Stop.
//! While the person has control, commands are refused; Stop refuses the run's commands until its next run.

use std::cell::RefCell;
use std::collections::VecDeque;
use std::path::PathBuf;
use std::rc::Rc;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use serde_json::{Map, Value, json};
use tao::window::Window;
use wry::WebView;

use crate::agent::{self, Command, Consent, Gate, Guard, Question, Readable, RunState, TableRead, TabsAction, Tool, UploadSource, WaitState};
use crate::diagnostics;
use crate::panel::Panel;

/// The text the server knows (`BrowserStopped` in browser.go): the preview ends with it.
pub const STOPPED: &str = "The driver stopped the agent's use of the browser for this run.";
/// The picture under the agent's message, and the one the model sees.
const FRAME: (f64, u8) = (640.0, 55);
const SCREENSHOT: (f64, u8) = (1280.0, 70);
/// How long a page may load after a step before the picture is taken anyway.
const SETTLE: Duration = Duration::from_secs(8);
/// How long the page's script may take to answer.
const PAGE_DEADLINE: Duration = Duration::from_secs(30);
/// How long a question waits (the server gives up at 110 s).
const QUESTION_DEADLINE: Duration = Duration::from_secs(100);
/// How long a Drive file for an upload may download, and its size at most.
const FETCH_DEADLINE: Duration = Duration::from_secs(60);
#[cfg_attr(not(windows), allow(dead_code))]
const MAX_UPLOAD: u64 = 50 * 1024 * 1024;
/// A download the agent reads: text up to 2 MB (then 50 000 characters), a document Orbit reads up to 1.4 MB.
const MAX_READ: usize = 2 * 1024 * 1024;
const MAX_DOCUMENT: u64 = 1_400_000;
/// A table read stops scrolling and paging after this long and returns what it has (the server waits 110 s).
const TABLE_DEADLINE: Duration = Duration::from_secs(80);
/// How long browser_eval's code may run.
const EVAL_DEADLINE: Duration = Duration::from_secs(20);

/// Answers of web views and timers, back on the event loop.
#[derive(Debug)]
pub enum AgentEvent {
    Page { job: u64, json: String },
    Tick { job: u64 },
    Shot { job: u64, jpeg: Option<String> },
    /// A Drive file for an upload is in the temp folder (`None`: it did not download).
    Fetched { job: u64, path: Option<PathBuf> },
    /// The answer of a DevTools call of the upload (`None`: it failed).
    Cdp { job: u64, answer: Option<String> },
}

pub type Sink = Arc<dyn Fn(AgentEvent) + Send + Sync>;

/// A sink that sends to the event loop (`EventLoopProxy` is `Send`, not `Sync`).
pub fn sink<T: Send + 'static>(proxy: tao::event_loop::EventLoopProxy<T>, wrap: fn(AgentEvent) -> T) -> Sink {
    let proxy = Mutex::new(proxy);
    Arc::new(move |event| {
        let _ = proxy.lock().map(|p| p.send_event(wrap(event)));
    })
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Phase {
    Asking,
    /// The page script of the step runs.
    Acting,
    /// The page may load after the step.
    Settling,
    /// The address and size of the page, for the picture.
    Info,
    /// Password and payment fields show discs only, for the picture.
    Masking,
    Picture,
    /// browser_wait_for asks the page again until its conditions hold or its time is up.
    Waiting,
    /// A Drive file for an upload downloads.
    Fetching,
    /// The chosen file goes into the page's file field (DevTools: find the field, set its files).
    Uploading,
    /// browser_extract_table reads a table: rounds of the page script, with scrolls and Next pages between them.
    Table,
    /// browser_eval's code runs in the page; its result is asked for until it is there.
    Evaluating,
}

/// A table read in rounds (0.1.19): what the page script was last asked, and what comes next.
#[derive(Default)]
struct TableRun {
    stage: TableStage,
    /// Scroll rounds of a virtual list, and rounds in a row that brought no new row.
    rounds: u32,
    idle: u32,
    /// Next pages followed.
    turns: u32,
    /// When to ask the page next (a scroll or a Next settles first); `None` while an answer is awaited.
    next_at: Option<Instant>,
    /// When the last Next was clicked.
    turned: Option<Instant>,
    /// The rows read so far, for a Next that loads a new page.
    carry: Option<Value>,
}

#[derive(Default, Clone, Copy, PartialEq, Eq)]
enum TableStage {
    #[default]
    Collect,
    Turn,
    Finish,
}

struct Job {
    id: u64,
    command: Command,
    phase: Phase,
    question: Option<Question>,
    /// Since when the current phase waits.
    since: Instant,
    result: Map<String, Value>,
    /// Where the agent pointed, in CSS pixels of the page.
    point: Option<(f64, f64)>,
    /// The page's size in CSS pixels.
    size: (f64, f64),
    /// The step's picture is the screenshot for the model.
    screenshot: bool,
    /// Windows clicks and types through the DevTools protocol (trusted input), while the panel shows the tab; with the
    /// panel hidden the page script does it (a hidden page paints no frames, and input that needs one would stall).
    trusted: bool,
    /// browser_wait_for: what the page still misses.
    waiting: String,
    /// The file field of an upload (`data-orbit-upload`), and the file for it.
    upload: Option<(String, PathBuf)>,
    /// The step of the upload's DevTools calls.
    cdp_step: u8,
    table: TableRun,
    /// When the page was last asked something (a table read takes many rounds).
    since_answer: Instant,
    /// A read-only step of a routine with browser access on one of its sites: no question (0.1.21).
    unattended: bool,
}

/// A file the agent's tab downloaded (the driver said yes in Windows' question), for browser_downloads.
struct Download {
    /// The thread (conversation and root message) it was downloaded in.
    run: String,
    name: String,
    path: PathBuf,
    size: u64,
}

pub struct Runner {
    queue: VecDeque<Command>,
    job: Option<Job>,
    consent: Consent,
    taken: bool,
    next: u64,
    /// The agent and run the bar shows, until Stop or the agent's tab closes.
    shown: Option<(String, String, String)>,
    pub guard: Rc<RefCell<Guard>>,
    sink: Sink,
    /// The address the agent last opened: an error page has none of its own.
    last_url: String,
    /// When the last step ended: between steps the agent still works (its model thinks).
    last_step: Option<Instant>,
    /// What happened beside the steps (dialogs, new tabs, downloads): the next result tells the agent.
    notes: Vec<String>,
    /// The HTTP status of the agent page's last load, and its newest popup: for the diagnosis of a step that stalls.
    last_status: u16,
    popup: Option<String>,
    downloads: Vec<Download>,
    /// Agent tabs the person had control of: no browser_eval there (they may have typed a password).
    touched: std::collections::HashSet<u32>,
    /// The bar shows a routine's unattended run ("… is using your browser").
    shown_routine: bool,
}

/// What a runner step needs of the app.
pub struct Env<'a> {
    pub window: &'a Window,
    /// The Orbit page, which posts the results.
    pub orbit: &'a WebView,
    pub panel: &'a mut Panel,
}

/// The agent's tab saves passwords only while the person has control ("Save passwords" on): never while the agent
/// drives it.
fn agent_saves_passwords(env: &Env, taken: bool) {
    env.panel.set_agent_password_saving(taken);
}

impl Runner {
    pub fn new(sink: Sink, orbit_host: &str) -> Runner {
        let guard = Rc::new(RefCell::new(Guard { orbit: orbit_host.to_owned(), ..Guard::default() }));
        Runner {
            queue: VecDeque::new(),
            job: None,
            consent: Consent::default(),
            taken: false,
            next: 0,
            shown: None,
            guard,
            sink,
            last_url: String::new(),
            last_step: None,
            notes: Vec::new(),
            last_status: 0,
            popup: None,
            downloads: Vec::new(),
            touched: std::collections::HashSet::new(),
            shown_routine: false,
        }
    }

    /// A command from the Orbit page.
    pub fn command(&mut self, command: Command, env: &mut Env) {
        diagnostics::log(&format!("agent browser: {} asked", step_name(&command.tool)));
        if self.queue.len() >= 20 {
            return post(env.orbit, &command.id, agent::refused("Too many browser steps at once."));
        }
        self.queue.push_back(command);
        self.pump(env);
    }

    /// Starts the next command when none runs.
    fn pump(&mut self, env: &mut Env) {
        while self.job.is_none() {
            let Some(command) = self.queue.pop_front() else { break };
            if self.taken {
                post(env.orbit, &command.id, agent::refused("The driver has taken control of the browser. Wait until they give it back, then take a new snapshot."));
                continue;
            }
            self.next += 1;
            let job = Job {
                id: self.next,
                command,
                phase: Phase::Asking,
                question: None,
                since: Instant::now(),
                result: Map::new(),
                point: None,
                size: (0.0, 0.0),
                screenshot: false,
                trusted: false,
                waiting: String::new(),
                upload: None,
                cdp_step: 0,
                table: TableRun::default(),
                since_answer: Instant::now(),
                unattended: false,
            };
            self.job = Some(job);
            self.consent_step(env);
        }
        self.bar(env);
    }

    fn consent_step(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        // a routine's read-only step on one of its granted sites goes without a question
        if job.command.routine.is_some() && agent::unattended(&job.command.tool) {
            let site = match job.command.tool.url() {
                Some(url) => agent::site(url),
                None => env.panel.agent_url().and_then(|u| agent::site(&u)),
            };
            job.unattended = site.is_some_and(|site| agent::granted(&site, &job.command));
            if job.unattended {
                return self.act(env);
            }
        }
        match self.consent.state(&job.command.run, Instant::now()) {
            RunState::Allowed => self.site_step(env),
            RunState::Denied => self.finish(env, agent::refused(STOPPED)),
            RunState::Unknown => self.ask_run(env),
        }
    }

    /// The run's question, unless the driver chose Never ask or Always allow for this agent.
    fn ask_run(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        if job.command.never_ask || job.command.runs_allowed {
            self.consent.answer(&job.command.run, true, Instant::now());
            return self.site_step(env);
        }
        self.ask(env, Question::Run)
    }

    /// The usual consent, without the routine's grant.
    fn consent_ask(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        match self.consent.state(&job.command.run, Instant::now()) {
            RunState::Allowed => self.site_step(env),
            RunState::Denied => self.finish(env, agent::refused(STOPPED)),
            RunState::Unknown => self.ask_run(env),
        }
    }

    fn site_step(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        if let Some(url) = job.command.tool.url() {
            let host = agent::site(url).unwrap_or_default();
            let sites = self.consent.sites(&job.command.run);
            let orbit = self.guard.borrow().orbit.clone();
            let decision = agent::gate(&host, &job.command, &sites, &orbit);
            match decision {
                Gate::Go => {}
                Gate::Ask => return self.ask(env, Question::Site(host)),
                Gate::Refuse(why) => return self.finish(env, agent::refused(&why)),
            }
        }
        self.act(env);
    }

    fn ask(&mut self, env: &mut Env, question: Question) {
        let Some(job) = &mut self.job else { return };
        // 0.1.31: the question is an approval card in the chat (with Always allow), answered from any device and with
        // no deadline here: the step ends with status "ask", and the call after the driver's yes names it in
        // `approved`. Never ask also lets a Drive upload go. Only choosing a file of the PC stays in the bar.
        if job.command.chat || job.command.never_ask {
            let host = job.command.tool.url().map(str::to_owned).or_else(|| env.panel.agent_url()).and_then(|u| agent::site(&u)).unwrap_or_default();
            let orbit = self.guard.borrow().orbit.clone();
            let new_site = job.command.tool.url().is_some() && agent::gate(&host, &job.command, &self.consent.sites(&job.command.run), &orbit) == Gate::Ask;
            if let Some(card) = question.ask(&host, new_site) {
                if job.command.never_ask || card["key"].as_str() == Some(job.command.approved.as_str()) {
                    diagnostics::log("agent browser: allowed in the chat");
                    job.phase = Phase::Asking;
                    job.question = Some(question.clone());
                    return self.answer(question.yes(), env);
                }
                if job.command.chat {
                    diagnostics::log("agent browser: asking in the chat");
                    return self.finish(env, json!({ "status": "ask", "ask": card }));
                }
            }
        }
        let Some(job) = &mut self.job else { return };
        job.phase = Phase::Asking;
        job.question = Some(question);
        job.since = Instant::now();
        // the question is in the panel's agent bar: the panel shows, also when the person hid it
        env.panel.reveal();
        crate::shell::show_window(env.window);
        tick_later(&self.sink, job.id, Duration::from_secs(1));
        self.bar(env);
    }

    /// A button of the agent bar.
    pub fn answer(&mut self, answer: &str, env: &mut Env) {
        match answer {
            "take" => {
                self.taken = true;
                // the person may be in another tab: the agent's comes to the front for them (0.1.30)
                env.panel.show_agent();
                self.touched.extend(env.panel.agent_tab());
                agent_saves_passwords(env, true);
            }
            "give" => {
                self.taken = false;
                agent_saves_passwords(env, false);
            }
            "stop" => return self.stop(env),
            _ => {
                let Some(job) = &mut self.job else { return };
                let (Phase::Asking, Some(question)) = (job.phase, job.question.clone()) else { return };
                job.question = None;
                let run = job.command.run.clone();
                match (question, answer) {
                    (Question::Run, "allow" | "always") => {
                        diagnostics::log("agent browser: run allowed");
                        if answer == "always" {
                            job.result.insert("always_allow_runs".into(), Value::Bool(true));
                            job.command.runs_allowed = true;
                        }
                        self.consent.answer(&run, true, Instant::now());
                        self.site_step(env);
                    }
                    (Question::Run, _) => {
                        diagnostics::log("agent browser: run denied");
                        self.consent.answer(&run, false, Instant::now());
                        self.finish(env, agent::refused("The driver did not allow the browser for this task."));
                    }
                    (Question::Site(host), "once" | "always") => {
                        self.consent.allow_site(&run, &host);
                        if answer == "always" {
                            job.result.insert("always_allow".into(), Value::String(host.clone()));
                            job.command.allow.push(host);
                        }
                        self.act(env);
                    }
                    (Question::Site(host), _) => self.finish(env, agent::refused(&format!("The driver did not allow {host}."))),
                    (Question::Upload { site, drive_file: None }, "choose") => match choose_file(env.window, &job.command.agent, &site) {
                        Some(path) => self.set_files(env, path),
                        None => self.finish(env, agent::refused("The driver did not choose a file.")),
                    },
                    (Question::Upload { drive_file: Some(_), .. }, "allow") => {
                        let Tool::Upload { source: UploadSource::Drive { url, name }, .. } = job.command.tool.clone() else { return };
                        job.phase = Phase::Fetching;
                        job.since = Instant::now();
                        fetch(url, name, job.id, self.sink.clone());
                        tick_later(&self.sink, job.id, Duration::from_secs(1));
                    }
                    (Question::Upload { .. }, _) => self.finish(env, agent::refused("The driver did not allow the upload.")),
                    (Question::ReadDownload(name), "allow") => {
                        let run = thread_of(&job.command.run).to_owned();
                        let result = self.read_download(&run, &name);
                        self.finish(env, result);
                    }
                    (Question::ReadDownload(name), _) => self.finish(env, agent::refused(&format!("The driver did not allow reading {name}."))),
                    (Question::Eval { site, .. }, "allow" | "always") => {
                        if answer == "always" && !site.is_empty() {
                            job.result.insert("always_allow_eval".into(), Value::String(site.clone()));
                            job.command.eval_sites.push(site);
                        }
                        self.run_code(env)
                    }
                    (Question::Eval { .. }, _) => self.finish(env, agent::refused("The driver did not let the code run.")),
                }
            }
        }
        self.bar(env);
    }

    /// Stop: the run's commands are refused until its next run; the agent bar goes.
    fn stop(&mut self, env: &mut Env) {
        diagnostics::log("agent browser: stopped by the driver");
        self.taken = false;
        if let Some((run, ..)) = self.shown.take() {
            self.consent.answer(&run, false, Instant::now());
        }
        if self.job.is_some() {
            self.finish(env, agent::refused(STOPPED));
        }
        for command in self.queue.drain(..) {
            post(env.orbit, &command.id, agent::refused(STOPPED));
        }
        self.guard.borrow_mut().active = false;
        self.shown = None;
        self.bar(env);
    }

    /// Runs the step in the agent's tab.
    fn act(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        job.phase = Phase::Acting;
        job.since = Instant::now();
        // the bar shows the run while its steps run (not for a refused command)
        // a routine's unattended step: "Routine “Morning check” is using your browser"
        let who = match (&job.command.routine, job.unattended) {
            (Some(routine), true) => format!("Routine “{}”", routine.name),
            _ => job.command.agent.clone(),
        };
        self.shown_routine = job.unattended;
        let shown = Some((job.command.run.clone(), who, job.command.label.clone()));
        {
            let mut guard = self.guard.borrow_mut();
            guard.active = true;
            guard.command = Some(job.command.clone());
            guard.sites = self.consent.sites(&job.command.run);
            if job.unattended {
                guard.sites.extend(job.command.routine.iter().flat_map(|r| r.sites.iter().cloned()));
            }
            guard.blocked = None;
        }
        let id = job.id;
        let tool = job.command.tool.clone();
        // the agent's tab paints also behind another tab or with the panel hidden (`Panel::park_agent`, 0.1.30)
        job.trusted = cfg!(windows);
        let trusted = job.trusted;
        if let Tool::Open(url) | Tool::Navigate(url) = &tool {
            self.shown = shown;
            self.last_url = url.clone();
            env.panel.open_agent(env.window, url, self.guard.clone());
            agent_saves_passwords(env, false);
            return self.settle(env);
        }
        env.panel.front_agent();
        let Some(view) = env.panel.agent_view() else {
            return self.finish(env, agent::refused("Open a page first with browser_open."));
        };
        // a tab behind another is not the focused one: the page still behaves as focused (focus, typing, :focus)
        #[cfg(windows)]
        let _ = crate::control::call(view, "Emulation.setFocusEmulationEnabled", &json!({ "enabled": true }), |_| {});
        self.shown = shown;
        let sink = self.sink.clone();
        let page = |op: &str, args: Value| page_step(&sink, view, id, op, args);
        let Some(job) = &mut self.job else { return };
        match tool {
            Tool::Snapshot { all } => page("snapshot", json!({ "all": all })),
            Tool::Extract(target) => page("extract", json!({ "ref": target })),
            Tool::Scroll { up } => page("scroll", json!({ "direction": if up { "up" } else { "down" } })),
            Tool::Screenshot => page("info", json!({})),
            // a routine's click: links, tabs and page controls only (the page checks; else it asks as usual)
            Tool::Click(target) => page(if trusted { "locate" } else { "click" }, json!({ "ref": target, "readonly": job.unattended })),
            Tool::Type { target, text, submit } => {
                if trusted {
                    page("focus", json!({ "ref": target }))
                } else {
                    page("type", json!({ "ref": target, "text": text, "submit": submit }))
                }
            }
            Tool::Select { target, value } => page("select", json!({ "ref": target, "value": value })),
            Tool::Back => {
                let _ = view.go_back();
                return self.settle(env);
            }
            Tool::Close => {
                env.panel.close_agent();
                self.guard.borrow_mut().active = false;
                if env.panel.agent_view().is_none() {
                    self.shown = None;
                }
                return self.finish(env, json!({ "status": "ok" }));
            }
            Tool::WaitFor { .. } => {
                job.phase = Phase::Waiting;
                return self.wait_step(env);
            }
            Tool::Tabs(action) => {
                let done = match action {
                    TabsAction::List => true,
                    TabsAction::Switch(tab) => env.panel.switch_agent(tab),
                    TabsAction::Close(tab) => env.panel.close_agent_tab(tab),
                };
                if !done {
                    return self.finish(env, agent::refused("No such tab of yours: browser_tabs with action \"list\" lists your tabs (never the driver's)."));
                }
                if env.panel.agent_view().is_none() {
                    self.shown = None;
                }
                let list = env.panel.agent_tab_list();
                let current = list.iter().find(|t| t["current"] == true).cloned().unwrap_or_default();
                let text = serde_json::to_string_pretty(&list).unwrap_or_default();
                return match action {
                    TabsAction::Switch(_) => {
                        job.result.insert("text".into(), Value::String(text));
                        self.settle(env)
                    }
                    _ => self.finish(env, json!({ "status": "ok", "text": text, "url": current["url"], "title": current["title"] })),
                };
            }
            Tool::Dialog { accept, text } => page("dialog", json!({ "accept": accept, "text": text })),
            Tool::Hover(target) => page(if trusted { "locate" } else { "hover" }, json!({ "ref": target })),
            Tool::DoubleClick(target) => page(if trusted { "locate" } else { "dblclick" }, json!({ "ref": target })),
            Tool::Press(keys) => page(if trusted { "focused" } else { "press" }, json!({ "key": keys.key, "ctrl": keys.ctrl, "shift": keys.shift, "alt": keys.alt, "meta": keys.meta })),
            Tool::Drag { from, to } => page("drag", json!({ "ref": from, "to": to })),
            Tool::ClickAt { x, y } => {
                if trusted {
                    #[cfg(windows)]
                    for (method, params) in crate::control::click_at_point(x, y) {
                        let _ = crate::control::call(view, method, &params, |_| {});
                    }
                    job.point = Some((x, y));
                    return self.settle(env);
                }
                page("click_at", json!({ "x": x, "y": y }))
            }
            Tool::Upload { target, .. } => {
                if !cfg!(windows) {
                    return self.finish(env, agent::refused("File uploads work in the Orbit desktop app for Windows only."));
                }
                page("mark_upload", json!({ "ref": target }))
            }
            Tool::Downloads(read) => return self.downloads_step(env, read),
            Tool::NetworkRequests { .. } | Tool::NetworkResponse(_) | Tool::Eval(_) => {
                let site = env.panel.agent_url().and_then(|u| agent::site(&u)).unwrap_or_default();
                if !agent::reads_data(&site, &job.command) {
                    let why = format!("The driver has not let agents read {}'s data: they turn on \"Let agents read this site's data responses\" for it in Settings → Agentic → You → Your Orbit browser. Meanwhile use browser_extract_table or browser_extract.", if site.is_empty() { "this page" } else { &site });
                    return self.finish(env, agent::refused(&why));
                }
                match &tool {
                    Tool::NetworkRequests { filter, limit } => page("requests", json!({ "filter": filter, "limit": limit })),
                    Tool::NetworkResponse(request) => page("response", json!({ "id": request })),
                    _ if env.panel.agent_tab().is_some_and(|tab| self.touched.contains(&tab)) => {
                        return self.finish(env, agent::refused("The driver had control of this tab (they may have typed a password there): browser_eval is off in it. Close this tab (browser_tabs close) and open the page again with browser_open, or use browser_extract_table or the network tools."));
                    }
                    _ => page("eval_check", json!({})),
                }
            }
            Tool::SaveOAuthClient { hosts, client_id_pattern, secret_pattern } => page("oauth_client", json!({ "hosts": hosts, "client_id_pattern": client_id_pattern, "secret_pattern": secret_pattern })),
            Tool::Console => page("console", json!({})),
            Tool::Inspect(target) => page("inspect", json!({ "ref": target })),
            Tool::Performance => page("performance", json!({})),
            Tool::ExtractTable(read) => {
                job.phase = Phase::Table;
                job.table.stage = TableStage::Collect;
                page("table", json!({ "reset": true, "ref": read.target, "index": read.index, "expand": read.expand, "scroll": read.scroll }));
                tick_later(&self.sink, id, Duration::from_millis(200));
                return;
            }
            Tool::Open(_) | Tool::Navigate(_) => unreachable!("handled above"),
        }
        tick_later(&self.sink, id, Duration::from_secs(1));
    }

    fn page(&self, view: &WebView, job: u64, op: &str, args: Value) {
        page_step(&self.sink, view, job, op, args);
    }

    /// browser_wait_for: asks the page whether its conditions hold, every 300 ms until its time is up.
    fn wait_step(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        let Tool::WaitFor { target, text, state, timeout_ms } = job.command.tool.clone() else { return };
        let id = job.id;
        if job.since.elapsed() >= Duration::from_millis(timeout_ms) {
            let missing = if job.waiting.is_empty() { "the page did not answer".to_owned() } else { format!("still missing: {}", job.waiting) };
            let why = format!("Waited {} s, {missing}. {}", timeout_ms / 1000, self.diagnosis(env));
            return self.finish(env, agent::failed(&why));
        }
        tick_later(&self.sink, id, Duration::from_millis(300));
        if state.is_some() && env.panel.agent_loading() {
            job.waiting = "the page loaded".into();
            return;
        }
        let state = state.map(|s| if s == WaitState::Idle { "idle" } else { "load" });
        match env.panel.agent_view() {
            Some(view) => self.page(view, id, "wait", json!({ "ref": target, "text": text, "state": state })),
            None => self.finish(env, agent::failed("The agent's tab is closed.")),
        }
    }

    /// browser_eval after the driver's yes: the code runs as the body of an async function in the page (scripts the app
    /// injects are not bound by the page's CSP); its value is read in rounds (`eval_result`).
    fn run_code(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        let Tool::Eval(code) = job.command.tool.clone() else { return };
        let Some(view) = env.panel.agent_view() else {
            return self.finish(env, agent::failed("The agent's tab is closed."));
        };
        diagnostics::log("agent browser: the driver let JavaScript run");
        job.phase = Phase::Evaluating;
        job.since = Instant::now();
        let id = job.id;
        // first a "does not parse" result: code that does not parse runs nothing of the second script
        let _ = view.evaluate_script("window[Symbol.for('orbit.agent.eval')] = { done: true, error: 'SyntaxError: the code does not parse' }");
        let _ = view.evaluate_script(&eval_script(&code));
        tick_later(&self.sink, id, Duration::from_millis(300));
        self.bar(env);
    }

    /// An answer of a table round: read more (scroll), follow Next, or finish.
    fn table_answer(&mut self, answer: &Value, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        let Tool::ExtractTable(read) = job.command.tool.clone() else { return };
        let late = job.since.elapsed() >= TABLE_DEADLINE;
        let run = &mut job.table;
        match run.stage {
            TableStage::Finish => {
                let text = answer["text"].clone();
                return self.finish(env, json!({ "status": "ok", "text": text, "url": answer["url"], "title": answer["title"] }));
            }
            TableStage::Turn if answer["next"] == true => {
                run.turns += 1;
                run.carry = Some(answer["carry"].clone());
                run.turned = Some(Instant::now());
                run.next_at = Some(Instant::now() + Duration::from_millis(800));
                run.stage = TableStage::Collect;
                return;
            }
            TableStage::Turn => run.stage = TableStage::Finish,
            TableStage::Collect if answer["wait"] == true => {
                // rows opened: they render first
                run.next_at = Some(Instant::now() + Duration::from_millis(700));
                return;
            }
            TableStage::Collect => {
                let added = answer["added"].as_u64().unwrap_or(0);
                let total = answer["total"].as_u64().unwrap_or(0);
                run.idle = if added == 0 { run.idle + 1 } else { 0 };
                let full = total >= u64::from(read.max_rows);
                if read.scroll && answer["more"] == true && run.rounds < 60 && run.idle < 3 && !full && !late {
                    run.rounds += 1;
                    run.next_at = Some(Instant::now() + Duration::from_millis(400));
                    return;
                }
                run.stage = if run.turns + 1 < read.pages && answer["next"] == true && !full && !late { TableStage::Turn } else { TableStage::Finish };
            }
        }
        self.table_ask(env, &read);
    }

    /// Asks the page for the table's current stage.
    fn table_ask(&mut self, env: &mut Env, read: &TableRead) {
        let Some(job) = &mut self.job else { return };
        job.since_answer = Instant::now();
        let run = &mut job.table;
        run.next_at = None;
        let args = match run.stage {
            TableStage::Collect => json!({ "scroll": read.scroll, "carry": run.carry.take() }),
            TableStage::Turn => json!({ "turn": true }),
            TableStage::Finish => json!({ "finish": true, "csv": read.csv, "max_rows": read.max_rows }),
        };
        let id = job.id;
        match env.panel.agent_view() {
            Some(view) => self.page(view, id, "table", args),
            None => self.finish(env, agent::failed("The agent's tab is closed.")),
        }
    }

    /// The table's timer: the next round when it is due; a page that does not answer ends the step.
    fn table_tick(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        let Tool::ExtractTable(read) = job.command.tool.clone() else { return };
        let id = job.id;
        match job.table.next_at {
            None if job.since_answer.elapsed() >= PAGE_DEADLINE => {
                let why = format!("The page did not answer while reading the table. {}", self.diagnosis(env));
                return self.finish(env, agent::failed(&why));
            }
            None => {}
            // a Next that loads a page: wait for it (10 s at most)
            Some(_) if env.panel.agent_loading() && job.table.turned.is_some_and(|t| t.elapsed() < Duration::from_secs(10)) => {}
            Some(at) if Instant::now() >= at => self.table_ask(env, &read),
            Some(_) => {}
        }
        tick_later(&self.sink, id, Duration::from_millis(200));
    }

    /// What the agent's tab shows, for a step that did not finish.
    fn diagnosis(&self, env: &Env) -> String {
        let url = env.panel.agent_url();
        let url = url.map(|u| if agent::load_failed(&u) && !self.last_url.is_empty() { format!("{} (error page)", self.last_url) } else { u });
        agent::diagnosis(env.panel.agent_loading(), url.as_deref(), self.last_status, self.popup.as_deref())
    }

    /// The run's downloads, or one of them read (after the driver's yes).
    fn downloads_step(&mut self, env: &mut Env, read: Option<String>) {
        let Some(job) = &self.job else { return };
        let run = thread_of(&job.command.run).to_owned();
        let mine = self.downloads.iter().filter(|d| d.run == run);
        let Some(name) = read else {
            let list: Vec<Value> = mine.map(|d| json!({ "name": d.name, "size_bytes": d.size, "readable": agent::readable(&d.name).is_some() })).collect();
            let text = if list.is_empty() { "No downloads in this conversation yet.".to_owned() } else { serde_json::to_string_pretty(&list).unwrap_or_default() };
            return self.finish(env, json!({ "status": "ok", "text": text }));
        };
        if !self.downloads.iter().any(|d| d.run == run && d.name == name) {
            return self.finish(env, agent::refused("No download of this conversation has that name: browser_downloads without \"read\" lists them."));
        }
        if agent::readable(&name).is_none() {
            return self.finish(env, agent::refused("Orbit reads only text, CSV, JSON, PDF, Word (.docx) and Excel (.xlsx) downloads."));
        }
        if self.job.as_ref().is_some_and(|job| job.command.never_ask) {
            let run = thread_of(&run).to_owned();
            let result = self.read_download(&run, &name);
            return self.finish(env, result);
        }
        self.ask(env, Question::ReadDownload(name));
    }

    fn read_download(&self, run: &str, name: &str) -> Value {
        let Some(download) = self.downloads.iter().find(|d| d.run == run && d.name == name) else {
            return agent::failed("The download is gone.");
        };
        match agent::readable(name) {
            Some(Readable::Text) => match std::fs::read(&download.path) {
                Ok(bytes) => {
                    let text: String = String::from_utf8_lossy(&bytes[..bytes.len().min(MAX_READ)]).chars().take(50_000).collect();
                    json!({ "status": "ok", "text": text })
                }
                Err(_) => agent::failed("The download could not be read: it was moved or deleted."),
            },
            // Orbit's server reads PDF, Word and Excel (the same reader as for Drive files)
            Some(Readable::Document(mime)) if download.size <= MAX_DOCUMENT => match std::fs::read(&download.path) {
                Ok(bytes) => json!({ "status": "ok", "document": { "name": name, "mime": mime, "data": crate::control::base64(&bytes) } }),
                Err(_) => agent::failed("The download could not be read: it was moved or deleted."),
            },
            Some(Readable::Document(_)) => agent::refused("The file is larger than 1.4 MB: ask the driver to put it in Orbit Drive, then read it there."),
            None => agent::refused("Orbit cannot read that kind of file."),
        }
    }

    /// A download of a panel tab finished: the agent's ones are kept for browser_downloads (names and sizes only).
    pub fn downloaded(&mut self, tab: u32, path: Option<PathBuf>, ok: bool, env: &mut Env) {
        if !env.panel.is_agent_tab(tab) {
            return;
        }
        let Some(run) = self.guard.borrow().command.as_ref().map(|c| thread_of(&c.run).to_owned()) else { return };
        match path.filter(|_| ok) {
            Some(path) => {
                let name = path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
                let size = std::fs::metadata(&path).map(|m| m.len()).unwrap_or(0);
                self.notes.push(format!("Download finished: {name} ({size} bytes), saved in the driver's Downloads folder. browser_downloads reads it (the driver says yes)."));
                self.downloads.retain(|d| d.name != name || d.run != run);
                self.downloads.push(Download { run, name, path, size });
                if self.downloads.len() > 50 {
                    self.downloads.remove(0);
                }
            }
            None => self.notes.push("A download did not finish (the driver said no, or it failed).".into()),
        }
    }

    /// A page of the agent's tab opened a window: the agent follows it in a new tab, if the run may use that site.
    pub fn popup(&mut self, url: &str, env: &mut Env) {
        let command = self.guard.borrow().command.clone();
        let Some(command) = command else { return };
        let host = agent::site(url).unwrap_or_default();
        let orbit = self.guard.borrow().orbit.clone();
        if agent::gate(&host, &command, &self.consent.sites(&command.run), &orbit) != Gate::Go {
            self.notes.push(format!("The page opened a new window at {host}, which the driver has not allowed for this task: open it with browser_navigate to ask them."));
            return;
        }
        if env.panel.open_agent_popup(env.window, url, self.guard.clone()).is_some() {
            diagnostics::log("agent browser: a popup opened in a new agent tab");
            self.notes.push(format!("The page opened a new tab at {url}: you use it now (browser_tabs lists and switches your tabs)."));
            self.popup = Some(url.to_owned());
        }
    }

    /// The chosen file goes into the page's file field: DevTools finds the field by its mark, then sets the file.
    fn set_files(&mut self, env: &mut Env, path: PathBuf) {
        let Some(job) = &mut self.job else { return };
        let Some((token, _)) = job.upload.take() else { return };
        job.upload = Some((token, path));
        job.phase = Phase::Uploading;
        job.since = Instant::now();
        job.cdp_step = 0;
        let id = job.id;
        tick_later(&self.sink, id, Duration::from_secs(1));
        self.cdp_call(env, "DOM.getDocument", json!({ "depth": 0 }));
    }

    fn cdp_call(&mut self, env: &mut Env, method: &str, params: Value) {
        let Some(job) = &self.job else { return };
        let (id, sink) = (job.id, self.sink.clone());
        #[cfg(windows)]
        if let Some(view) = env.panel.agent_view() {
            let done = sink.clone();
            if crate::control::call(view, method, &params, move |answer| done(AgentEvent::Cdp { job: id, answer: answer.ok() })).is_ok() {
                return;
            }
        }
        let _ = (env, method, params);
        sink(AgentEvent::Cdp { job: id, answer: None });
    }

    fn cdp_answer(&mut self, answer: Option<String>, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        if job.phase != Phase::Uploading {
            return;
        }
        let value = answer.and_then(|text| serde_json::from_str::<Value>(&text).ok());
        let Some((token, path)) = job.upload.clone() else { return };
        job.cdp_step += 1;
        match (job.cdp_step, value) {
            (1, Some(v)) if v["root"]["nodeId"].is_u64() => {
                let root = v["root"]["nodeId"].clone();
                self.cdp_call(env, "DOM.querySelector", json!({ "nodeId": root, "selector": format!("[data-orbit-upload=\"{token}\"]") }));
            }
            (2, Some(v)) if v["nodeId"].as_u64().is_some_and(|n| n > 0) => {
                let node = v["nodeId"].clone();
                self.cdp_call(env, "DOM.setFileInputFiles", json!({ "files": [path.to_string_lossy()], "nodeId": node }));
            }
            (3, Some(_)) => {
                let name = path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
                diagnostics::log("agent browser: a file was uploaded");
                job.result.insert("text".into(), Value::String(format!("The file field now has {name}. Submit the form if the task needs it.")));
                self.settle(env)
            }
            (2, Some(_)) => self.finish(env, agent::failed("The file field is gone (the page changed): take a new snapshot.")),
            _ => self.finish(env, agent::failed("The file could not be put into the field.")),
        }
    }

    /// An answer of the web views or a timer.
    pub fn event(&mut self, event: AgentEvent, env: &mut Env) {
        let id = match &event {
            AgentEvent::Page { job, .. } | AgentEvent::Tick { job } | AgentEvent::Shot { job, .. } | AgentEvent::Fetched { job, .. } | AgentEvent::Cdp { job, .. } => *job,
        };
        if self.job.as_ref().is_none_or(|j| j.id != id) {
            return;
        }
        match event {
            AgentEvent::Page { json, .. } => self.page_answer(&json, env),
            AgentEvent::Tick { .. } => self.tick(env),
            AgentEvent::Shot { jpeg, .. } => self.shot(jpeg, env),
            AgentEvent::Cdp { answer, .. } => self.cdp_answer(answer, env),
            AgentEvent::Fetched { path, .. } => match (self.job.as_ref().map(|j| j.phase), path) {
                (Some(Phase::Fetching), Some(path)) => self.set_files(env, path),
                (Some(Phase::Fetching), None) => self.finish(env, agent::failed("The Drive file did not download to this PC.")),
                _ => {}
            },
        }
    }

    fn page_answer(&mut self, raw: &str, env: &mut Env) {
        if self.job.is_none() {
            return;
        }
        let Some(answer) = agent::page_answer(raw) else {
            let why = format!("The page did not answer the step. {}", self.diagnosis(env));
            return self.finish(env, agent::failed(&why));
        };
        // what happened beside the step: the page's dialogs, its HTTP status
        for dialog in answer["dialogs"].as_array().into_iter().flatten() {
            self.notes.push(format!(
                "The page showed a {} dialog: {} → {}.",
                dialog["type"].as_str().unwrap_or("?"),
                serde_json::to_string(&dialog["message"]).unwrap_or_default(),
                dialog["answer"].as_str().unwrap_or("?")
            ));
        }
        if let Some(status) = answer["status"].as_u64().filter(|s| *s > 0) {
            self.last_status = u16::try_from(status).unwrap_or(0);
        }
        let Some(job) = &mut self.job else { return };
        if let Some(error) = answer["error"].as_str() {
            return self.finish(env, agent::failed(error));
        }
        // a routine's click on something that may change the page: the driver answers as usual
        if job.unattended && job.phase == Phase::Acting && answer["blocked"].is_string() {
            diagnostics::log("agent browser: a routine's click needs the driver");
            job.unattended = false;
            return self.consent_ask(env);
        }
        job.size = (answer["w"].as_f64().unwrap_or(0.0), answer["h"].as_f64().unwrap_or(0.0));
        for key in ["url", "title", "text"] {
            if let Some(value) = answer.get(key) {
                job.result.insert(key.into(), value.clone());
            }
        }
        if let (Some(x), Some(y)) = (answer["x"].as_f64(), answer["y"].as_f64()) {
            job.point = Some((x, y));
        }
        // WebView2's own error page: the address that failed and a plain title, never "chromewebdata".
        if answer["url"].as_str().is_some_and(agent::load_failed) {
            let tab = env.panel.agent_url().filter(|u| !agent::load_failed(u)).unwrap_or_else(|| self.last_url.clone());
            job.result.insert("url".into(), Value::String(tab));
            job.result.insert("title".into(), Value::String("Page could not load".into()));
            if job.result.contains_key("text") {
                job.result.insert("text".into(), Value::String("The page could not load: the site was not found, or it did not answer.".into()));
            }
        }
        match job.phase {
            Phase::Acting => {}
            Phase::Info => return self.picture(env),
            Phase::Masking => return self.capture_now(env),
            Phase::Table => return self.table_answer(&answer, env),
            Phase::Evaluating => {
                if answer["done"] != true {
                    return;
                }
                return match answer["error"].as_str() {
                    Some(error) => self.finish(env, agent::failed(error)),
                    None => self.finish(env, json!({ "status": "ok", "text": answer["text"], "url": answer["url"], "title": answer["title"] })),
                };
            }
            Phase::Waiting => {
                if answer["met"].as_bool() == Some(true) {
                    let text = format!("Done after {:.1} s.", job.since.elapsed().as_secs_f64());
                    return self.finish(env, json!({ "status": "ok", "text": text, "url": answer["url"], "title": answer["title"] }));
                }
                job.waiting = answer["waiting"].as_str().unwrap_or_default().to_owned();
                return;
            }
            _ => return,
        }
        // The step's own work, after the page script found the element.
        let tool = job.command.tool.clone();
        if let Some(kind) = answer["secret"].as_str().filter(|k| !k.is_empty())
            && matches!(tool, Tool::Type { .. } | Tool::Press(_))
        {
            diagnostics::log(&format!("agent browser: typing into a {kind} field refused"));
            return self.finish(env, agent::refused(&format!("That is a {kind} field: agents never type there. Ask the driver to type it (Take control in the Orbit browser), then continue.")));
        }
        #[cfg(windows)]
        if let (true, Some(view)) = (job.trusted, env.panel.agent_view()) {
            match &tool {
                Tool::Click(_) => {
                    if let Some((x, y)) = job.point {
                        for (method, params) in crate::control::click_at_point(x, y) {
                            let _ = crate::control::call(view, method, &params, |_| {});
                        }
                    }
                }
                Tool::Type { text, submit, .. } => {
                    let _ = crate::control::call(view, "Input.insertText", &json!({ "text": text }), |_| {});
                    if *submit {
                        for (method, params) in crate::control::enter_key() {
                            let _ = crate::control::call(view, method, &params, |_| {});
                        }
                    }
                }
                Tool::Hover(_) | Tool::DoubleClick(_) => {
                    if let Some((x, y)) = job.point {
                        let events = if matches!(tool, Tool::Hover(_)) { crate::control::move_to(x, y) } else { crate::control::double_click_at(x, y) };
                        for (method, params) in events {
                            let _ = crate::control::call(view, method, &params, |_| {});
                        }
                    }
                }
                Tool::Press(keys) => {
                    for (method, params) in crate::control::key_events(keys) {
                        let _ = crate::control::call(view, method, &params, |_| {});
                    }
                }
                _ => {}
            }
        }
        match tool {
            Tool::Screenshot => {
                job.screenshot = true;
                self.picture(env)
            }
            Tool::Upload { source, .. } => {
                let (Some(token), Some(site)) = (answer["token"].as_str(), answer["site"].as_str()) else {
                    return self.finish(env, agent::failed("The page did not mark the file field."));
                };
                job.upload = Some((token.to_owned(), PathBuf::new()));
                let drive_file = match source {
                    UploadSource::Pc => None,
                    UploadSource::Drive { name, .. } => Some(name),
                };
                self.ask(env, Question::Upload { site: site.to_owned(), drive_file })
            }
            Tool::Eval(code) => {
                if answer["filled"] == true {
                    return self.finish(env, agent::refused("A password field on this page has a value (the driver typed it or the browser filled it): browser_eval is off here."));
                }
                let site = agent::site(answer["url"].as_str().unwrap_or_default()).unwrap_or_default();
                if job.command.never_ask || (!site.is_empty() && job.command.eval_sites.contains(&site)) {
                    return self.run_code(env);
                }
                self.ask(env, Question::Eval { site, code })
            }
            // read-only DevTools steps, network data and the dialog answer: no picture
            Tool::Console | Tool::Inspect(_) | Tool::Performance | Tool::NetworkRequests { .. } | Tool::NetworkResponse(_) => {
                self.finish(env, json!({ "status": "ok", "text": answer["text"], "url": answer["url"], "title": answer["title"] }))
            }
            // the client goes to Orbit only (it saves it; the agent never gets it), never into the text
            Tool::SaveOAuthClient { .. } => self.finish(env, json!({ "status": "ok", "url": answer["url"], "title": answer["title"], "capture": { "client_id": answer["client_id"], "client_secret": answer["client_secret"] } })),
            Tool::Dialog { accept, .. } => {
                let text = format!("The page's next confirm or prompt dialog will be {}.", if accept { "accepted" } else { "dismissed" });
                self.finish(env, json!({ "status": "ok", "text": text, "url": answer["url"], "title": answer["title"] }))
            }
            Tool::Click(_) | Tool::Type { .. } | Tool::Select { .. } | Tool::Hover(_) | Tool::DoubleClick(_) | Tool::Press(_) | Tool::Drag { .. } | Tool::ClickAt { .. } => self.settle(env),
            _ => self.picture(env),
        }
    }

    /// Waits for the page to load after a step, then reads its address and size.
    fn settle(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        job.phase = Phase::Settling;
        job.since = Instant::now();
        let id = job.id;
        tick_later(&self.sink, id, Duration::from_millis(500));
        self.bar(env);
    }

    fn tick(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        let waited = job.since.elapsed();
        match job.phase {
            Phase::Asking if waited >= QUESTION_DEADLINE => {
                job.question = None;
                self.finish(env, agent::refused("The driver did not answer the question in the Orbit browser."))
            }
            Phase::Settling if env.panel.agent_loading() && waited < SETTLE => tick_later(&self.sink, job.id, Duration::from_millis(300)),
            Phase::Settling => {
                let blocked = self.guard.borrow_mut().blocked.take();
                if let Some(host) = blocked {
                    return self.finish(env, agent::refused(&format!("The step leads to {host}, which the driver has not allowed for this task. Open it with browser_navigate to ask them.")));
                }
                job.phase = Phase::Info;
                job.since = Instant::now();
                let id = job.id;
                match env.panel.agent_view() {
                    Some(view) => {
                        self.page(view, id, "info", json!({}));
                        tick_later(&self.sink, id, Duration::from_secs(1));
                    }
                    None => self.finish(env, agent::failed("The agent's tab is closed.")),
                }
            }
            Phase::Waiting => self.wait_step(env),
            Phase::Table => self.table_tick(env),
            Phase::Evaluating if waited >= EVAL_DEADLINE => self.finish(env, agent::failed("The code did not finish in 20 s.")),
            Phase::Evaluating => {
                let id = job.id;
                tick_later(&self.sink, id, Duration::from_millis(300));
                match env.panel.agent_view() {
                    Some(view) => self.page(view, id, "eval_result", json!({})),
                    None => self.finish(env, agent::failed("The agent's tab is closed.")),
                }
            }
            Phase::Fetching if waited >= FETCH_DEADLINE => self.finish(env, agent::failed("The Drive file did not download in time.")),
            Phase::Acting | Phase::Info | Phase::Masking | Phase::Picture | Phase::Uploading if waited >= PAGE_DEADLINE => {
                let why = format!("The step did not finish in {} s. {}", PAGE_DEADLINE.as_secs(), self.diagnosis(env));
                self.finish(env, agent::failed(&why))
            }
            Phase::Asking | Phase::Acting | Phase::Info | Phase::Masking | Phase::Picture | Phase::Uploading | Phase::Fetching => tick_later(&self.sink, job.id, Duration::from_secs(1)),
        }
    }

    /// Takes the picture of the agent's tab: password and payment fields masked first. Also behind another tab or with
    /// the panel hidden: the tab paints off the window (0.1.30; before, a screenshot was refused: "The driver hid the
    /// Orbit browser", David 2026-12-24).
    fn picture(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        job.phase = Phase::Masking;
        job.since = Instant::now();
        let id = job.id;
        match env.panel.agent_view() {
            Some(view) => self.page(view, id, "mask", json!({})),
            None => self.finish(env, agent::failed("The agent's tab is closed.")),
        }
    }

    fn capture_now(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        job.phase = Phase::Picture;
        job.since = Instant::now();
        let (width, quality) = if job.screenshot { SCREENSHOT } else { FRAME };
        let (id, size) = (job.id, job.size);
        match env.panel.agent_view() {
            Some(view) => capture(view, id, size, width, quality, self.sink.clone()),
            None => self.shot(None, env),
        }
    }

    fn shot(&mut self, jpeg: Option<String>, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        if job.phase != Phase::Picture {
            return;
        }
        // the fields look as before again
        if let Some(view) = env.panel.agent_view() {
            let _ = view.evaluate_script(&agent::script("unmask", &json!({})));
        }
        if let Some(jpeg) = jpeg {
            if job.screenshot {
                job.result.insert("image".into(), Value::String(jpeg.clone()));
            }
            job.result.insert("frame".into(), Value::String(jpeg));
        }
        if let (Some((x, y)), (w, h)) = (job.point, job.size)
            && w > 0.0
            && h > 0.0
        {
            job.result.insert("pointer".into(), json!({ "x": (x / w).clamp(0.0, 1.0), "y": (y / h).clamp(0.0, 1.0) }));
        }
        let mut result = std::mem::take(&mut job.result);
        result.insert("status".into(), Value::String("ok".into()));
        self.finish(env, Value::Object(result));
    }

    /// Sends the step's result to the Orbit page and starts the next command.
    fn finish(&mut self, env: &mut Env, mut result: Value) {
        let Some(job) = self.job.take() else { return };
        self.last_step = Some(Instant::now());
        // An "Always allow" counts also when the step then failed.
        for key in ["always_allow", "always_allow_runs", "always_allow_eval"] {
            if let (Some(value), Some(object)) = (job.result.get(key), result.as_object_mut()) {
                object.insert(key.into(), value.clone());
            }
        }
        // a step without its own page answer still says where the agent's tab is
        if let (Some(object), Some(url)) = (result.as_object_mut(), env.panel.agent_url())
            && object.get("status").and_then(Value::as_str) == Some("ok")
            && object.get("url").and_then(Value::as_str).is_none_or(str::is_empty)
        {
            object.insert("url".into(), Value::String(url));
        }
        // dialogs, new tabs and downloads since the last result
        if let (false, Some(object)) = (self.notes.is_empty(), result.as_object_mut()) {
            object.insert("notes".into(), json!(std::mem::take(&mut self.notes)));
        }
        self.guard.borrow_mut().active = false;
        diagnostics::log(&format!("agent browser: {:?} {}", step_name(&job.command.tool), result["status"].as_str().unwrap_or("?")));
        post(env.orbit, &job.command.id, result);
        self.pump(env);
    }

    /// The agent bar above the agent's tab: who uses it and the step, or a question; Take control / Give back; Stop.
    fn bar(&self, env: &mut Env) {
        let question = self.job.as_ref().and_then(|j| j.question.as_ref().map(|q| (q, j.command.agent.as_str())));
        let bar = match (question, &self.shown) {
            (Some((question, agent)), _) => Some(json!({
                "agent": agent,
                "question": question.text(agent),
                "code": question.code(),
                "buttons": question.buttons().iter().map(|(answer, label)| json!({ "answer": answer, "label": label })).collect::<Vec<_>>(),
            })),
            (None, Some((_, agent, step))) => Some(json!({ "agent": agent, "step": step, "taken": self.taken, "working": self.job.is_some(), "routine": self.shown_routine })),
            (None, None) => None,
        };
        env.panel.set_agent_bar(bar);
    }

    /// The agent working in the browser, for the Orbit page's "still working" note while the panel is hidden.
    pub fn working(&self) -> Option<&str> {
        let recent = self.last_step.is_some_and(|at| at.elapsed() < Duration::from_secs(45));
        self.shown.as_ref().map(|(_, agent, _)| agent.as_str()).filter(|_| self.job.is_some() || !self.queue.is_empty() || recent)
    }

    /// The agent's tab was closed by the person: the run's commands open a new one.
    pub fn tab_closed(&mut self, env: &mut Env) {
        self.shown = None;
        self.taken = false;
        self.bar(env);
    }
}

/// The script that runs an agent's code (browser_eval) and keeps its value for `eval_result`.
fn eval_script(code: &str) -> String {
    format!(
        "(function () {{ const S = Symbol.for('orbit.agent.eval'); window[S] = {{ done: false }}; Promise.resolve().then(async () => {{\n{code}\n}}).then((value) => {{ window[S] = {{ done: true, value }} }}, (e) => {{ window[S] = {{ done: true, error: String(e && e.message ? e.message : e) }} }}); return 0 }})()"
    )
}

/// The thread of a run key ("conversation/root/run"): the agent's downloads stay readable in its later runs there.
fn thread_of(run: &str) -> &str {
    run.rsplit_once('/').map_or(run, |(thread, _)| thread)
}

/// Runs one op of `assets/agent.js` in a tab; the answer comes back as `AgentEvent::Page`.
fn page_step(sink: &Sink, view: &WebView, job: u64, op: &str, args: Value) {
    let done = sink.clone();
    if view.evaluate_script_with_callback(&agent::script(op, &args), move |json| done(AgentEvent::Page { job, json })).is_err() {
        sink(AgentEvent::Page { job, json: String::new() });
    }
}

/// Windows: the person chooses the file in the open-file dialog over the Orbit window.
fn choose_file(window: &Window, agent: &str, site: &str) -> Option<PathBuf> {
    #[cfg(windows)]
    {
        use tao::platform::windows::WindowExtWindows;
        crate::filepick::choose(window.hwnd(), &format!("Choose a file for {agent} to upload to {site}"))
    }
    #[cfg(not(windows))]
    {
        let _ = (window, agent, site);
        None
    }
}

/// Downloads a Drive file (a short-lived signed address from Orbit's server) to a temp folder, for an upload.
fn fetch(url: String, name: String, job: u64, sink: Sink) {
    std::thread::spawn(move || {
        #[cfg(windows)]
        let path = (|| {
            use std::io::Read;
            let dir = std::env::temp_dir().join(format!("orbit-upload-{}-{job}", std::process::id()));
            std::fs::create_dir_all(&dir).ok()?;
            let response = ureq::get(&url).call().ok()?;
            let mut bytes = Vec::new();
            response.into_body().into_reader().take(MAX_UPLOAD + 1).read_to_end(&mut bytes).ok()?;
            if bytes.len() as u64 > MAX_UPLOAD {
                return None;
            }
            let path = dir.join(agent::file_name(&name));
            std::fs::write(&path, bytes).ok()?;
            Some(path)
        })();
        #[cfg(not(windows))]
        let path = {
            let _ = (url, name);
            None
        };
        sink(AgentEvent::Fetched { job, path });
    });
}

/// A timer for a job (a page that loads, a question that waits, a page script that does not answer).
fn tick_later(sink: &Sink, job: u64, after: Duration) {
    let sink = sink.clone();
    std::thread::spawn(move || {
        std::thread::sleep(after);
        sink(AgentEvent::Tick { job });
    });
}

fn step_name(tool: &Tool) -> &'static str {
    match tool {
        Tool::Open(_) => "open",
        Tool::Navigate(_) => "navigate",
        Tool::Snapshot { .. } => "snapshot",
        Tool::Click(_) => "click",
        Tool::Type { .. } => "type",
        Tool::Select { .. } => "select",
        Tool::Scroll { .. } => "scroll",
        Tool::Screenshot => "screenshot",
        Tool::Extract(_) => "extract",
        Tool::Back => "back",
        Tool::Close => "close",
        Tool::WaitFor { .. } => "wait_for",
        Tool::Tabs(_) => "tabs",
        Tool::Dialog { .. } => "dialog",
        Tool::Hover(_) => "hover",
        Tool::DoubleClick(_) => "double_click",
        Tool::Press(_) => "press",
        Tool::Drag { .. } => "drag",
        Tool::ClickAt { .. } => "click_at",
        Tool::Upload { .. } => "upload",
        Tool::Downloads(_) => "downloads",
        Tool::Console => "console",
        Tool::Inspect(_) => "inspect",
        Tool::Performance => "performance",
        Tool::ExtractTable(_) => "extract_table",
        Tool::NetworkRequests { .. } => "network_requests",
        Tool::NetworkResponse(_) => "network_response",
        Tool::Eval(_) => "eval",
        Tool::SaveOAuthClient { .. } => "save_oauth_client",
    }
}

/// Gives the result to the Orbit page (`__orbitDesktop.agentResult`), which posts it to the server.
fn post(orbit: &WebView, id: &str, result: Value) {
    let script = format!(
        "window.__orbitDesktop && window.__orbitDesktop.agentResult && window.__orbitDesktop.agentResult({}, {})",
        serde_json::to_string(id).expect("a string"),
        result
    );
    let _ = orbit.evaluate_script(&script);
}

/// A JPEG of the tab's visible part, at most `width` pixels wide, base64.
fn capture(view: &WebView, job: u64, size: (f64, f64), width: f64, quality: u8, sink: Sink) {
    #[cfg(windows)]
    {
        let (w, h) = (size.0.max(1.0), size.1.max(1.0));
        let params = json!({ "format": "jpeg", "quality": quality, "clip": { "x": 0, "y": 0, "width": w, "height": h, "scale": (width / w).min(1.0) } });
        let done = sink.clone();
        let called = crate::control::call(view, "Page.captureScreenshot", &params, move |answer| {
            let jpeg = answer.ok().and_then(|text| serde_json::from_str::<Value>(&text).ok()).and_then(|v| v["data"].as_str().map(str::to_owned));
            done(AgentEvent::Shot { job, jpeg });
        });
        if called.is_err() {
            sink(AgentEvent::Shot { job, jpeg: None });
        }
    }
    #[cfg(target_os = "linux")]
    {
        use webkit2gtk::{SnapshotOptions, SnapshotRegion, WebViewExt};
        use wry::WebViewExtUnix;
        let _ = size;
        view.webview().snapshot(SnapshotRegion::Visible, SnapshotOptions::NONE, None::<&webkit2gtk::gio::Cancellable>, move |surface| {
            let jpeg = surface.ok().and_then(|surface| jpeg_of(surface, width, quality));
            sink(AgentEvent::Shot { job, jpeg });
        });
    }
    #[cfg(target_os = "macos")]
    {
        let _ = (view, size, width, quality);
        sink(AgentEvent::Shot { job, jpeg: None });
    }
}

/// Linux: a cairo surface (ARGB32, premultiplied) as a JPEG, base64.
#[cfg(target_os = "linux")]
fn jpeg_of(surface: cairo::Surface, width: f64, quality: u8) -> Option<String> {
    let mut image = cairo::ImageSurface::try_from(surface).ok()?;
    let (w, h, stride) = (image.width() as u32, image.height() as u32, image.stride() as usize);
    let data = image.data().ok()?;
    let mut rgb = image::RgbImage::new(w, h);
    for (y, row) in data.chunks(stride).take(h as usize).enumerate() {
        for x in 0..w as usize {
            let px = &row[x * 4..x * 4 + 4];
            rgb.put_pixel(x as u32, y as u32, image::Rgb([px[2], px[1], px[0]]));
        }
    }
    Some(crate::control::jpeg_base64(rgb, width, quality))
}
