//! The rules of the Orbit browser panel (0.1.12, `panel.rs` builds it): what the address bar's text means, where a
//! tab may go, where the panel sits in the window, the toolbar's messages and the tabs. No web view here, so all of
//! it has tests.

use serde::Deserialize;

/// The toolbar's height (tabs and address bar), in logical pixels.
pub const TOOLBAR_HEIGHT: f64 = 76.0;
/// The agent bar under it, while an agent uses the browser (0.1.13).
pub const AGENT_BAR_HEIGHT: f64 = 36.0;
/// The box with browser_eval's code under the question (0.1.20).
pub const AGENT_CODE_HEIGHT: f64 = 140.0;
/// Below twice this width the panel covers the whole window; above it, each side keeps at least this much.
const MIN_SIDE: f64 = 380.0;
/// Past this many tabs a new link loads in the open tab: each tab is a web view with its own renderer.
pub const MAX_TABS: usize = 12;
const MAX_INPUT: usize = 4_096;
const SEARCH: &str = "https://duckduckgo.com/?q=";

/// The URL for the address bar's text: a web address as is, a host name with `https://` (`http://` for this
/// computer), anything else a search. `None`: nothing to load (empty, or a scheme the browser does not open).
pub fn address(input: &str) -> Option<String> {
    let text = input.trim();
    if text.is_empty() || text.len() > MAX_INPUT {
        return None;
    }
    let lower = text.to_ascii_lowercase();
    if lower.starts_with("https://") || lower.starts_with("http://") {
        return (!text.contains(char::is_whitespace)).then(|| text.to_owned());
    }
    // `file:`, `javascript:`, `about:` and custom schemes never load from the address bar.
    if lower.contains("://") || ["javascript:", "file:", "about:", "data:", "blob:", "view-source:"].iter().any(|s| lower.starts_with(s)) {
        return None;
    }
    let host = lower.split(['/', '?', '#']).next().unwrap_or_default();
    let host_name = host.rsplit_once(':').map_or(host, |(name, port)| if port.chars().all(|c| c.is_ascii_digit()) { name } else { host });
    let local = host_name == "localhost" || host_name == "127.0.0.1" || host_name == "[::1]";
    if !text.contains(char::is_whitespace) && (local || (host_name.contains('.') && !host_name.starts_with('.') && !host_name.ends_with('.'))) {
        return Some(format!("{}://{text}", if local { "http" } else { "https" }));
    }
    Some(format!("{SEARCH}{}", query(text)))
}

/// `application/x-www-form-urlencoded` for a search query.
fn query(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for b in text.bytes() {
        match b {
            b'a'..=b'z' | b'A'..=b'Z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => out.push(b as char),
            b' ' => out.push('+'),
            _ => out.push_str(&format!("%{b:02X}")),
        }
    }
    out
}

/// What a tab does with a navigation.
#[derive(Debug, PartialEq, Eq)]
pub enum Nav {
    Allow,
    /// Not a web page: hand it to the OS (mail, phone) and stay.
    Outside,
    /// `file:`, custom schemes (an app's protocol handler), anything else.
    Deny,
}

pub fn navigation(url: &str) -> Nav {
    let scheme = url.split_once(':').map(|(s, _)| s.to_ascii_lowercase()).unwrap_or_default();
    match scheme.as_str() {
        "https" | "http" | "about" | "blob" | "data" => Nav::Allow,
        "mailto" | "tel" => Nav::Outside,
        _ => Nav::Deny,
    }
}

/// A rectangle in logical pixels.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Area {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
}

/// Where Orbit's page, the toolbar and the tab's page go while the panel is open.
#[derive(Debug, PartialEq)]
pub struct Layout {
    pub orbit: Area,
    pub toolbar: Area,
    pub page: Area,
}

/// The panel takes the right half of a window of `width` × `height` (logical pixels), and the whole window when
/// it is too narrow for two sides. `toolbar`: the toolbar's height (with the agent bar or without). `wide`: the panel
/// covers the window (an app opens so; the toolbar's ⤢ switches).
pub fn layout(width: f64, height: f64, toolbar: f64, wide: bool) -> Layout {
    let (width, height) = (width.max(0.0), height.max(0.0));
    let panel = if wide || width < 2.0 * MIN_SIDE { width } else { (width / 2.0).round() };
    let left = width - panel;
    // Orbit keeps its whole width under a panel that covers the window: its page does not reflow for nothing.
    let orbit_width = if left > 0.0 { left } else { width };
    let toolbar = toolbar.min(height);
    Layout {
        orbit: Area { x: 0.0, y: 0.0, width: orbit_width, height },
        toolbar: Area { x: left, y: 0.0, width: panel, height: toolbar },
        page: Area { x: left, y: toolbar, width: panel, height: height - toolbar },
    }
}

/// Where the Orbit page keeps room for the panel (0.1.22): its content area right of Orbit's sidebar (full mode, the
/// `/browser` page under Orbit's header) or the right part of it (side mode), in the page's CSS pixels, and the page's
/// device pixel ratio (the screen's scale times the page's zoom). The page reports it on every change.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct PageArea {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
    pub dpr: f64,
}

/// The panel in the Orbit page's area: CSS pixels × (device pixel ratio ÷ the window's scale) are logical pixels; each
/// edge is rounded on its own, so the panel meets Orbit's sidebar and header without a gap. Orbit's page keeps the
/// whole window (the panel lies over the room it keeps).
pub fn layout_in(window: (f64, f64), area: PageArea, scale: f64, toolbar: f64) -> Layout {
    let k = if scale > 0.0 { area.dpr / scale } else { 1.0 };
    let (left, top) = ((area.x * k).round(), (area.y * k).round());
    let (right, bottom) = (((area.x + area.width) * k).round().min(window.0), ((area.y + area.height) * k).round().min(window.1));
    let (width, height) = ((right - left).max(0.0), (bottom - top).max(0.0));
    let toolbar = toolbar.min(height);
    Layout {
        orbit: Area { x: 0.0, y: 0.0, width: window.0, height: window.1 },
        toolbar: Area { x: left, y: top, width, height: toolbar },
        page: Area { x: left, y: top + toolbar, width, height: height - toolbar },
    }
}

/// A window size the pages can take: not the 0 × 0 of a minimized window.
/// Where the agent's tab paints while it is not on screen (another tab in front, the panel hidden, the window
/// minimized; 0.1.30): at the page's last size, left of the window, so no one sees it. A web view that is not
/// visible paints nothing (WebView2 `IsVisible`): DevTools pictures never came and trusted input waited for a frame.
pub fn parked(page: Option<Area>) -> Area {
    let (width, height) = page.map_or((1280.0, 800.0), |a| (a.width.max(320.0), a.height.max(240.0)));
    Area { x: -(width + 64.0), y: 0.0, width, height }
}

/// Whether the agent's tab comes to the front for its step, and whether the panel opens (0.1.30). It never takes the
/// place of the person's page: the person watches by choosing the agent's tab. With no page of theirs in front, or the
/// panel closed (not hidden by the person), the agent's tab is shown as before.
pub fn agent_forward(open: bool, user_hidden: bool, person_in_front: bool) -> (bool, bool) {
    let select = !person_in_front || (!open && !user_hidden);
    (select, select && !user_hidden)
}

pub fn placeable(width: f64, height: f64) -> bool {
    width >= 1.0 && height >= 1.0
}

/// A button or field of the toolbar (`assets/browser.html`).
#[derive(Debug, PartialEq, Eq)]
pub enum Toolbar {
    /// The address bar's text.
    Go(String),
    Back,
    Forward,
    Reload,
    /// Open the tab's page in the default browser.
    Outside,
    /// Close the panel (the tabs stay for the next link).
    Close,
    Select(u32),
    CloseTab(u32),
    NewTab,
    /// A button of the agent bar: allow, deny, once, always, take, give, stop.
    Agent(String),
    /// Ctrl+Shift+F: full screen, or the side panel again.
    Wide,
    /// The view-mode buttons (0.1.16): full screen (the browser covers the window) or the side panel (the right half).
    Full,
    Side,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
enum Wire {
    Go { input: String },
    Back {},
    Forward {},
    Reload {},
    Outside {},
    Close {},
    Select { id: u32 },
    CloseTab { id: u32 },
    NewTab {},
    Agent { answer: String },
    Wide {},
    Full {},
    Side {},
}

pub fn toolbar(text: &str) -> Option<Toolbar> {
    Some(match serde_json::from_str::<Wire>(text).ok()? {
        Wire::Go { input } if input.len() <= MAX_INPUT => Toolbar::Go(input),
        Wire::Go { .. } => return None,
        Wire::Back {} => Toolbar::Back,
        Wire::Forward {} => Toolbar::Forward,
        Wire::Reload {} => Toolbar::Reload,
        Wire::Outside {} => Toolbar::Outside,
        Wire::Close {} => Toolbar::Close,
        Wire::Select { id } => Toolbar::Select(id),
        Wire::CloseTab { id } => Toolbar::CloseTab(id),
        Wire::NewTab {} => Toolbar::NewTab,
        Wire::Agent { answer } if ["allow", "deny", "once", "always", "choose", "take", "give", "stop"].contains(&answer.as_str()) => Toolbar::Agent(answer),
        Wire::Agent { .. } => return None,
        Wire::Wide {} => Toolbar::Wide,
        Wire::Full {} => Toolbar::Full,
        Wire::Side {} => Toolbar::Side,
    })
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Tab {
    pub id: u32,
    pub title: String,
    pub url: String,
    pub loading: bool,
    /// The tab an agent uses (0.1.13), and that agent's name and Orbit user id (0.1.30: its mark on the tab).
    pub agent: bool,
    pub agent_name: String,
    pub agent_id: String,
    /// The app or bookmark the tab shows (0.1.14): its name stays the tab's title.
    pub app: Option<String>,
}

/// The open tabs, in toolbar order, and the one in front.
#[derive(Debug, Default)]
pub struct Tabs {
    pub list: Vec<Tab>,
    pub active: Option<u32>,
    next: u32,
}

impl Tabs {
    /// A new tab for `url`, in front. Its id is new for the app's run.
    pub fn add(&mut self, url: &str) -> u32 {
        self.next += 1;
        let id = self.next;
        self.list.push(Tab { id, title: String::new(), url: url.to_owned(), loading: true, agent: false, agent_name: String::new(), agent_id: String::new(), app: None });
        self.active = Some(id);
        id
    }

    /// A new tab behind the one in front (an agent's tab, 0.1.30): in front only when no tab is.
    pub fn add_behind(&mut self, url: &str) -> u32 {
        let front = self.active;
        let id = self.add(url);
        self.active = front.or(Some(id));
        id
    }

    /// The tab in front is the person's page: a tab of theirs that shows a page (not empty, not an agent's).
    pub fn person_in_front(&self) -> bool {
        self.active.and_then(|id| self.get(id)).is_some_and(|t| !t.agent && !t.url.is_empty() && t.url != "about:blank")
    }

    pub fn full(&self) -> bool {
        self.list.len() >= MAX_TABS
    }

    pub fn select(&mut self, id: u32) -> bool {
        let known = self.get(id).is_some();
        if known {
            self.active = Some(id);
        }
        known
    }

    /// Removes the tab. When it was in front, the tab to its right comes to the front (the left one for the last).
    pub fn close(&mut self, id: u32) -> bool {
        let Some(at) = self.list.iter().position(|t| t.id == id) else { return false };
        self.list.remove(at);
        if self.active == Some(id) {
            self.active = self.list.get(at).or_else(|| self.list.last()).map(|t| t.id);
        }
        true
    }

    pub fn get(&self, id: u32) -> Option<&Tab> {
        self.list.iter().find(|t| t.id == id)
    }

    pub fn get_mut(&mut self, id: u32) -> Option<&mut Tab> {
        self.list.iter_mut().find(|t| t.id == id)
    }

    /// The tabs for the Orbit page's sidebar (0.1.22): id, title, address, the agent's, the one in front.
    pub fn for_page(&self) -> Vec<serde_json::Value> {
        self.list
            .iter()
            .map(|t| {
                serde_json::json!({
                    "id": t.id,
                    "title": t.app.as_deref().unwrap_or(if t.title.trim().is_empty() { host(&t.url).unwrap_or(&t.url) } else { t.title.trim() }),
                    "url": t.url,
                    "agent": t.agent,
                    "agentName": t.agent_name,
                    "agentId": t.agent_id,
                    "active": Some(t.id) == self.active,
                })
            })
            .collect()
    }

    /// What the toolbar shows (`render` in `assets/browser.html`).
    pub fn state(&self, back: bool, forward: bool, agent_bar: Option<&serde_json::Value>, wide: bool, agent_tab: Option<u32>) -> serde_json::Value {
        serde_json::json!({
            "tabs": self.list.iter().map(|t| serde_json::json!({
                "id": t.id,
                "title": t.app.as_deref().unwrap_or(if t.title.trim().is_empty() { host(&t.url).unwrap_or(&t.url) } else { t.title.trim() }),
                "app": t.app.is_some(),
                "url": t.url,
                "loading": t.loading,
                "agent": t.agent,
                "agentName": t.agent_name,
            })).collect::<Vec<_>>(),
            "agentBar": agent_bar,
            "agentTab": agent_tab,
            "wide": wide,
            "active": self.active,
            "back": back,
            "forward": forward,
        })
    }
}

/// An Orbit app's "Sign in with Orbit" on this Orbit server (`<origin>/oauth/authorize?…client_id=orbit-app-…`): the
/// panel has no Orbit session, so the Orbit page signs in for it (`POST /api/v1/apps/sign-in`).
pub fn app_sign_in(url: &str, orbit_origin: &str) -> bool {
    !orbit_origin.is_empty()
        && url.strip_prefix(orbit_origin).and_then(|rest| rest.strip_prefix("/oauth/authorize?")).is_some_and(|query| {
            query.split('&').any(|pair| pair.strip_prefix("client_id=").is_some_and(|id| id.starts_with("orbit-app-")))
        })
}

/// The host of an `http(s)` URL (`example.com:8080`), for tab titles and the download question.
pub fn host(url: &str) -> Option<&str> {
    let rest = url.split_once("://").map(|(_, rest)| rest)?;
    let authority = rest.split(['/', '?', '#']).next()?;
    let host = authority.rsplit_once('@').map_or(authority, |(_, h)| h);
    (!host.is_empty()).then_some(host)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_panel_follows_the_orbit_page_area_at_any_scale_and_zoom() {
        // 150 % Windows scale, page zoom 100 %: CSS pixels are logical pixels
        let area = PageArea { x: 260.0, y: 48.0, width: 1020.0, height: 752.0, dpr: 1.5 };
        let layout = layout_in((1280.0, 800.0), area, 1.5, TOOLBAR_HEIGHT);
        assert_eq!(layout.toolbar, Area { x: 260.0, y: 48.0, width: 1020.0, height: TOOLBAR_HEIGHT });
        assert_eq!(layout.page, Area { x: 260.0, y: 48.0 + TOOLBAR_HEIGHT, width: 1020.0, height: 752.0 - TOOLBAR_HEIGHT });
        assert_eq!(layout.orbit, Area { x: 0.0, y: 0.0, width: 1280.0, height: 800.0 }, "Orbit keeps the whole window");
        // page zoom 125 % at 100 % scale: 1 CSS pixel is 1.25 logical pixels
        let zoomed = layout_in((1600.0, 1000.0), PageArea { x: 208.0, y: 0.0, width: 1072.0, height: 800.0, dpr: 1.25 }, 1.0, TOOLBAR_HEIGHT);
        assert_eq!((zoomed.toolbar.x, zoomed.toolbar.width, zoomed.page.y + zoomed.page.height), (260.0, 1340.0, 1000.0));
        // never past the window
        let wide = layout_in((800.0, 600.0), PageArea { x: 400.0, y: 0.0, width: 900.0, height: 900.0, dpr: 1.0 }, 1.0, TOOLBAR_HEIGHT);
        assert_eq!((wide.toolbar.width, wide.page.y + wide.page.height), (400.0, 600.0));
    }

    #[test]
    fn the_address_bar_loads_addresses_and_searches_the_rest() {
        assert_eq!(address(" https://example.com/a?b=1 ").as_deref(), Some("https://example.com/a?b=1"));
        assert_eq!(address("HTTP://Example.com").as_deref(), Some("HTTP://Example.com"));
        assert_eq!(address("example.com").as_deref(), Some("https://example.com"));
        assert_eq!(address("docs.rs/wry/latest").as_deref(), Some("https://docs.rs/wry/latest"));
        assert_eq!(address("localhost:3000/app").as_deref(), Some("http://localhost:3000/app"));
        assert_eq!(address("127.0.0.1:8080").as_deref(), Some("http://127.0.0.1:8080"));
        assert_eq!(address("orbit release notes").as_deref(), Some("https://duckduckgo.com/?q=orbit+release+notes"));
        assert_eq!(address("c++ & rust").as_deref(), Some("https://duckduckgo.com/?q=c%2B%2B+%26+rust"));
        assert_eq!(address("wry").as_deref(), Some("https://duckduckgo.com/?q=wry"), "one word is a search");
        assert_eq!(address("über.de").as_deref(), Some("https://über.de"));
        assert_eq!(address("https://exa mple.com"), None, "an address with a space");
        for refused in ["", "   ", "file:///C:/Windows/win.ini", "javascript:alert(1)", "JavaScript:alert(1)", "about:config", "data:text/html,x", "ftp://example.com", "ms-settings://privacy", "view-source:https://a.b"] {
            assert_eq!(address(refused), None, "{refused}");
        }
        assert_eq!(address(&"a".repeat(MAX_INPUT + 1)), None);
    }

    #[test]
    fn tabs_load_web_pages_only() {
        assert_eq!(navigation("https://example.com"), Nav::Allow);
        assert_eq!(navigation("http://localhost:3000"), Nav::Allow);
        assert_eq!(navigation("about:blank"), Nav::Allow);
        assert_eq!(navigation("blob:https://example.com/1234"), Nav::Allow, "a PDF a page made");
        assert_eq!(navigation("mailto:ada@example.com"), Nav::Outside);
        assert_eq!(navigation("TEL:+41"), Nav::Outside);
        assert_eq!(navigation("file:///C:/Users/ada/secret.txt"), Nav::Deny);
        assert_eq!(navigation("ms-settings:privacy"), Nav::Deny, "no custom scheme reaches an app");
        assert_eq!(navigation("orbit://x"), Nav::Deny);
        assert_eq!(navigation(""), Nav::Deny);
    }

    #[test]
    fn the_panel_takes_the_right_half_or_the_whole_narrow_window() {
        let wide = layout(1600.0, 900.0, TOOLBAR_HEIGHT, false);
        assert_eq!(wide.orbit, Area { x: 0.0, y: 0.0, width: 800.0, height: 900.0 });
        assert_eq!(wide.toolbar, Area { x: 800.0, y: 0.0, width: 800.0, height: TOOLBAR_HEIGHT });
        assert_eq!(wide.page, Area { x: 800.0, y: TOOLBAR_HEIGHT, width: 800.0, height: 900.0 - TOOLBAR_HEIGHT });

        let narrow = layout(700.0, 500.0, TOOLBAR_HEIGHT, false);
        assert_eq!(narrow.toolbar.x, 0.0);
        assert_eq!(narrow.page.width, 700.0);
        assert_eq!(narrow.orbit.width, 700.0, "Orbit keeps its size behind the panel");

        let flat = layout(800.0, 40.0, TOOLBAR_HEIGHT, false);
        assert_eq!(layout(1600.0, 900.0, TOOLBAR_HEIGHT + AGENT_BAR_HEIGHT, false).page.y, TOOLBAR_HEIGHT + AGENT_BAR_HEIGHT, "the agent bar pushes the page down");
        assert_eq!(flat.toolbar.height, 40.0);
        assert_eq!(flat.page.height, 0.0, "never a negative size");

        let wide = layout(1600.0, 900.0, TOOLBAR_HEIGHT, true);
        assert_eq!((wide.toolbar.x, wide.page.width), (0.0, 1600.0), "an app covers the window");
        assert_eq!(wide.orbit.width, 1600.0, "Orbit keeps its size behind it");
    }

    #[test]
    fn a_minimized_window_moves_no_page() {
        assert!(!placeable(0.0, 0.0), "Windows reports 0 × 0 for a minimized window");
        assert!(!placeable(1200.0, 0.0));
        assert!(placeable(480.0, 360.0));
    }

    #[test]
    fn the_toolbar_sends_only_these_messages() {
        assert_eq!(toolbar(r#"{"kind":"go","input":"example.com"}"#), Some(Toolbar::Go("example.com".into())));
        assert_eq!(toolbar(r#"{"kind":"back"}"#), Some(Toolbar::Back));
        assert_eq!(toolbar(r#"{"kind":"closeTab","id":3}"#), Some(Toolbar::CloseTab(3)));
        assert_eq!(toolbar(r#"{"kind":"select","id":2}"#), Some(Toolbar::Select(2)));
        assert_eq!(toolbar(r#"{"kind":"newTab"}"#), Some(Toolbar::NewTab));
        assert_eq!(toolbar(r#"{"kind":"agent","answer":"always"}"#), Some(Toolbar::Agent("always".into())));
        assert_eq!(toolbar(r#"{"kind":"agent","answer":"eval"}"#), None);
        assert_eq!(toolbar(r#"{"kind":"wide"}"#), Some(Toolbar::Wide));
        assert_eq!(toolbar(r#"{"kind":"full"}"#), Some(Toolbar::Full));
        assert_eq!(toolbar(r#"{"kind":"side"}"#), Some(Toolbar::Side));
        assert_eq!(toolbar(r#"{"kind":"bottom"}"#), None, "no bottom panel");
        assert_eq!(toolbar(&format!(r#"{{"kind":"go","input":"{}"}}"#, "a".repeat(MAX_INPUT + 1))), None);
        for junk in ["", "{}", r#"{"kind":"eval","code":"x"}"#, r#"{"kind":"select","id":-1}"#, r#"{"kind":"select"}"#] {
            assert_eq!(toolbar(junk), None, "{junk}");
        }
    }

    #[test]
    fn an_agents_tab_never_takes_the_place_of_the_persons_page() {
        let mut tabs = Tabs::default();
        let mine = tabs.add("https://mine.test");
        let agent = tabs.add_behind("https://agent.test");
        tabs.get_mut(agent).expect("added").agent = true;
        assert_eq!(tabs.active, Some(mine), "the agent's new tab opens behind the person's");
        assert!(tabs.person_in_front());
        // the panel open with the person's page: the agent works behind it, nothing moves
        assert_eq!(agent_forward(true, false, true), (false, false));
        // hidden by the person (Ctrl+Shift+B): it stays hidden, the person's page stays in front
        assert_eq!(agent_forward(false, true, true), (false, false));
        // hidden, no page of the person in front: the agent's tab is in front for when they show it, still hidden
        assert_eq!(agent_forward(false, true, false), (true, false));
        // the panel closed (never hidden by the person): it opens on the agent's tab, as before
        assert_eq!(agent_forward(false, false, true), (true, true));
        // the person watches the agent's tab: its next tab comes to the front
        assert!(tabs.select(agent));
        assert!(!tabs.person_in_front());
        assert_eq!(agent_forward(true, false, false), (true, true));
        // an empty tab is no page of the person's
        let empty = tabs.add("about:blank");
        assert_eq!(tabs.active, Some(empty));
        assert!(!tabs.person_in_front());
        let mut alone = Tabs::default();
        let first = alone.add_behind("https://agent.test");
        assert_eq!(alone.active, Some(first), "no tab in front: the agent's comes to the front");
    }

    #[test]
    fn the_agents_hidden_tab_paints_left_of_the_window_at_the_pages_size() {
        let page = Area { x: 640.0, y: 76.0, width: 640.0, height: 724.0 };
        let away = parked(Some(page));
        assert_eq!((away.width, away.height), (640.0, 724.0));
        assert!(away.x + away.width < 0.0, "off the window");
        let first = parked(None);
        assert_eq!((first.width, first.height), (1280.0, 800.0), "before the panel was ever shown");
    }

    #[test]
    fn closing_the_front_tab_brings_its_neighbour() {
        let mut tabs = Tabs::default();
        let a = tabs.add("https://a.test");
        let b = tabs.add("https://b.test");
        let c = tabs.add("https://c.test");
        assert_eq!(tabs.active, Some(c), "a new tab comes to the front");
        assert!(tabs.select(b));
        assert!(!tabs.select(99));
        assert_eq!(tabs.active, Some(b));
        assert!(tabs.close(b));
        assert_eq!(tabs.active, Some(c), "the tab to the right");
        assert!(tabs.close(c));
        assert_eq!(tabs.active, Some(a), "the last tab: the one to the left");
        assert!(tabs.close(a));
        assert_eq!(tabs.active, None);
        assert!(!tabs.close(a));
        assert!(tabs.add("https://d.test") > c, "ids are not used again");
    }

    #[test]
    fn the_toolbar_names_a_tab_by_its_title_or_host() {
        let mut tabs = Tabs::default();
        let id = tabs.add("https://user@example.com:8443/path");
        let state = tabs.state(true, false, None, false, None);
        assert_eq!(state["tabs"][0]["title"], "example.com:8443");
        assert_eq!(state["back"], true);
        tabs.get_mut(id).unwrap().title = " Example ".into();
        assert_eq!(tabs.state(false, false, None, false, None)["tabs"][0]["title"], "Example");
        assert_eq!(host("about:blank"), None);
        tabs.get_mut(id).unwrap().app = Some("Shop".into());
        assert_eq!(tabs.state(false, false, None, true, None)["tabs"][0]["title"], "Shop", "an app's tab keeps its name");
    }

    #[test]
    fn an_apps_sign_in_with_orbit_goes_to_the_orbit_page() {
        let orbit = "https://orbit.example.com";
        assert!(app_sign_in("https://orbit.example.com/oauth/authorize?response_type=code&client_id=orbit-app-1a2b&state=x", orbit));
        assert!(!app_sign_in("https://orbit.example.com/oauth/authorize?client_id=claude-desktop", orbit), "only Orbit apps");
        assert!(!app_sign_in("https://orbit.example.com.evil.test/oauth/authorize?client_id=orbit-app-1", orbit));
        assert!(!app_sign_in("https://evil.test/oauth/authorize?client_id=orbit-app-1", orbit));
        assert!(!app_sign_in("https://orbit.example.com/login?return_to=/oauth/authorize%3Fclient_id%3Dorbit-app-1", orbit));
        assert!(!app_sign_in("https://orbit.example.com/oauth/authorize?client_id=orbit-app-1", ""));
    }
}
