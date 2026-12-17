//! The app's settings, a plain JSON file (`<config dir>/orbit-desktop/settings.json`): the server,
//! "Start with Windows" (off until the person turns it on) and the main window's place and size.
//! No secrets: the web view keeps the gateway and Orbit cookies in its own profile.

use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct Settings {
    /// The server's origin, as `ServerUrl::origin` wrote it.
    pub server: Option<String>,
    pub start_with_os: bool,
    pub window: Option<WindowState>,
    /// The first close said once that Orbit keeps running in the background.
    pub close_hint_shown: bool,
    // 0.1.23: links open in the Orbit browser, agents may use it (with the person's yes per task and site) and it saves
    // passwords, always: the old switches `links_outside`, `agent_browser` and `passwords_off` are gone, and a file
    // that still has them reads as all on (serde skips the unknown keys; the next save drops them).
    /// The browser panel's last view mode (0.1.16): full screen (`true`) or the side panel; absent until chosen.
    pub browser_full: Option<bool>,
    /// The huddle mini window's last place (outer position, physical pixels; 0.1.26).
    pub huddle_window: Option<(i32, i32)>,
    /// The huddle mini window's last width (logical pixels; 0.1.28, the height is 9/16 of it).
    pub huddle_window_width: Option<u32>,
}

/// The main window in physical pixels: the outer position and the inner size.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct WindowState {
    pub x: i32,
    pub y: i32,
    pub width: u32,
    pub height: u32,
    #[serde(default)]
    pub maximized: bool,
}

/// A monitor's area in physical pixels.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Area {
    pub x: i32,
    pub y: i32,
    pub width: u32,
    pub height: u32,
}

/// Servers that moved to another address. The old one answers every page with a redirect, so the app's
/// pages were never "the server's" (no bridge, update check or microphone grant there): use the new one.
const MOVED: &[(&str, &str)] = &[("https://orbit.wellrox.com", "https://orbit.easytomanage.com")];

pub const MIN_WIDTH: u32 = 480;
pub const MIN_HEIGHT: u32 = 360;
/// How much of the title bar must be on a monitor for the person to grab it.
const GRAB: i64 = 48;

impl WindowState {
    /// The place to save on close or quit. `current`: the window's place now, `None` while it is minimized
    /// (Windows then reports -32000, -32000). `normal`: the last place it had while it was neither
    /// maximized nor minimized, so a maximized or minimized window comes back where it was before.
    pub fn to_save(maximized: bool, current: Option<WindowState>, normal: Option<WindowState>) -> Option<WindowState> {
        let state = if maximized { normal.or(current) } else { current.or(normal) }?;
        Some(WindowState { maximized, ..state })
    }

    /// The saved window, if it still fits: at least the minimum size, no larger than the largest
    /// monitor, and its top edge reachable on one of `monitors` (a monitor that was unplugged must
    /// not leave the window off screen). `None`: let the OS place a default window.
    pub fn fit(self, monitors: &[Area]) -> Option<WindowState> {
        let widest = monitors.iter().map(|m| m.width).max()?;
        let tallest = monitors.iter().map(|m| m.height).max()?;
        let state = WindowState {
            width: self.width.clamp(MIN_WIDTH, widest.max(MIN_WIDTH)),
            height: self.height.clamp(MIN_HEIGHT, tallest.max(MIN_HEIGHT)),
            ..self
        };
        let (left, top, right) = (i64::from(state.x), i64::from(state.y), i64::from(state.x) + i64::from(state.width));
        let reachable = monitors.iter().any(|m| {
            let (m_left, m_top) = (i64::from(m.x), i64::from(m.y));
            let (m_right, m_bottom) = (m_left + i64::from(m.width), m_top + i64::from(m.height));
            top >= m_top && top + GRAB <= m_bottom && right.min(m_right) - left.max(m_left) >= GRAB
        });
        reachable.then_some(state)
    }
}

impl Settings {
    /// The settings in `path`; a missing or unreadable file gives the defaults (a broken file
    /// must not stop the app).
    pub fn load_from(path: &Path) -> Settings {
        let mut settings: Settings =
            std::fs::read_to_string(path).ok().and_then(|text| serde_json::from_str(&text).ok()).unwrap_or_default();
        if let Some(server) = settings.server.as_deref()
            && let Some((_, to)) = MOVED.iter().find(|(from, _)| *from == server)
        {
            settings.server = Some((*to).to_owned());
        }
        settings
    }

    pub fn save_to(&self, path: &Path) -> std::io::Result<()> {
        if let Some(dir) = path.parent() {
            std::fs::create_dir_all(dir)?;
        }
        // Write then rename: a crash mid-write keeps the old file.
        let next = path.with_extension("json.next");
        std::fs::write(&next, serde_json::to_vec_pretty(self).expect("plain data serializes"))?;
        std::fs::rename(next, path)
    }

    pub fn load() -> Settings {
        path().map(|p| Settings::load_from(&p)).unwrap_or_default()
    }

    pub fn save(&self) {
        if let Some(path) = path()
            && let Err(e) = self.save_to(&path)
        {
            eprintln!("orbit-desktop: cannot save {}: {e}", path.display());
        }
    }
}

fn path() -> Option<PathBuf> {
    Some(dirs::config_dir()?.join("orbit-desktop").join("settings.json"))
}

#[cfg(test)]
mod tests {
    use super::*;

    const LAPTOP: Area = Area { x: 0, y: 0, width: 1920, height: 1080 };
    const RIGHT: Area = Area { x: 1920, y: 0, width: 2560, height: 1440 };

    fn window(x: i32, y: i32, width: u32, height: u32) -> WindowState {
        WindowState { x, y, width, height, maximized: false }
    }

    #[test]
    fn a_window_on_screen_comes_back_as_it_was() {
        let saved = WindowState { maximized: true, ..window(100, 80, 1200, 800) };
        assert_eq!(saved.fit(&[LAPTOP]), Some(saved));
        assert_eq!(window(2000, 100, 1400, 900).fit(&[LAPTOP, RIGHT]), Some(window(2000, 100, 1400, 900)));
    }

    #[test]
    fn a_window_on_an_unplugged_monitor_or_off_screen_is_placed_again() {
        assert_eq!(window(2000, 100, 1400, 900).fit(&[LAPTOP]), None, "the right monitor is gone");
        assert_eq!(window(-5000, 100, 800, 600).fit(&[LAPTOP]), None);
        assert_eq!(window(100, -300, 800, 600).fit(&[LAPTOP]), None, "title bar above the screen");
        assert_eq!(window(100, 1060, 800, 600).fit(&[LAPTOP]), None, "title bar below the screen");
        assert_eq!(window(1900, 100, 800, 600).fit(&[LAPTOP]), None, "only 20 px left to grab");
        assert_eq!(window(100, 100, 800, 600).fit(&[]), None, "no monitor known");
    }

    #[test]
    fn a_minimized_or_maximized_window_saves_its_last_normal_place() {
        let normal = window(100, 80, 1200, 800);
        let moved = window(300, 200, 1000, 700);
        assert_eq!(WindowState::to_save(false, Some(moved), Some(normal)), Some(moved));
        assert_eq!(WindowState::to_save(false, None, Some(normal)), Some(normal), "minimized: the place before");
        assert_eq!(WindowState::to_save(true, Some(window(0, 0, 1920, 1040)), Some(normal)), Some(WindowState { maximized: true, ..normal }));
        assert_eq!(WindowState::to_save(true, Some(moved), None), Some(WindowState { maximized: true, ..moved }), "maximized from the start");
        assert_eq!(WindowState::to_save(false, None, None), None, "nothing known: keep the saved place");
    }

    #[test]
    fn sizes_are_kept_between_the_minimum_and_the_largest_monitor() {
        assert_eq!(window(0, 0, 100, 50).fit(&[LAPTOP]), Some(window(0, 0, MIN_WIDTH, MIN_HEIGHT)));
        assert_eq!(window(0, 0, 9000, 9000).fit(&[LAPTOP]), Some(window(0, 0, 1920, 1080)));
    }

    #[test]
    fn start_with_the_os_is_off_until_turned_on_and_survives_a_restart() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("orbit-desktop").join("settings.json");
        let fresh = Settings::load_from(&path);
        assert!(!fresh.start_with_os, "off by default");
        assert_eq!(fresh, Settings::default());

        let settings = Settings { server: Some("https://orbit.example.com".into()), start_with_os: true, window: Some(window(10, 20, 900, 700)), close_hint_shown: true, browser_full: Some(true), huddle_window: Some((-1200, 40)), huddle_window_width: Some(400) };
        settings.save_to(&path).unwrap();
        assert_eq!(Settings::load_from(&path), settings);

        // An older file without the newer keys, and a broken file, both read as defaults where they lack a value.
        std::fs::write(&path, r#"{"server":"https://orbit.example.com"}"#).unwrap();
        assert_eq!(Settings::load_from(&path), Settings { server: Some("https://orbit.example.com".into()), ..Settings::default() });
        std::fs::write(&path, r#"{"server":"https://orbit.wellrox.com","start_with_os":true}"#).unwrap();
        assert_eq!(
            Settings::load_from(&path),
            Settings { server: Some("https://orbit.easytomanage.com".into()), start_with_os: true, ..Settings::default() },
            "a moved server loads as its new address"
        );
        // 0.1.23: the old "off" switches of the browser are gone: a file with them reads as all on, and saves without them
        std::fs::write(&path, r#"{"server":"https://orbit.example.com","links_outside":true,"agent_browser":false,"passwords_off":true}"#).unwrap();
        let old = Settings::load_from(&path);
        assert_eq!(old, Settings { server: Some("https://orbit.example.com".into()), ..Settings::default() });
        old.save_to(&path).unwrap();
        let text = std::fs::read_to_string(&path).unwrap();
        assert!(!text.contains("links_outside") && !text.contains("agent_browser") && !text.contains("passwords_off"), "{text}");
        std::fs::write(&path, "{not json").unwrap();
        assert_eq!(Settings::load_from(&path), Settings::default());
    }
}
