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
use std::rc::Rc;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use serde_json::{Map, Value, json};
use tao::window::Window;
use wry::WebView;

use crate::agent::{self, Command, Consent, Gate, Guard, Question, RunState, Tool};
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

/// Answers of web views and timers, back on the event loop.
#[derive(Debug)]
pub enum AgentEvent {
    Page { job: u64, json: String },
    Tick { job: u64 },
    Shot { job: u64, jpeg: Option<String> },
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
}

/// What a runner step needs of the app.
pub struct Env<'a> {
    pub window: &'a Window,
    /// The Orbit page, which posts the results.
    pub orbit: &'a WebView,
    pub panel: &'a mut Panel,
    /// Commands are accepted ("Let Orbit agents use this browser").
    pub enabled: bool,
}

/// The agent's tab saves passwords only while the person has control ("Save passwords" on): never while the agent
/// drives it.
fn agent_saves_passwords(env: &Env, taken: bool) {
    env.panel.set_agent_password_saving(taken);
}

impl Runner {
    pub fn new(sink: Sink, orbit_host: &str) -> Runner {
        let guard = Rc::new(RefCell::new(Guard { orbit: orbit_host.to_owned(), ..Guard::default() }));
        Runner { queue: VecDeque::new(), job: None, consent: Consent::default(), taken: false, next: 0, shown: None, guard, sink, last_url: String::new(), last_step: None }
    }

    /// A command from the Orbit page.
    pub fn command(&mut self, command: Command, env: &mut Env) {
        if !env.enabled {
            return post(env.orbit, &command.id, agent::refused("Agent access is off in the Orbit desktop app: the driver turns on \"Let Orbit agents use this browser\" in its menu."));
        }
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
            let job = Job { id: self.next, command, phase: Phase::Asking, question: None, since: Instant::now(), result: Map::new(), point: None, size: (0.0, 0.0), screenshot: false, trusted: false };
            self.job = Some(job);
            self.consent_step(env);
        }
        self.bar(env);
    }

    fn consent_step(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        match self.consent.state(&job.command.run, Instant::now()) {
            RunState::Allowed => self.site_step(env),
            RunState::Denied => self.finish(env, agent::refused(STOPPED)),
            RunState::Unknown => self.ask(env, Question::Run),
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
        job.phase = Phase::Asking;
        job.question = Some(question);
        job.since = Instant::now();
        // the question is in the panel's agent bar: the panel shows, also when the person hid it
        env.panel.open = true;
        env.panel.user_hidden = false;
        crate::shell::show_window(env.window);
        tick_later(&self.sink, job.id, Duration::from_secs(1));
        self.bar(env);
    }

    /// A button of the agent bar.
    pub fn answer(&mut self, answer: &str, env: &mut Env) {
        match answer {
            "take" => {
                self.taken = true;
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
                    (Question::Run, "allow") => {
                        diagnostics::log("agent browser: run allowed");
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
        let shown = Some((job.command.run.clone(), job.command.agent.clone(), job.command.label.clone()));
        {
            let mut guard = self.guard.borrow_mut();
            guard.active = true;
            guard.command = Some(job.command.clone());
            guard.sites = self.consent.sites(&job.command.run);
            guard.blocked = None;
        }
        let id = job.id;
        let tool = job.command.tool.clone();
        job.trusted = cfg!(windows) && !env.panel.user_hidden;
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
        self.shown = shown;
        let page = |op: &str, args: Value| self.page(view, id, op, args);
        match tool {
            Tool::Snapshot => page("snapshot", json!({})),
            Tool::Extract => page("extract", json!({})),
            Tool::Scroll { up } => page("scroll", json!({ "direction": if up { "up" } else { "down" } })),
            Tool::Screenshot => page("info", json!({})),
            Tool::Click(target) => page(if trusted { "locate" } else { "click" }, json!({ "ref": target })),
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
                self.shown = None;
                return self.finish(env, json!({ "status": "ok" }));
            }
            Tool::Open(_) | Tool::Navigate(_) => unreachable!("handled above"),
        }
        tick_later(&self.sink, id, Duration::from_secs(1));
    }

    fn page(&self, view: &WebView, job: u64, op: &str, args: Value) {
        let sink = self.sink.clone();
        if view.evaluate_script_with_callback(&agent::script(op, &args), move |json| sink(AgentEvent::Page { job, json })).is_err() {
            (self.sink)(AgentEvent::Page { job, json: String::new() });
        }
    }

    /// An answer of the web views or a timer.
    pub fn event(&mut self, event: AgentEvent, env: &mut Env) {
        let id = match &event {
            AgentEvent::Page { job, .. } | AgentEvent::Tick { job } | AgentEvent::Shot { job, .. } => *job,
        };
        if self.job.as_ref().is_none_or(|j| j.id != id) {
            return;
        }
        match event {
            AgentEvent::Page { json, .. } => self.page_answer(&json, env),
            AgentEvent::Tick { .. } => self.tick(env),
            AgentEvent::Shot { jpeg, .. } => self.shot(jpeg, env),
        }
    }

    fn page_answer(&mut self, raw: &str, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        let Some(answer) = agent::page_answer(raw) else {
            return self.finish(env, agent::failed("The page did not answer the step."));
        };
        if let Some(error) = answer["error"].as_str() {
            return self.finish(env, agent::failed(error));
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
            _ => return,
        }
        // The step's own work, after the page script found the element.
        let tool = job.command.tool.clone();
        if let Some(kind) = answer["secret"].as_str().filter(|k| !k.is_empty())
            && matches!(tool, Tool::Type { .. })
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
                _ => {}
            }
        }
        match tool {
            Tool::Screenshot => {
                job.screenshot = true;
                self.picture(env)
            }
            Tool::Click(_) | Tool::Type { .. } | Tool::Select { .. } => self.settle(env),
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
            Phase::Acting | Phase::Info | Phase::Masking | Phase::Picture if waited >= PAGE_DEADLINE => self.finish(env, agent::failed("The page did not answer in time.")),
            Phase::Asking | Phase::Acting | Phase::Info | Phase::Masking | Phase::Picture => tick_later(&self.sink, job.id, Duration::from_secs(1)),
        }
    }

    /// Takes the picture of the agent's tab: password and payment fields masked first. With the panel hidden there is
    /// no picture (a hidden page paints none): a step goes on without one, a screenshot says so.
    fn picture(&mut self, env: &mut Env) {
        let Some(job) = &mut self.job else { return };
        if env.panel.user_hidden {
            if job.screenshot {
                return self.finish(env, agent::refused("The driver hid the Orbit browser, so there is no picture now: use browser_snapshot or browser_extract, or ask the driver to show the browser (Ctrl+Shift+B)."));
            }
            job.phase = Phase::Picture;
            return self.shot(None, env);
        }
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
        if let (Some(site), Some(object)) = (job.result.get("always_allow"), result.as_object_mut()) {
            object.insert("always_allow".into(), site.clone());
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
                "buttons": question.buttons().iter().map(|(answer, label)| json!({ "answer": answer, "label": label })).collect::<Vec<_>>(),
            })),
            (None, Some((_, agent, step))) => Some(json!({ "agent": agent, "step": step, "taken": self.taken, "working": self.job.is_some() })),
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
        Tool::Snapshot => "snapshot",
        Tool::Click(_) => "click",
        Tool::Type { .. } => "type",
        Tool::Select { .. } => "select",
        Tool::Scroll { .. } => "scroll",
        Tool::Screenshot => "screenshot",
        Tool::Extract => "extract",
        Tool::Back => "back",
        Tool::Close => "close",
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
