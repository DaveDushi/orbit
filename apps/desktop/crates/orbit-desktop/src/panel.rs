//! The Orbit browser panel (0.1.12): links to other sites open beside Orbit, in the right half of the main window
//! (or over it), instead of in the default browser. A toolbar web view (tabs, back, forward, reload, address bar,
//! open in the default browser, close; `assets/browser.html`) sits above one web view per tab. The rules are in
//! `browser.rs`.
//!
//! The pages are strangers to Orbit:
//! - Their own web view profile (`<data dir>/orbit-desktop/browser`): their cookies and sign-ins are not Orbit's, and
//!   Orbit's session cookie is not theirs.
//! - No bridge script and no IPC handler on the tabs (Windows: web messages are off too). Only the toolbar, the app's
//!   own page, has IPC, and each web view has its own handler, so the sender is known.
//! - Tabs load `http(s)`, `about:`, `blob:` and `data:` pages only: no `file:`, no custom scheme (an app's protocol
//!   handler). `mailto:` and `tel:` go to the OS. A new window (`target="_blank"`, `window.open`) becomes a tab; a
//!   blank popup is refused (a sign-in that needs its opener: "Open in your default browser").
//! - Downloads go to the Downloads folder (" (2)" when the name is taken), after a question (Windows).
//! - No remote debugging port: an agent's input and pictures go through the in-process CDP of its own tab
//!   (`control.rs`).
//!
//! Windows and macOS shrink Orbit's page to the left half; Linux (WebKitGTK) packs Orbit's page in a box and cannot
//! move it, so the panel covers its right half there.

use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::path::PathBuf;
use std::rc::Rc;

use tao::window::Window;
use wry::dpi::{LogicalPosition, LogicalSize};
use wry::{NewWindowResponse, PageLoadEvent, Rect, WebContext, WebView, WebViewBuilder};

use crate::agent::Guard;
use crate::browser::{self, Area, Layout, Nav, Tabs, Toolbar};
use crate::{diagnostics, route};

const TOOLBAR_HTML: &str = include_str!("../assets/browser.html");
const AGENT_INIT: &str = include_str!("../assets/agent_init.js");

/// What the panel's web views report; the shell sends it back to `Panel::event` (downloads to its own handler).
pub enum Event {
    /// A message of the toolbar page (`browser::toolbar`).
    Toolbar(String),
    Title(u32, String),
    /// A tab's page started (`false`) or finished (`true`) loading.
    Load(u32, bool, String),
    /// A page asked for a new window.
    NewTab(String),
    /// `mailto:` / `tel:` from a page.
    Outside(String),
    Downloaded { url: String, path: Option<PathBuf>, ok: bool, tab: u32 },
    /// A page of the agent's tab opened a new window (`target="_blank"`, a popup): the agent's next tab (0.1.18).
    AgentPopup(String),
    /// An app's "Sign in with Orbit" in a tab: the Orbit page signs in for it (0.1.14, `browser::app_sign_in`).
    SignIn(u32, String),
}

pub type Sink = Rc<dyn Fn(Event)>;

pub struct Panel {
    toolbar: WebView,
    views: Vec<(u32, WebView)>,
    pub tabs: Tabs,
    pub open: bool,
    /// The person hid the panel (✕, the toggle, Ctrl+Shift+B): an agent's steps go on without showing it (0.1.15).
    pub user_hidden: bool,
    /// "Save passwords" (Windows, 0.1.15): the person's tabs save and fill passwords; the agent's tab only while the
    /// person has control.
    save_passwords: bool,
    sink: Sink,
    /// Downloads the person said no to: their "failed" end is not news.
    declined: Rc<RefCell<HashSet<String>>>,
    /// The tab an agent uses, and its bar's content (`agent_run.rs`, 0.1.13).
    agent_tab: Option<u32>,
    /// All the tabs the agent opened (its popups too), in order; `agent_tab` is the one it uses now.
    agent_tabs: Vec<u32>,
    agent_bar: Option<serde_json::Value>,
    /// The page's last place on screen: the agent's tab paints at this size while it is not on screen (0.1.30).
    page_size: Cell<Option<Area>>,
    /// Orbit's look for the toolbar (0.1.22: the Orbit page sends it with its content area).
    theme: Option<crate::bridge::Theme>,
    /// The Orbit page keeps room for the panel in its content area (0.1.22; it said so since it loaded), and where.
    pub in_page: bool,
    pub page_area: Option<crate::browser::PageArea>,
    /// The tab of each app or bookmark (0.1.14), by the web app's key; the panel covers the window (`wide`).
    apps: HashMap<String, u32>,
    pub wide: bool,
    /// The person's ⤢/⤡: apps open full width until they choose otherwise.
    wide_choice: Option<bool>,
    /// The Orbit server's origin (its apps' sign-in), and tabs whose next sign-in goes the normal way (the hand-off
    /// failed).
    orbit_origin: String,
    sign_in_bypass: Rc<RefCell<HashSet<u32>>>,
    /// The tabs' profile. Last: it must outlive the web views.
    context: WebContext,
}

impl Panel {
    pub fn new(window: &Window, sink: Sink, orbit_origin: &str) -> wry::Result<Panel> {
        let mut context = WebContext::new(profile_dir());
        let ipc = sink.clone();
        let builder = WebViewBuilder::new_with_web_context(&mut context)
            .with_html(TOOLBAR_HTML)
            .with_visible(false)
            .with_bounds(rect(Area { x: 0.0, y: 0.0, width: 0.0, height: 0.0 }))
            .with_ipc_handler(move |request| ipc(Event::Toolbar(request.into_body())))
            // the toolbar is the app's own page and never goes anywhere
            .with_navigation_handler(|url| url.starts_with("data:") || url.starts_with("about:"))
            .with_new_window_req_handler(|_, _| NewWindowResponse::Deny);
        let toolbar = windows_args(builder).build_as_child(window)?;
        Ok(Panel { toolbar, views: Vec::new(), tabs: Tabs::default(), open: false, user_hidden: false, save_passwords: true, sink, declined: Rc::default(), agent_tab: None, agent_tabs: Vec::new(), agent_bar: None, page_size: Cell::new(None), theme: None, in_page: false, page_area: None, apps: HashMap::new(), wide: false, wide_choice: None, orbit_origin: orbit_origin.to_owned(), sign_in_bypass: Rc::default(), context })
    }

    /// Shows `url` in a new tab in front (in the front tab when `MAX_TABS` are open) and opens the panel.
    pub fn show(&mut self, window: &Window, url: &str) {
        let front = self.tabs.active.and_then(|id| self.view(id));
        match front {
            Some(view) if self.tabs.full() => {
                let _ = view.load_url(url);
            }
            _ => self.add_tab(window, url),
        }
        self.reveal();
        self.render(false);
    }

    /// Opens the panel in the person's last view mode (the side panel until they chose one); open already: as it is.
    pub fn reveal(&mut self) {
        if !self.open {
            self.wide = self.wide_choice.unwrap_or(false);
        }
        self.open = true;
        self.user_hidden = false;
    }

    fn add_tab(&mut self, window: &Window, url: &str) {
        self.add_tab_for(window, url, None);
    }

    /// `guard`: the agent's tab, whose navigations the agent's run decides while it drives (`agent::Guard`).
    fn add_tab_for(&mut self, window: &Window, url: &str, guard: Option<Rc<RefCell<Guard>>>) -> Option<u32> {
        let agent = guard.is_some();
        // the agent's tab opens behind the person's (0.1.30); `front_agent` decides whether it comes forward
        let id = if agent { self.tabs.add_behind(url) } else { self.tabs.add(url) };
        let who = guard.as_ref().and_then(|g| g.borrow().command.as_ref().map(|c| (c.agent.clone(), c.agent_id.clone())));
        match self.build_tab(window, id, url, guard) {
            Ok(view) => {
                if agent {
                    let tab = self.tabs.get_mut(id).expect("just added");
                    tab.agent = true;
                    (tab.agent_name, tab.agent_id) = who.unwrap_or_default();
                } else {
                    let _ = view.focus();
                }
                self.views.push((id, view));
                diagnostics::log(&format!("browser: tab opened ({} open)", self.views.len()));
                Some(id)
            }
            Err(e) => {
                diagnostics::log(&format!("browser: cannot open a tab: {e}"));
                self.tabs.close(id);
                None
            }
        }
    }

    fn build_tab(&mut self, window: &Window, id: u32, url: &str, guard: Option<Rc<RefCell<Guard>>>) -> wry::Result<WebView> {
        let (navigate, new_window, title, load) = (self.sink.clone(), self.sink.clone(), self.sink.clone(), self.sink.clone());
        let done = self.sink.clone();
        let (declined, ask_declined) = (self.declined.clone(), self.declined.clone());
        let (sign_in, orbit, bypass) = (self.sink.clone(), self.orbit_origin.clone(), self.sign_in_bypass.clone());
        // the agent's tab never saves passwords while the agent drives it
        let agent = guard.is_some();
        let saves = self.save_passwords && !agent;
        #[cfg(windows)]
        let owner = {
            use tao::platform::windows::WindowExtWindows;
            window.hwnd()
        };
        let builder = WebViewBuilder::new_with_web_context(&mut self.context)
            .with_url(url)
            .with_bounds(rect(Area { x: 0.0, y: 0.0, width: 0.0, height: 0.0 }))
            .with_hotkeys_zoom(true)
            .with_navigation_handler(move |url| match browser::navigation(&url) {
                // an Orbit app's sign-in: the Orbit page signs in for this tab, unless that failed just now
                Nav::Allow if browser::app_sign_in(&url, &orbit) && !bypass.borrow_mut().remove(&id) => {
                    sign_in(Event::SignIn(id, url));
                    false
                }
                // the agent's tab while the agent drives: only the sites its run may use
                Nav::Allow => guard.as_ref().is_none_or(|g| g.borrow_mut().allows(&url)),
                Nav::Outside => {
                    navigate(Event::Outside(url));
                    false
                }
                Nav::Deny => {
                    diagnostics::log("browser: a navigation to a file or another app was refused");
                    false
                }
            })
            .with_new_window_req_handler(move |url, _| {
                match browser::navigation(&url) {
                    // the agent follows its popups in its own next tab
                    Nav::Allow if url != "about:blank" && !url.is_empty() && agent => new_window(Event::AgentPopup(url)),
                    Nav::Allow if url != "about:blank" && !url.is_empty() => new_window(Event::NewTab(url)),
                    Nav::Outside => new_window(Event::Outside(url)),
                    _ => {}
                }
                NewWindowResponse::Deny
            })
            .with_document_title_changed_handler(move |text| title(Event::Title(id, text)))
            .with_on_page_load_handler(move |event, url| load(Event::Load(id, matches!(event, PageLoadEvent::Finished), url)))
            .with_download_started_handler(move |url, path| {
                let suggested = path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
                let target = route::download_path(&dirs::download_dir().or_else(dirs::home_dir).unwrap_or_default(), &suggested, |p| p.exists());
                #[cfg(windows)]
                let yes = ask_download(owner, target.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default(), browser::host(&url).unwrap_or("a page"));
                #[cfg(not(windows))]
                let yes = true;
                diagnostics::log(if yes { "browser: download saved to Downloads" } else { "browser: download declined" });
                if !yes {
                    ask_declined.borrow_mut().insert(url);
                    return false;
                }
                *path = target;
                true
            })
            .with_download_completed_handler(move |url, path, ok| {
                if !declined.borrow_mut().remove(&url) {
                    done(Event::Downloaded { url, path, ok, tab: id });
                }
            });
        // the agent's tabs answer dialogs and keep the console for it (assets/agent_init.js)
        let builder = if agent { builder.with_initialization_script_for_main_only(AGENT_INIT, true) } else { builder };
        let view = windows_args(builder).build_as_child(window)?;
        #[cfg(windows)]
        no_web_messages(&view);
        password_saving(&view, saves);
        Ok(view)
    }

    fn view(&self, id: u32) -> Option<&WebView> {
        self.views.iter().find(|(i, _)| *i == id).map(|(_, v)| v)
    }

    fn front(&self) -> Option<&WebView> {
        self.tabs.active.and_then(|id| self.view(id))
    }

    /// A toolbar button. Returns the URL to open in the default browser, if any.
    pub fn toolbar(&mut self, window: &Window, message: Toolbar) -> Option<String> {
        match message {
            Toolbar::Go(input) => match (browser::address(&input), self.front()) {
                (Some(url), Some(view)) => {
                    let _ = view.load_url(&url);
                    let _ = view.focus();
                }
                (Some(url), None) => self.add_tab(window, &url),
                (None, _) => {}
            },
            Toolbar::Back => {
                let _ = self.front().map(WebView::go_back);
            }
            Toolbar::Forward => {
                let _ = self.front().map(WebView::go_forward);
            }
            Toolbar::Reload => {
                let _ = self.front().map(WebView::reload);
            }
            Toolbar::Outside => {
                let url = self.front().and_then(|v| v.url().ok()).filter(|u| u.starts_with("http"));
                if url.is_some() {
                    self.open = false;
                }
                return url;
            }
            Toolbar::Close => {
                self.open = false;
                self.user_hidden = true;
            }
            Toolbar::Select(id) => {
                if self.tabs.select(id) {
                    let _ = self.front().map(WebView::focus);
                }
            }
            Toolbar::CloseTab(id) => {
                self.agent_tabs.retain(|tab| *tab != id);
                if self.agent_tab == Some(id) {
                    self.agent_tab = self.agent_tabs.last().copied();
                }
                self.apps.retain(|_, tab| *tab != id);
                if self.tabs.close(id) {
                    // dropping the web view ends its page
                    self.views.retain(|(i, _)| *i != id);
                }
                if self.tabs.active.is_none() {
                    self.open = false;
                }
            }
            // the shell gives the agent bar's buttons to the agent's runner
            Toolbar::Agent(_) => {}
            Toolbar::Wide => self.set_full(!self.wide),
            Toolbar::Full => self.set_full(true),
            Toolbar::Side => self.set_full(false),
            Toolbar::NewTab => {
                if !self.tabs.full() {
                    self.add_tab(window, "about:blank");
                    self.render(true);
                    return None;
                }
            }
        }
        self.render(false);
        None
    }

    /// Shows an app or bookmark in its own tab (made the first time, then brought to the front), the panel over the
    /// whole window: an app is a place to work in. Its sign-ins stay in the panel's profile.
    pub fn open_app(&mut self, window: &Window, key: &str, name: &str, url: &str) {
        let existing = self.apps.get(key).copied().filter(|id| self.view(*id).is_some());
        let id = match existing {
            Some(id) => Some(id),
            None if !self.tabs.full() => {
                let id = self.add_tab_for(window, url, None);
                if let Some(id) = id {
                    self.apps.insert(key.to_owned(), id);
                }
                id
            }
            None => None,
        };
        let Some(id) = id else { return };
        if let Some(tab) = self.tabs.get_mut(id) {
            tab.app = Some(name.chars().take(80).collect());
        }
        self.tabs.select(id);
        let _ = self.view(id).map(WebView::focus);
        self.open = true;
        self.user_hidden = false;
        self.wide = self.wide_choice.unwrap_or(true);
        self.render(false);
    }

    /// The Orbit page's answer to a tab's app sign-in: the app's callback with a code, or `None` (the hand-off failed:
    /// the tab goes to `fallback`, Orbit's own sign-in, this once).
    pub fn signed_in(&mut self, tab: u32, location: Option<&str>, fallback: &str) {
        let Some(view) = self.view(tab) else { return };
        match location {
            Some(location) => {
                let _ = view.load_url(location);
            }
            None => {
                self.sign_in_bypass.borrow_mut().insert(tab);
                let _ = view.load_url(fallback);
            }
        }
    }

    /// The tab the agent uses now, if it has one.
    pub fn agent_tab(&self) -> Option<u32> {
        self.agent_tab
    }

    pub fn agent_view(&self) -> Option<&WebView> {
        self.agent_tab.and_then(|id| self.view(id))
    }

    /// Loads `url` in the agent's tab (made the first time, marked in the tab bar) and brings it to the front.
    pub fn open_agent(&mut self, window: &Window, url: &str, guard: Rc<RefCell<Guard>>) {
        match self.agent_view() {
            Some(view) => {
                let _ = view.load_url(url);
                if let Some(tab) = self.agent_tab.and_then(|id| self.tabs.get_mut(id)) {
                    tab.loading = true;
                }
            }
            None => {
                self.agent_tab = self.add_tab_for(window, url, Some(guard));
                self.agent_tabs.extend(self.agent_tab);
            }
        }
        self.front_agent();
    }

    /// A popup of the agent's page: a new tab of the agent, which it uses from now on.
    pub fn open_agent_popup(&mut self, window: &Window, url: &str, guard: Rc<RefCell<Guard>>) -> Option<u32> {
        let id = self.add_tab_for(window, url, Some(guard))?;
        self.agent_tabs.push(id);
        self.agent_tab = Some(id);
        self.front_agent();
        Some(id)
    }

    /// The agent's tabs (never the person's): id, title, address, and whether it is the one the agent uses.
    pub fn agent_tab_list(&self) -> Vec<serde_json::Value> {
        self.agent_tabs
            .iter()
            .filter_map(|id| self.tabs.get(*id))
            .map(|t| serde_json::json!({ "tab": t.id, "title": t.title, "url": t.url, "current": Some(t.id) == self.agent_tab }))
            .collect()
    }

    /// The agent uses another of its tabs.
    pub fn switch_agent(&mut self, id: u32) -> bool {
        if !self.agent_tabs.contains(&id) {
            return false;
        }
        self.agent_tab = Some(id);
        self.front_agent();
        true
    }

    /// Closes one of the agent's tabs; the agent then uses its newest other tab.
    pub fn close_agent_tab(&mut self, id: u32) -> bool {
        if !self.agent_tabs.contains(&id) {
            return false;
        }
        self.agent_tabs.retain(|tab| *tab != id);
        if self.agent_tab == Some(id) {
            self.agent_tab = self.agent_tabs.last().copied();
        }
        self.tabs.close(id);
        self.views.retain(|(i, _)| *i != id);
        if self.tabs.active.is_none() {
            self.open = false;
        }
        self.render(false);
        true
    }

    pub fn is_agent_tab(&self, id: u32) -> bool {
        self.agent_tabs.contains(&id)
    }

    /// The agent's tab in front when that takes nothing from the person (`browser::agent_forward`, 0.1.30): never in
    /// place of the person's page, and the panel stays hidden when they hid it. Behind or hidden, the tab still paints
    /// (`place` parks it off the window), so its steps, pictures and trusted input work the same.
    pub fn front_agent(&mut self) {
        let Some(id) = self.agent_tab else { return };
        let (select, reveal) = browser::agent_forward(self.open, self.user_hidden, self.tabs.person_in_front());
        if select {
            self.tabs.select(id);
        }
        if reveal {
            self.reveal();
        }
        self.render(false);
    }

    /// The person watches (or takes control of) the agent's tab: in front, the panel shown.
    pub fn show_agent(&mut self) {
        if let Some(id) = self.agent_tab {
            self.tabs.select(id);
            self.reveal();
            self.render(false);
        }
    }

    /// Full screen (the browser covers the window, Orbit behind it) or the side panel (the right half); remembered
    /// (`mode`) for the next time the panel opens.
    pub fn set_full(&mut self, full: bool) {
        self.wide = full;
        self.wide_choice = Some(full);
        self.render(false);
    }

    /// The person's last view mode: `Some(true)` full screen, `Some(false)` side panel, `None` not chosen yet.
    pub fn mode(&self) -> Option<bool> {
        self.wide_choice
    }

    /// The view mode saved from an earlier run of the app.
    pub fn remember_mode(&mut self, full: Option<bool>) {
        self.wide_choice = full;
    }

    /// The toggle (a button of the Orbit page, Ctrl+Shift+B): hides the panel without stopping an agent, or shows it
    /// again. Nothing to show without a tab.
    pub fn toggle(&mut self) {
        if self.open {
            self.open = false;
            self.user_hidden = true;
        } else if !self.views.is_empty() {
            self.reveal();
            self.render(false);
        }
    }

    /// The address the agent's tab shows (or was asked to load).
    pub fn agent_url(&self) -> Option<String> {
        self.agent_tab.and_then(|id| self.tabs.get(id)).map(|t| t.url.clone())
    }

    /// "Save passwords" on or off for the person's tabs (the agent's tab follows `set_agent_password_saving`).
    pub fn set_save_passwords(&mut self, on: bool) {
        self.save_passwords = on;
        for (id, view) in &self.views {
            if !self.agent_tabs.contains(id) {
                password_saving(view, on);
            }
        }
    }

    /// The agent's tab saves passwords only while the person has control of it (`taken`).
    pub fn set_agent_password_saving(&self, taken: bool) {
        if let Some(view) = self.agent_view() {
            password_saving(view, taken && self.save_passwords);
        }
    }

    /// "Clear saved passwords": the browser profile's saved passwords and form entries (Windows).
    pub fn clear_passwords(&self) -> Result<(), String> {
        clear_passwords(&self.toolbar)
    }

    pub fn close_agent(&mut self) {
        if let Some(id) = self.agent_tab {
            self.close_agent_tab(id);
        }
    }

    pub fn agent_loading(&self) -> bool {
        self.agent_tab.and_then(|id| self.tabs.get(id)).is_some_and(|t| t.loading)
    }

    /// Orbit's colours and font for the toolbar, so the panel looks like a part of Orbit (0.1.22).
    pub fn set_theme(&mut self, theme: Option<crate::bridge::Theme>) {
        if theme.is_some() && self.theme != theme {
            self.theme = theme;
            let json = serde_json::to_string(&self.theme).unwrap_or_default();
            let _ = self.toolbar.evaluate_script(&format!("window.theme && window.theme({json})"));
        }
    }

    /// The tabs for the Orbit page's sidebar.
    pub fn page_tabs(&self) -> Vec<serde_json::Value> {
        self.tabs.for_page()
    }

    /// The Orbit page asks for full mode (its `/browser` page), the side of its content area, or to hide the panel.
    pub fn show_mode(&mut self, mode: crate::bridge::PanelMode) {
        use crate::bridge::PanelMode;
        match mode {
            PanelMode::Hide => {
                if self.open {
                    self.open = false;
                    self.user_hidden = true;
                }
            }
            PanelMode::Full | PanelMode::Side if !self.views.is_empty() => {
                self.reveal();
                self.set_full(mode == PanelMode::Full);
            }
            PanelMode::Full | PanelMode::Side => {}
        }
    }

    /// A tab from the Orbit page's sidebar: in front, in full mode.
    pub fn select_tab(&mut self, id: u32) {
        if self.tabs.select(id) {
            self.reveal();
            self.set_full(true);
            let _ = self.front().map(WebView::focus);
        }
    }

    /// The agent bar under the toolbar: who uses the tab and the step, a question, or nothing.
    pub fn set_agent_bar(&mut self, bar: Option<serde_json::Value>) {
        if self.agent_bar != bar {
            self.agent_bar = bar;
            self.render(false);
        }
    }

    pub fn toolbar_height(&self) -> f64 {
        let code = self.agent_bar.as_ref().is_some_and(|bar| bar["code"].is_string());
        browser::TOOLBAR_HEIGHT + if self.agent_bar.is_some() { browser::AGENT_BAR_HEIGHT } else { 0.0 } + if code { browser::AGENT_CODE_HEIGHT } else { 0.0 }
    }

    /// A tab's title or load state changed.
    pub fn event(&mut self, event: Event) {
        match event {
            Event::Title(id, text) => {
                // a page that changes its address by script (`history.pushState`) changes its title too
                let url = self.view(id).and_then(|v| v.url().ok());
                if let Some(tab) = self.tabs.get_mut(id) {
                    tab.title = text;
                    if let Some(url) = url {
                        tab.url = url;
                    }
                }
            }
            Event::Load(id, finished, url) => {
                if let Some(tab) = self.tabs.get_mut(id) {
                    tab.loading = !finished;
                    tab.url = url;
                }
            }
            _ => return,
        }
        self.render(false);
    }

    /// Puts the toolbar and the front tab in their places, hides the other tabs, or hides it all when closed. The
    /// agent's tab while its run is shown and it is not on screen: parked (`park_agent`).
    pub fn place(&self, layout: Option<&Layout>) {
        let shown = layout.filter(|_| self.open);
        let _ = self.toolbar.set_visible(shown.is_some());
        if let Some(layout) = shown {
            let _ = self.toolbar.set_bounds(rect(layout.toolbar));
            self.page_size.set(Some(layout.page));
        }
        for (id, view) in &self.views {
            let front = shown.is_some() && self.tabs.active == Some(*id);
            if let (true, Some(layout)) = (front, shown) {
                let _ = view.set_bounds(rect(layout.page));
            }
            if !front && self.parks(*id) {
                continue;
            }
            let _ = view.set_visible(front);
        }
        self.park_agent(shown.is_some());
    }

    /// The agent's tab paints while its run is shown and the tab is not on screen (another tab in front, the panel
    /// hidden, the window minimized): visible to the web view, at the page's size, left of the window (0.1.30). A
    /// hidden WebView2 paints nothing, so pictures failed and trusted input waited ("The driver hid the Orbit browser",
    /// 2026-12-24); the panel's profile also starts without native window occlusion (`signin::PANEL_WEBVIEW2_ARGS`).
    pub fn park_agent(&self, shown: bool) {
        let Some(id) = self.agent_tab.filter(|id| self.parks(*id) && !(shown && self.tabs.active == Some(*id))) else { return };
        if let Some(view) = self.view(id) {
            let _ = view.set_bounds(rect(browser::parked(self.page_size.get())));
            let _ = view.set_visible(true);
        }
    }

    fn parks(&self, id: u32) -> bool {
        self.agent_bar.is_some() && self.agent_tab == Some(id)
    }

    fn render(&self, focus: bool) {
        let front = self.front();
        let back = front.and_then(|v| v.can_go_back().ok()).unwrap_or(false);
        let forward = front.and_then(|v| v.can_go_forward().ok()).unwrap_or(false);
        let _ = self.toolbar.evaluate_script(&format!("render({}, {focus})", self.tabs.state(back, forward, self.agent_bar.as_ref(), self.wide, self.agent_tab)));
        if focus {
            let _ = self.toolbar.focus();
        }
    }
}

/// At least 1 × 1: X11 refuses a window without a size (the first place of a new web view, a flat window).
pub fn rect(area: Area) -> Rect {
    Rect { position: LogicalPosition::new(area.x, area.y).into(), size: LogicalSize::new(area.width.max(1.0), area.height.max(1.0)).into() }
}

/// The browser's own profile: never the Orbit server's.
fn profile_dir() -> Option<PathBuf> {
    Some(dirs::data_dir()?.join("orbit-desktop").join("browser"))
}

/// Every web view of one profile must start with the same browser arguments (WebView2 shares one browser process).
/// The panel's profile is its own browser process, so it may differ from Orbit's page (`PANEL_WEBVIEW2_ARGS`).
fn windows_args(builder: WebViewBuilder<'_>) -> WebViewBuilder<'_> {
    #[cfg(windows)]
    {
        use wry::WebViewBuilderExtWindows;
        builder.with_additional_browser_args(crate::signin::PANEL_WEBVIEW2_ARGS)
    }
    #[cfg(not(windows))]
    builder
}

/// Windows: `window.chrome.webview.postMessage` throws on the tabs' pages, and no host object is reachable.
#[cfg(windows)]
fn no_web_messages(view: &WebView) {
    use wry::WebViewExtWindows;
    let done = unsafe {
        view.webview().Settings().and_then(|settings| {
            settings.SetIsWebMessageEnabled(false)?;
            settings.SetAreHostObjectsAllowed(false)
        })
    };
    if let Err(e) = done {
        diagnostics::log(&format!("browser: cannot turn off web messages: {e}"));
    }
}

/// Windows: WebView2 saves and fills passwords (and other form entries) in this tab, or not.
#[cfg(windows)]
fn password_saving(view: &WebView, on: bool) {
    use webview2_com::Microsoft::Web::WebView2::Win32::ICoreWebView2Settings4;
    use windows::core::Interface;
    use wry::WebViewExtWindows;
    let done = unsafe {
        view.webview().Settings().and_then(|settings| settings.cast::<ICoreWebView2Settings4>()).and_then(|settings| {
            settings.SetIsPasswordAutosaveEnabled(on)?;
            settings.SetIsGeneralAutofillEnabled(on)
        })
    };
    if let Err(e) = done {
        diagnostics::log(&format!("browser: cannot set password saving: {e}"));
    }
}

/// WebKitGTK and WKWebView keep no passwords for the app: nothing to switch.
#[cfg(not(windows))]
fn password_saving(_view: &WebView, _on: bool) {}

#[cfg(windows)]
fn clear_passwords(view: &WebView) -> Result<(), String> {
    use webview2_com::ClearBrowsingDataCompletedHandler;
    use webview2_com::Microsoft::Web::WebView2::Win32::{
        COREWEBVIEW2_BROWSING_DATA_KINDS_GENERAL_AUTOFILL, COREWEBVIEW2_BROWSING_DATA_KINDS_PASSWORD_AUTOSAVE, ICoreWebView2_13,
        ICoreWebView2Profile2,
    };
    use windows::core::Interface;
    use wry::WebViewExtWindows;
    unsafe {
        let profile = view.webview().cast::<ICoreWebView2_13>().and_then(|w| w.Profile()).and_then(|p| p.cast::<ICoreWebView2Profile2>()).map_err(|e| e.to_string())?;
        let kinds = COREWEBVIEW2_BROWSING_DATA_KINDS_PASSWORD_AUTOSAVE | COREWEBVIEW2_BROWSING_DATA_KINDS_GENERAL_AUTOFILL;
        profile
            .ClearBrowsingData(kinds, &ClearBrowsingDataCompletedHandler::create(Box::new(|result| {
                diagnostics::log(&format!("browser: saved passwords cleared: {}", if result.is_ok() { "ok" } else { "failed" }));
                Ok(())
            })))
            .map_err(|e| e.to_string())
    }
}

#[cfg(not(windows))]
fn clear_passwords(_view: &WebView) -> Result<(), String> {
    Ok(())
}

/// Windows: "Save <name> from <host> to your Downloads folder?" (Yes / No), over the Orbit window.
#[cfg(windows)]
fn ask_download(owner: isize, name: String, host: &str) -> bool {
    use windows_sys::Win32::UI::WindowsAndMessaging::{IDYES, MB_DEFBUTTON1, MB_ICONQUESTION, MB_YESNO, MessageBoxW};
    let wide = |s: &str| s.encode_utf16().chain([0]).collect::<Vec<u16>>();
    let text = wide(&format!("Save \"{name}\" from {host} to your Downloads folder?"));
    let caption = wide("Orbit browser");
    // SAFETY: two NUL-terminated UTF-16 strings that live for the call; `owner` is the main window's handle.
    unsafe { MessageBoxW(owner as _, text.as_ptr(), caption.as_ptr(), MB_YESNO | MB_ICONQUESTION | MB_DEFBUTTON1) == IDYES }
}
