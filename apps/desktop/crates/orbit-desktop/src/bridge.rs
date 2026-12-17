//! The messages of the bridge script (`assets/bridge.js`) and the unread badge they drive.
//! A page can send anything through `window.ipc`: the app reads only these shapes, clipped to
//! sane lengths, and only from the server's own pages (the shell checks the sender).

use serde::Deserialize;

use crate::speech;

const BRIDGE_JS: &str = include_str!("../assets/bridge.js");

/// The bridge script for `origin` (`https://host[:port]`).
pub fn script(origin: &str) -> String {
    BRIDGE_JS
        .replace("__ORBIT_ORIGIN__", &serde_json::to_string(origin).expect("a string serializes"))
        .replace("__ORBIT_APP_VERSION__", &serde_json::to_string(env!("CARGO_PKG_VERSION")).expect("a string serializes"))
        // Windows: the page's `SpeechRecognition` records and transcribes in the app with a local Whisper model (`speech.rs`).
        .replace("__ORBIT_NATIVE_SPEECH__", if cfg!(windows) { "true" } else { "false" })
}

#[derive(Clone, Debug, PartialEq)]
pub enum Message {
    /// Show an OS notification; `id` goes back to the page on a click.
    Notify { id: u64, title: String, body: String },
    Badge(Badge),
    /// A link to another site: the browser panel or the default browser (after `route::route`).
    Open(String),
    /// The text of `/downloads/desktop/latest.json`.
    Latest(String),
    /// The server picked on the app's own start page.
    Server(String),
    /// A line for the diagnostics log (the web app's voice input errors).
    Log(String),
    /// Voice input: the local Whisper recognizer (`speech.rs`, Windows).
    Speech(speech::Command),
    /// The bridge started on a page: it wants the app's state (`__orbitDesktop.setState`).
    Ready,
    /// A button of the page (account menu, update banner) or of the app's own pages.
    Action(Action),
    /// A command of an agent for the Orbit browser, as JSON (`agent::parse` reads it).
    Agent(String),
    /// Open an app or bookmark in its own tab of the browser panel (0.1.14).
    OpenApp { key: String, name: String, url: String },
    /// The page's answer to a tab's "Sign in with Orbit": the app's callback, or `None` (then `url` again, the normal way).
    SignedIn { tab: u32, location: Option<String>, url: String },
    /// The browser panel inside Orbit's content area (0.1.22).
    Browser(BrowserMessage),
    /// The huddle the page is in, for the mini window (`mini.rs`, 0.1.26); `None`: none (any more).
    Huddle(Option<HuddleView>),
    /// The mini window's page asks for it: shown, back to Orbit, moved or resized (`mini.rs`, 0.1.28).
    HuddleMini(crate::mini::Op),
}

/// What the mini window shows of the page's huddle. Clipped; the mini page puts the texts in as text only.
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, Deserialize)]
pub struct HuddleView {
    pub title: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub muted: bool,
    #[serde(default)]
    pub camera: bool,
    #[serde(default)]
    pub people: Vec<HuddlePerson>,
}

#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, Deserialize)]
pub struct HuddlePerson {
    pub name: String,
    #[serde(default)]
    pub speaking: bool,
    #[serde(default)]
    pub muted: bool,
}

/// More people than the mini window can name (it shows "+n" for the rest).
const MAX_HUDDLE_PEOPLE: usize = 50;

impl HuddleView {
    fn clipped(mut self) -> HuddleView {
        self.title = clip(self.title.trim(), 80);
        self.status = clip(self.status.trim(), 40);
        self.people.truncate(MAX_HUDDLE_PEOPLE);
        for person in &mut self.people {
            person.name = clip(person.name.trim(), 60);
        }
        self
    }
}

/// What the Orbit page says about the browser panel (0.1.22, `apps/web/src/features/browser`).
#[derive(Clone, Debug, PartialEq)]
pub enum BrowserMessage {
    /// The room the page keeps for the panel (`None`: none now), and Orbit's colours and font for its toolbar.
    Area(Option<crate::browser::PageArea>, Option<Theme>),
    /// Full mode (the `/browser` page), the side of the content area, or hidden.
    Mode(PanelMode),
    /// Bring a tab to the front (the sidebar's tab list).
    Select(u32),
    /// The `/browser` page's address field: a web address or a search, in a new tab in full mode.
    Open(String),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum PanelMode {
    Full,
    Side,
    Hide,
}

/// Orbit's look for the panel's toolbar: CSS colours and a font, each checked (no `;`, quotes, braces or `url(`).
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, Deserialize)]
pub struct Theme {
    pub dark: bool,
    pub background: String,
    pub card: String,
    pub foreground: String,
    pub muted: String,
    pub border: String,
    pub accent: String,
    pub font: String,
}

impl Theme {
    fn checked(self) -> Option<Theme> {
        let ok = |v: &str| v.len() <= 200 && !v.is_empty() && v.chars().all(|c| c.is_ascii_alphanumeric() || " #(),.%-/_\"'".contains(c)) && !v.to_ascii_lowercase().contains("url");
        let colors = [&self.background, &self.card, &self.foreground, &self.muted, &self.border, &self.accent];
        (colors.iter().all(|c| ok(c) && !c.contains(['"', '\''])) && ok(&self.font)).then_some(self)
    }
}

/// What the app's menus do, also from the page: the web app's account menu has the tray's items, because
/// Windows 11 hides new tray icons behind the ^ on the taskbar.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Action {
    Autostart(bool),
    /// "Clear saved passwords" of the Orbit browser (0.1.15, Windows). Since 0.1.23 links always open in the Orbit
    /// browser, agents may always ask to use it, and it always saves passwords: those switches are gone.
    ClearPasswords,
    /// Hide or show the browser panel without stopping an agent (0.1.15; also Ctrl+Shift+B).
    TogglePanel,
    /// Full screen or the side panel again (0.1.16; Ctrl+Shift+F on the Orbit page).
    FullPanel,
    /// Install the update (Windows) or open its download.
    Update,
    /// Check for an update now, and say so when there is none.
    Check,
    /// Show the start page to pick another server.
    ChangeServer,
    /// Back to the saved server (the start page's Cancel, the offline page).
    Home,
    Diagnostics,
    Quit,
}

/// What the web app put on its badge (`navigator.setAppBadge`).
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Badge {
    Count(u32),
    /// `setAppBadge()` without a number: "something is unread".
    Flag,
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
enum Wire {
    Notify {
        id: u64,
        title: String,
        #[serde(default)]
        body: String,
    },
    Badge {
        count: Option<f64>,
    },
    Open {
        url: String,
    },
    Latest {
        json: String,
    },
    Server {
        url: String,
    },
    Log {
        text: String,
    },
    Speech {
        action: String,
        id: u64,
        #[serde(default)]
        lang: String,
    },
    Ready {},
    Action {
        name: String,
        #[serde(default)]
        on: bool,
    },
    Agent {
        command: serde_json::Value,
    },
    #[serde(rename = "openApp")]
    OpenApp {
        key: String,
        name: String,
        url: String,
    },
    Browser {
        op: String,
        #[serde(default)]
        x: f64,
        #[serde(default)]
        y: f64,
        #[serde(default)]
        width: f64,
        #[serde(default)]
        height: f64,
        #[serde(default)]
        dpr: f64,
        #[serde(default)]
        theme: Option<Box<Theme>>,
        #[serde(default)]
        mode: String,
        #[serde(default)]
        id: u32,
        #[serde(default)]
        url: String,
    },
    Huddle {
        #[serde(default)]
        state: Option<HuddleView>,
    },
    #[serde(rename = "huddleMini")]
    HuddleMini {
        op: String,
        #[serde(default)]
        edge: String,
    },
    #[serde(rename = "signedIn")]
    SignedIn {
        tab: u32,
        #[serde(default)]
        location: Option<String>,
        url: String,
    },
}

const MAX_TITLE: usize = 200;
const MAX_BODY: usize = 1_000;
const MAX_URL: usize = 4_096;
const MAX_LATEST: usize = 16_384;
/// A command with the driver's site lists.
const MAX_AGENT: usize = 64_000;

pub fn parse(text: &str) -> Option<Message> {
    let wire: Wire = serde_json::from_str(text).ok()?;
    Some(match wire {
        Wire::Notify { id, title, body } => {
            let title = clip(title.trim(), MAX_TITLE);
            if title.is_empty() {
                return None;
            }
            Message::Notify { id, title, body: clip(body.trim(), MAX_BODY) }
        }
        // The Badging API: a negative or broken number is an error there, zero clears.
        Wire::Badge { count: None } => Message::Badge(Badge::Flag),
        Wire::Badge { count: Some(n) } if n.is_finite() && n >= 0.0 => Message::Badge(Badge::Count(n.min(f64::from(u32::MAX)) as u32)),
        Wire::Badge { .. } => return None,
        Wire::Open { url } if url.len() <= MAX_URL => Message::Open(url),
        Wire::Latest { json } if json.len() <= MAX_LATEST => Message::Latest(json),
        Wire::Server { url } if url.len() <= MAX_URL => Message::Server(url),
        Wire::Log { text } => Message::Log(clip(text.trim(), MAX_BODY)),
        Wire::Speech { action, id, lang } => Message::Speech(match action.as_str() {
            // A language tag only (`de-CH`): it goes to Whisper and the log.
            "start" => speech::Command::Start { id, lang: if lang.len() <= 35 && lang.chars().all(|c| c.is_ascii_alphanumeric() || c == '-') { lang } else { String::new() } },
            "stop" => speech::Command::Stop { id },
            "abort" => speech::Command::Abort { id },
            _ => return None,
        }),
        Wire::Ready {} => Message::Ready,
        Wire::Action { name, on } => Message::Action(match name.as_str() {
            "autostart" => Action::Autostart(on),
            "clearPasswords" => Action::ClearPasswords,
            "togglePanel" => Action::TogglePanel,
            "fullPanel" => Action::FullPanel,
            "update" => Action::Update,
            "check" => Action::Check,
            "server" => Action::ChangeServer,
            "home" => Action::Home,
            "diagnostics" => Action::Diagnostics,
            "quit" => Action::Quit,
            _ => return None,
        }),
        Wire::Agent { command } if command.is_object() => {
            let text = command.to_string();
            if text.len() > MAX_AGENT {
                return None;
            }
            Message::Agent(text)
        }
        Wire::OpenApp { key, name, url } if key.len() <= 200 && url.len() <= MAX_URL && !key.is_empty() => {
            let name = clip(name.trim(), 80);
            if name.is_empty() {
                return None;
            }
            Message::OpenApp { key, name, url }
        }
        Wire::SignedIn { tab, location, url } if url.len() <= MAX_URL && location.as_ref().is_none_or(|l| l.len() <= MAX_URL) => {
            Message::SignedIn { tab, location: location.filter(|l| !l.is_empty()), url }
        }
        Wire::Browser { op, x, y, width, height, dpr, theme, mode, id, url } => Message::Browser(match op.as_str() {
            "area" => {
                let fine = |v: f64| v.is_finite() && (0.0..=100_000.0).contains(&v);
                let area = (fine(x) && fine(y) && fine(width) && fine(height) && dpr.is_finite() && (0.25..=8.0).contains(&dpr) && width >= 1.0 && height >= 1.0)
                    .then_some(crate::browser::PageArea { x, y, width, height, dpr });
                BrowserMessage::Area(area, theme.and_then(|t| t.checked()))
            }
            "none" => BrowserMessage::Area(None, theme.and_then(|t| t.checked())),
            "mode" => BrowserMessage::Mode(match mode.as_str() {
                "full" => PanelMode::Full,
                "side" => PanelMode::Side,
                "hide" => PanelMode::Hide,
                _ => return None,
            }),
            "select" => BrowserMessage::Select(id),
            "open" if url.len() <= MAX_URL => BrowserMessage::Open(crate::browser::address(&url)?),
            _ => return None,
        }),
        Wire::Huddle { state } => Message::Huddle(state.map(HuddleView::clipped)),
        Wire::HuddleMini { op, edge } => Message::HuddleMini(crate::mini::Op::parse(&op, &edge)?),
        Wire::Open { .. } | Wire::Latest { .. } | Wire::Server { .. } | Wire::Agent { .. } | Wire::OpenApp { .. } | Wire::SignedIn { .. } => return None,
    })
}

fn clip(text: &str, max: usize) -> String {
    match text.char_indices().nth(max) {
        Some((at, _)) => format!("{}…", &text[..at]),
        None => text.to_owned(),
    }
}

/// The badge on the taskbar / dock icon and the tray. The web app's own count wins once it sent
/// one (a web app with `setAppBadge`); before that, the notifications that came while the window
/// was not in front count, until the person brings it to the front.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Unread {
    web: Option<Badge>,
    unseen: u32,
}

impl Unread {
    pub fn set_web(&mut self, badge: Badge) {
        self.web = Some(badge);
    }

    pub fn notified(&mut self, window_in_front: bool) {
        if !window_in_front {
            self.unseen = self.unseen.saturating_add(1);
        }
    }

    pub fn seen(&mut self) {
        self.unseen = 0;
    }

    /// A new page (another server or a sign-out): its count is not known yet.
    pub fn reset(&mut self) {
        *self = Unread::default();
    }

    pub fn badge(&self) -> Badge {
        self.web.unwrap_or(Badge::Count(self.unseen))
    }

    /// The badge text: `None` for no badge, `"•"` for a flag, `"99+"` above 99.
    pub fn label(&self) -> Option<String> {
        match self.badge() {
            Badge::Count(0) => None,
            Badge::Count(n) if n > 99 => Some("99+".into()),
            Badge::Count(n) => Some(n.to_string()),
            Badge::Flag => Some("•".into()),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_page_reports_the_panel_area_its_mode_and_orbits_look() {
        let theme = serde_json::json!({ "dark": true, "background": "oklch(0.145 0 0)", "card": "#18181b", "foreground": "rgb(250, 250, 250)",
            "muted": "#a1a1aa", "border": "rgba(255, 255, 255, 0.1)", "accent": "#e11d74", "font": "\"Noto Sans\", system-ui, sans-serif" });
        let area = serde_json::json!({ "kind": "browser", "op": "area", "x": 260, "y": 48, "width": 1020, "height": 752, "dpr": 1.5, "theme": theme }).to_string();
        let Some(Message::Browser(BrowserMessage::Area(Some(rect), Some(look)))) = parse(&area) else { panic!("{area}") };
        assert_eq!((rect.x, rect.width, rect.dpr), (260.0, 1020.0, 1.5));
        assert!(look.dark);
        // a colour that could break out of the toolbar's style is dropped, the area stays
        let bad = serde_json::json!({ "kind": "browser", "op": "area", "x": 0, "y": 0, "width": 10, "height": 10, "dpr": 1,
            "theme": { "dark": false, "background": "red;}body{background:url(x)", "card": "", "foreground": "", "muted": "", "border": "", "accent": "", "font": "" } }).to_string();
        assert!(matches!(parse(&bad), Some(Message::Browser(BrowserMessage::Area(Some(_), None)))));
        assert!(matches!(parse(r#"{"kind":"browser","op":"area","x":0,"y":0,"width":10,"height":10,"dpr":99}"#), Some(Message::Browser(BrowserMessage::Area(None, None)))));
        assert_eq!(parse(r#"{"kind":"browser","op":"mode","mode":"full"}"#), Some(Message::Browser(BrowserMessage::Mode(PanelMode::Full))));
        assert_eq!(parse(r#"{"kind":"browser","op":"mode","mode":"wide"}"#), None);
        assert_eq!(parse(r#"{"kind":"browser","op":"select","id":3}"#), Some(Message::Browser(BrowserMessage::Select(3))));
        assert_eq!(parse(r#"{"kind":"browser","op":"open","url":"example.com"}"#), Some(Message::Browser(BrowserMessage::Open("https://example.com".into()))));
        assert_eq!(parse(r#"{"kind":"browser","op":"open","url":"javascript:alert(1)"}"#), None, "never a script address");
    }

    #[test]
    fn notifications_are_read_and_clipped() {
        // the page's `tag` and `url` are for its own click handler; the app reads neither
        assert_eq!(
            parse(r#"{"kind":"notify","id":3,"title":" Ada in #general ","body":"Lunch?","tag":"c1","url":"/chat/c1"}"#),
            Some(Message::Notify { id: 3, title: "Ada in #general".into(), body: "Lunch?".into() })
        );
        let long = format!(r#"{{"kind":"notify","id":1,"title":"{}","body":"{}"}}"#, "é".repeat(500), "x".repeat(5000));
        let Some(Message::Notify { title, body, .. }) = parse(&long) else { panic!("a long notice is still a notice") };
        assert_eq!(title.chars().count(), MAX_TITLE + 1, "clipped on a character, with an ellipsis");
        assert_eq!(body.chars().count(), MAX_BODY + 1);
        assert_eq!(parse(r#"{"kind":"notify","id":1,"title":"   "}"#), None, "nothing to show");
        assert_eq!(parse(r#"{"kind":"notify","title":"no id"}"#), None);
    }

    #[test]
    fn badges_follow_the_badging_api() {
        assert_eq!(parse(r#"{"kind":"badge","count":4}"#), Some(Message::Badge(Badge::Count(4))));
        assert_eq!(parse(r#"{"kind":"badge","count":0}"#), Some(Message::Badge(Badge::Count(0))));
        assert_eq!(parse(r#"{"kind":"badge","count":null}"#), Some(Message::Badge(Badge::Flag)));
        assert_eq!(parse(r#"{"kind":"badge","count":2.9}"#), Some(Message::Badge(Badge::Count(2))));
        assert_eq!(parse(r#"{"kind":"badge","count":-1}"#), None);
        assert_eq!(parse(r#"{"kind":"badge","count":"many"}"#), None);
    }

    #[test]
    fn the_page_reports_its_huddle_for_the_mini_window() {
        let long = "n".repeat(500);
        let text = serde_json::json!({ "kind": "huddle", "state": { "title": " #launch ", "status": "2 people", "muted": true,
            "people": [{ "name": long, "speaking": true }, { "name": "Ada" }] } }).to_string();
        let Some(Message::Huddle(Some(view))) = parse(&text) else { panic!("{text}") };
        assert_eq!((view.title.as_str(), view.muted, view.camera), ("#launch", true, false));
        assert_eq!(view.people[0].name.chars().count(), 61, "clipped, with an ellipsis");
        assert!(view.people[0].speaking && !view.people[1].speaking);
        assert_eq!(parse(r#"{"kind":"huddle","state":null}"#), Some(Message::Huddle(None)));
        assert_eq!(parse(r#"{"kind":"huddle"}"#), Some(Message::Huddle(None)));
        assert_eq!(parse(r#"{"kind":"huddle","state":{"people":[]}}"#), None, "no title");
        assert_eq!(parse(r#"{"kind":"huddleMini","op":"resize","edge":"nw"}"#), Some(Message::HuddleMini(crate::mini::Op::Resize(tao::window::ResizeDirection::NorthWest))));
        assert_eq!(parse(r#"{"kind":"huddleMini","op":"close"}"#), None);
    }

    #[test]
    fn other_messages_and_junk() {
        assert_eq!(parse(r#"{"kind":"open","url":"https://github.com"}"#), Some(Message::Open("https://github.com".into())));
        assert_eq!(parse(r#"{"kind":"latest","json":"{\"version\":\"0.2.0\"}"}"#), Some(Message::Latest(r#"{"version":"0.2.0"}"#.into())));
        assert_eq!(parse(r#"{"kind":"server","url":"orbit.example.com"}"#), Some(Message::Server("orbit.example.com".into())));
        assert_eq!(parse(r#"{"kind":"log","text":" voice: denied "}"#), Some(Message::Log("voice: denied".into())));
        assert_eq!(parse(r#"{"kind":"speech","action":"start","id":2,"lang":"de-CH"}"#), Some(Message::Speech(speech::Command::Start { id: 2, lang: "de-CH".into() })));
        assert_eq!(parse(r#"{"kind":"speech","action":"start","id":2,"lang":"x; del *"}"#), Some(Message::Speech(speech::Command::Start { id: 2, lang: String::new() })));
        assert_eq!(parse(r#"{"kind":"speech","action":"stop","id":2}"#), Some(Message::Speech(speech::Command::Stop { id: 2 })));
        assert_eq!(parse(r#"{"kind":"speech","action":"eval","id":2}"#), None);
        assert_eq!(parse(r#"{"kind":"ready"}"#), Some(Message::Ready));
        assert_eq!(parse(r#"{"kind":"action","name":"autostart","on":true}"#), Some(Message::Action(Action::Autostart(true))));
        assert_eq!(parse(r#"{"kind":"action","name":"autostart"}"#), Some(Message::Action(Action::Autostart(false))), "no `on` turns it off");
        // 0.1.23: the browser's switches are gone; an older page that still sends them changes nothing
        for name in ["links", "agentBrowser", "savePasswords"] {
            assert_eq!(parse(&format!(r#"{{"kind":"action","name":"{name}","on":false}}"#)), None, "{name}");
        }
        assert!(matches!(parse(r#"{"kind":"agent","command":{"id":"a1","tool":"browser_snapshot"}}"#), Some(Message::Agent(json)) if json.contains("browser_snapshot")));
        assert_eq!(parse(r#"{"kind":"agent","command":"browser_snapshot"}"#), None);
        assert_eq!(
            parse(r#"{"kind":"openApp","key":"app:w1:shop","name":" Shop ","url":"https://shop.example/admin"}"#),
            Some(Message::OpenApp { key: "app:w1:shop".into(), name: "Shop".into(), url: "https://shop.example/admin".into() })
        );
        assert_eq!(parse(r#"{"kind":"openApp","key":"","name":"Shop","url":"https://shop.example/"}"#), None);
        assert_eq!(
            parse(r#"{"kind":"signedIn","tab":3,"location":"","url":"https://o.test/oauth/authorize?x"}"#),
            Some(Message::SignedIn { tab: 3, location: None, url: "https://o.test/oauth/authorize?x".into() })
        );
        assert_eq!(parse(r#"{"kind":"action","name":"togglePanel"}"#), Some(Message::Action(Action::TogglePanel)));
        assert_eq!(parse(r#"{"kind":"action","name":"fullPanel"}"#), Some(Message::Action(Action::FullPanel)));
        assert_eq!(parse(r#"{"kind":"action","name":"update"}"#), Some(Message::Action(Action::Update)));
        assert_eq!(parse(r#"{"kind":"action","name":"home"}"#), Some(Message::Action(Action::Home)));
        assert_eq!(parse(r#"{"kind":"action","name":"format-disk"}"#), None);
        assert_eq!(parse(&format!(r#"{{"kind":"open","url":"https://x/{}"}}"#, "a".repeat(MAX_URL))), None);
        for junk in ["", "null", "[]", r#"{"kind":"eval","code":"rm -rf"}"#, r#"{"title":"no kind"}"#, "{broken"] {
            assert_eq!(parse(junk), None, "{junk}");
        }
    }

    #[test]
    fn the_badge_counts_unseen_notices_until_the_web_app_sends_its_own() {
        let mut unread = Unread::default();
        assert_eq!(unread.label(), None);
        unread.notified(true);
        assert_eq!(unread.label(), None, "the person is looking at the window");
        unread.notified(false);
        unread.notified(false);
        assert_eq!(unread.label().as_deref(), Some("2"));
        unread.seen();
        assert_eq!(unread.label(), None);

        unread.notified(false);
        unread.set_web(Badge::Count(7));
        assert_eq!(unread.label().as_deref(), Some("7"), "the web app's count wins");
        unread.seen();
        assert_eq!(unread.label().as_deref(), Some("7"), "only reading in the app lowers it");
        unread.set_web(Badge::Count(120));
        assert_eq!(unread.label().as_deref(), Some("99+"));
        unread.set_web(Badge::Flag);
        assert_eq!(unread.label().as_deref(), Some("•"));
        unread.set_web(Badge::Count(0));
        assert_eq!(unread.label(), None);

        unread.reset();
        unread.notified(false);
        assert_eq!(unread.label().as_deref(), Some("1"), "after a reset the notices count again");
    }

    #[test]
    fn the_script_names_the_server() {
        let js = script("https://orbit.example.com");
        assert!(js.contains(r#"const ORIGIN = "https://orbit.example.com""#));
        assert!(!js.contains("__ORBIT_ORIGIN__"));
        assert!(js.contains(&format!(r#"const APP = "{}""#, env!("CARGO_PKG_VERSION"))), "the page can show the app's version");
    }
}
