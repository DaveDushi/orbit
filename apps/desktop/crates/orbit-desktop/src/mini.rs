//! The huddle's mini window (0.1.26): while the person is in a huddle and the main window is minimized, hidden or
//! behind another app, a small always-on-top window shows who is in it and who speaks, with mute, camera, leave and
//! "back to Orbit" (as Zoom, Teams and Slack do). The call itself stays in the main web view: the Orbit page sends
//! the huddle's state (`bridge::HuddleView`), this window's page (`assets/mini.html`) shows it, and its buttons go
//! back to the Orbit page as commands (`__orbitDesktop.huddleCommand`). It goes away when the main window is in front
//! again or the huddle ends. Its close button hides it until the main window was in front once more. Its place is
//! saved (`settings.huddle_window`) and checked against the monitors at each open.
//!
//! Not Document Picture-in-Picture: WebView2 documents no support for it, and Chromium opens it by itself only on a
//! tab switch, never when the window is minimized.

use tao::dpi::{LogicalSize, PhysicalPosition};
use tao::event_loop::EventLoopWindowTarget;
use tao::window::{Window, WindowBuilder, WindowId};
use wry::{WebContext, WebView, WebViewBuilder};

use crate::bridge::HuddleView;
use crate::settings::Area;

const MINI_HTML: &str = include_str!("../assets/mini.html");
pub const WIDTH: f64 = 300.0;
pub const HEIGHT: f64 = 150.0;
/// Room from the monitor's edges (and the taskbar) for the first place.
const MARGIN: i32 = 24;
const TASKBAR: i32 = 56;

/// A button of the mini window.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Command {
    /// Its page loaded: it wants the state.
    Ready,
    /// Back to Orbit (also a click on the window's background).
    Show,
    /// Commands for the Orbit page's huddle.
    Mute,
    Camera,
    Leave,
}

impl Command {
    pub fn parse(body: &str) -> Option<Command> {
        let value: serde_json::Value = serde_json::from_str(body).ok()?;
        Some(match value.get("cmd")?.as_str()? {
            "ready" => Command::Ready,
            "show" => Command::Show,
            "mute" => Command::Mute,
            "camera" => Command::Camera,
            "leave" => Command::Leave,
            _ => return None,
        })
    }

    /// The name the Orbit page's `huddleCommand` takes.
    pub fn page_name(self) -> Option<&'static str> {
        match self {
            Command::Mute => Some("mute"),
            Command::Camera => Some("camera"),
            Command::Leave => Some("leave"),
            Command::Ready | Command::Show => None,
        }
    }
}

pub struct Mini {
    // the web view before its window (it is dropped first)
    webview: WebView,
    window: Window,
    shown: bool,
}

impl Mini {
    /// Builds the window, hidden. `at`: its saved place, if it is still on a monitor.
    pub fn new<T: 'static>(target: &EventLoopWindowTarget<T>, context: &mut WebContext, at: Option<(i32, i32)>, monitors: &[Area], ipc: impl Fn(String) + 'static) -> Result<Mini, String> {
        let mut builder = WindowBuilder::new()
            .with_title("Orbit huddle")
            .with_visible(false)
            .with_focused(false)
            .with_resizable(false)
            .with_minimizable(false)
            .with_maximizable(false)
            .with_always_on_top(true)
            .with_inner_size(LogicalSize::new(WIDTH, HEIGHT));
        #[cfg(windows)]
        {
            use tao::platform::windows::WindowBuilderExtWindows;
            builder = builder.with_skip_taskbar(true);
        }
        if let Some((x, y)) = at.filter(|&(x, y)| on_screen(x, y, monitors)) {
            builder = builder.with_position(PhysicalPosition::new(x, y));
        }
        let window = builder.build(target).map_err(|e| e.to_string())?;
        if at.is_none_or(|(x, y)| !on_screen(x, y, monitors)) {
            let size = window.outer_size();
            if let Some(at) = window.current_monitor().or_else(|| window.primary_monitor()).map(|m| corner(m.position(), m.size(), (size.width, size.height))) {
                window.set_outer_position(at);
            }
        }
        let builder = WebViewBuilder::new_with_web_context(context).with_html(MINI_HTML).with_ipc_handler(move |request| ipc(request.into_body()));
        #[cfg(windows)]
        let builder = {
            use wry::WebViewBuilderExtWindows;
            // the same browser arguments as the main web view: WebView2 refuses a second set in one profile
            builder.with_additional_browser_args(crate::signin::WEBVIEW2_ARGS)
        };
        #[cfg(not(target_os = "linux"))]
        let webview = builder.build(&window);
        #[cfg(target_os = "linux")]
        let webview = {
            use tao::platform::unix::WindowExtUnix;
            use wry::WebViewBuilderExtUnix;
            builder.build_gtk(window.default_vbox().ok_or("no vbox")?)
        };
        Ok(Mini { webview: webview.map_err(|e| e.to_string())?, window, shown: false })
    }

    pub fn id(&self) -> WindowId {
        self.window.id()
    }

    pub fn render(&self, view: &HuddleView) {
        let json = serde_json::to_string(view).expect("plain data serializes");
        let _ = self.webview.evaluate_script(&format!("window.render && window.render({json})"));
    }

    /// Shows or hides it. Showing never takes the focus from the app the person works in.
    pub fn set_shown(&mut self, shown: bool) {
        if shown == self.shown {
            return;
        }
        self.shown = shown;
        #[cfg(windows)]
        {
            use tao::platform::windows::WindowExtWindows;
            use windows_sys::Win32::UI::WindowsAndMessaging::{SW_HIDE, SW_SHOWNOACTIVATE, ShowWindow};
            // SAFETY: a plain Win32 call on this window's own handle.
            unsafe { ShowWindow(self.window.hwnd() as _, if shown { SW_SHOWNOACTIVATE } else { SW_HIDE }) };
        }
        #[cfg(not(windows))]
        self.window.set_visible(shown);
    }

    pub fn shown(&self) -> bool {
        self.shown
    }

    /// Its place now, to save.
    pub fn position(&self) -> Option<(i32, i32)> {
        self.window.outer_position().ok().map(|p| (p.x, p.y))
    }
}

/// Whether the mini window at `x`, `y` has its title bar on a monitor (a monitor that was unplugged must not leave it
/// off screen).
pub fn on_screen(x: i32, y: i32, monitors: &[Area]) -> bool {
    monitors.iter().any(|m| {
        let (left, top) = (i64::from(m.x), i64::from(m.y));
        let (right, bottom) = (left + i64::from(m.width), top + i64::from(m.height));
        let (x, y) = (i64::from(x), i64::from(y));
        x >= left - 100 && x + 100 <= right && y >= top && y + 40 <= bottom
    })
}

/// The first place: the monitor's bottom right corner, above the taskbar.
fn corner(at: PhysicalPosition<i32>, monitor: tao::dpi::PhysicalSize<u32>, size: (u32, u32)) -> PhysicalPosition<i32> {
    let right = at.x + monitor.width as i32 - size.0 as i32 - MARGIN;
    let bottom = at.y + monitor.height as i32 - size.1 as i32 - MARGIN - TASKBAR;
    PhysicalPosition::new(right.max(at.x), bottom.max(at.y))
}

/// Whether the main window is in front: the person works in it. Windows: the foreground window (the page's web view
/// is a child of it, so a click in the page keeps it in front; tao's focus event does not, it ends when the web view
/// takes the keyboard focus).
pub fn in_front(window: &Window) -> bool {
    if !window.is_visible() || window.is_minimized() {
        return false;
    }
    #[cfg(windows)]
    {
        use tao::platform::windows::WindowExtWindows;
        // SAFETY: a plain Win32 call without arguments.
        let front = unsafe { windows_sys::Win32::UI::WindowsAndMessaging::GetForegroundWindow() };
        front as isize == window.hwnd()
    }
    #[cfg(not(windows))]
    window.is_focused()
}

#[cfg(test)]
mod tests {
    use tao::dpi::{PhysicalPosition, PhysicalSize};

    use super::{Command, corner, on_screen};
    use crate::settings::Area;

    #[test]
    fn the_buttons_become_commands() {
        assert_eq!(Command::parse(r#"{"cmd":"mute"}"#), Some(Command::Mute));
        assert_eq!(Command::parse(r#"{"cmd":"show"}"#), Some(Command::Show));
        assert_eq!(Command::parse(r#"{"cmd":"rm -rf"}"#), None);
        assert_eq!(Command::parse("nonsense"), None);
        assert_eq!(Command::Leave.page_name(), Some("leave"));
        assert_eq!(Command::Show.page_name(), None, "the app does it");
    }

    #[test]
    fn a_saved_place_must_still_be_on_a_monitor() {
        let monitors = [Area { x: 0, y: 0, width: 1920, height: 1080 }];
        assert!(on_screen(1500, 800, &monitors));
        assert!(!on_screen(2500, 800, &monitors), "a monitor that was unplugged");
        assert!(!on_screen(100, -50, &monitors), "the title bar above the screen");
        assert!(!on_screen(100, 100, &[]));
    }

    #[test]
    fn the_first_place_is_the_bottom_right_corner() {
        let at = corner(PhysicalPosition::new(1920, 0), PhysicalSize::new(1920, 1080), (300, 180));
        assert_eq!((at.x, at.y), (1920 + 1920 - 300 - 24, 1080 - 180 - 24 - 56));
    }
}
