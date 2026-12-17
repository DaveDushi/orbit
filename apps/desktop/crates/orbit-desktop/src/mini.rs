//! The huddle's mini window (0.1.28): while the person is in a huddle and the main window is minimized, hidden or
//! behind another app, a small always-on-top window shows the app's huddle window: the speaker's camera or a shared
//! screen, the person's own camera in a corner, and mute, camera, leave and "back to Orbit" (as Zoom, Teams, Slack and
//! Meet do).
//!
//! The Orbit page draws it: the window's web view is a popup of the main web view. The app makes the window (hidden,
//! no title bar) and asks the page (`orbit-huddle-mini` event `open`); the page calls `window.open(URL)`; the main web
//! view's new-window request gives the page this window's web view (WebView2 `NewWindowRequested` + `SetNewWindow`,
//! wry `NewWindowResponse::Create`), so the popup is a window of the same page: same origin, same process, and the
//! call's own video tracks play in it. The page says `ready` once it drew, then the window shows. Its buttons run in
//! the page; moving, resizing and "back to Orbit" come over the bridge (`Op`). The window goes away when the main
//! window is in front again or the huddle ends. Its place and width are saved (`settings`), checked against the
//! monitors at each open.
//!
//! Not Document Picture-in-Picture: WebView2 documents no support for it, it needs a click, and Chromium opens it by
//! itself only on a tab switch, never on a minimize. Not a second call session for the window: more traffic to pay
//! and a second participant to hide. Why, with sources: `.ai/huddles.md` ("Out of sight").
//!
//! Windows: rounded corners (DWM, Windows 11) and a shadow; a resize keeps the picture at 16:9 (`height_for`), between
//! `MIN_WIDTH` and `MAX_WIDTH`;
//! after a move the window snaps to the work area's edges. macOS (parked): no mini window yet, its new-window
//! response needs the opener's configuration (`WebViewBuilderExtMacos::with_webview_configuration`).

use std::cell::RefCell;
use std::rc::Rc;

use tao::dpi::{LogicalSize, PhysicalPosition};
use tao::event_loop::EventLoopWindowTarget;
use tao::window::{ResizeDirection, Window, WindowBuilder, WindowId};
use wry::{NewWindowFeatures, NewWindowResponse, WebView, WebViewBuilder};

use crate::settings::Area;

/// The address the page opens for the mini window (`apps/web/src/lib/desktopApp.ts` `DESKTOP_MINI_URL`).
pub const URL: &str = "about:blank#orbit-huddle-mini";
/// Whether this platform has the mini window.
pub const SUPPORTED: bool = cfg!(any(windows, target_os = "linux"));
/// Widths in logical pixels (the height follows, `height_for`).
pub const WIDTH: f64 = 320.0;
pub const MIN_WIDTH: f64 = 240.0;
pub const MAX_WIDTH: f64 = 640.0;
/// The page's huddle window around its 16:9 picture (`HuddleMini.tsx`, logical pixels): padding left and right; the
/// padding, the header, the buttons and the gaps above and below.
const SIDES: f64 = 16.0;
const CHROME: f64 = 84.0;

/// The window's height for a width (logical or physical with `scale`): the picture at 16:9 plus the page's header and
/// buttons.
pub fn height_for(width: f64, scale: f64) -> f64 {
    (width - SIDES * scale) * 9.0 / 16.0 + CHROME * scale
}
/// Room from the monitor's edges (and the taskbar) for the first place.
const MARGIN: i32 = 24;
const TASKBAR: i32 = 56;
/// The gap to a work area's edge after a snap, and how near the edge the window must come to snap (logical pixels).
const SNAP_GAP: f64 = 12.0;
const SNAP_REACH: f64 = 40.0;
/// The window before the page drew: the dark theme's background (`--background`, `oklch(0.145 0 0)`).
const BACKGROUND: (u8, u8, u8, u8) = (10, 10, 10, 255);

/// The mini window, shared with the main web view's new-window handler, which builds its web view.
pub type Slot = Rc<RefCell<Option<Mini>>>;

/// What the page asks of the window (bridge `huddleMini`).
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Op {
    /// The page drew into the window: show it.
    Ready,
    /// Back to Orbit.
    Show,
    /// Move the window with the mouse (the button is down on the picture).
    Drag,
    /// Resize it from an edge or a corner.
    Resize(ResizeDirection),
}

impl Op {
    pub fn parse(op: &str, edge: &str) -> Option<Op> {
        Some(match op {
            "ready" => Op::Ready,
            "show" => Op::Show,
            "drag" => Op::Drag,
            "resize" => Op::Resize(match edge {
                "n" => ResizeDirection::North,
                "s" => ResizeDirection::South,
                "e" => ResizeDirection::East,
                "w" => ResizeDirection::West,
                "ne" => ResizeDirection::NorthEast,
                "nw" => ResizeDirection::NorthWest,
                "se" => ResizeDirection::SouthEast,
                "sw" => ResizeDirection::SouthWest,
                _ => return None,
            }),
            _ => return None,
        })
    }
}

pub struct Mini {
    // the web view before its window (it is dropped first); `None` until the page opened it
    webview: Option<WebView>,
    window: Window,
    /// The page drew into it.
    ready: bool,
    shown: bool,
}

impl Mini {
    /// Builds the window, hidden and empty. `at`: its saved place, if it is still on a monitor; `width`: its saved
    /// width (logical pixels).
    pub fn new<T: 'static>(target: &EventLoopWindowTarget<T>, at: Option<(i32, i32)>, width: Option<u32>, monitors: &[Area]) -> Result<Mini, String> {
        let width = width.map_or(WIDTH, f64::from).clamp(MIN_WIDTH, MAX_WIDTH);
        let mut builder = WindowBuilder::new()
            .with_title("Orbit huddle")
            .with_visible(false)
            .with_focused(false)
            .with_decorations(false)
            .with_resizable(true)
            .with_minimizable(false)
            .with_maximizable(false)
            .with_always_on_top(true)
            .with_inner_size(LogicalSize::new(width, height_for(width, 1.0).round()));
        #[cfg(windows)]
        {
            use tao::platform::windows::WindowBuilderExtWindows;
            builder = builder.with_skip_taskbar(true).with_undecorated_shadow(true);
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
        #[cfg(windows)]
        {
            use tao::platform::windows::WindowExtWindows;
            native::style(window.hwnd());
        }
        Ok(Mini { webview: None, window, ready: false, shown: false })
    }

    pub fn id(&self) -> WindowId {
        self.window.id()
    }

    /// The page drew into the window.
    pub fn set_ready(&mut self) {
        self.ready = self.webview.is_some();
    }

    /// Shows or hides it (it shows only once the page drew). Showing never takes the focus from the app the person
    /// works in.
    pub fn set_shown(&mut self, shown: bool) {
        let shown = shown && self.ready;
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

    pub fn drag(&self) {
        let _ = self.window.drag_window();
    }

    pub fn resize(&self, direction: ResizeDirection) {
        let _ = self.window.drag_resize_window(direction);
    }

    /// Its place now, to save.
    pub fn position(&self) -> Option<(i32, i32)> {
        self.window.outer_position().ok().map(|p| (p.x, p.y))
    }

    /// Its width now in logical pixels, to save.
    pub fn width(&self) -> u32 {
        let size = self.window.inner_size().to_logical::<f64>(self.window.scale_factor());
        size.width.clamp(MIN_WIDTH, MAX_WIDTH).round() as u32
    }
}

/// The page's `window.open(URL)` (the main web view's new-window handler): builds the web view of the window that the
/// app made and gives it to the page as its popup. Anything else, a second open or no window: no window (`Deny`).
pub fn open(slot: &Slot, features: NewWindowFeatures) -> NewWindowResponse {
    // the event loop holds the slot only between its own steps; never block in a web view callback
    let Ok(mut held) = slot.try_borrow_mut() else { return NewWindowResponse::Deny };
    let Some(mini) = held.as_mut().filter(|mini| mini.webview.is_none()) else { return NewWindowResponse::Deny };
    let builder = WebViewBuilder::new().with_background_color(BACKGROUND).with_focused(false);
    #[cfg(windows)]
    let built = {
        use wry::{WebViewBuilderExtWindows, WebViewExtWindows};
        builder.with_environment(features.opener.environment).build(&mini.window).map(|webview| {
            let handle = webview.webview();
            (webview, handle)
        })
    };
    #[cfg(target_os = "linux")]
    let built = {
        use tao::platform::unix::WindowExtUnix;
        use wry::{WebViewBuilderExtUnix, WebViewExtUnix};
        match mini.window.default_vbox() {
            Some(vbox) => builder.with_related_view(features.opener.webview).build_gtk(vbox).map(|webview| {
                let handle = webview.webview();
                (webview, handle)
            }),
            None => return NewWindowResponse::Deny,
        }
    };
    #[cfg(not(any(windows, target_os = "linux")))]
    let built: Result<(WebView, ()), String> = {
        let _ = (builder, features);
        Err("no mini window on this platform".into())
    };
    match built {
        #[cfg(any(windows, target_os = "linux"))]
        Ok((webview, handle)) => {
            mini.webview = Some(webview);
            NewWindowResponse::Create { webview: handle }
        }
        #[cfg(not(any(windows, target_os = "linux")))]
        Ok(_) => NewWindowResponse::Deny,
        Err(e) => {
            crate::diagnostics::log(&format!("huddle mini window: no web view: {e}"));
            NewWindowResponse::Deny
        }
    }
}

/// Whether the mini window at `x`, `y` has its top on a monitor (a monitor that was unplugged must not leave it off
/// screen).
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

/// A window's or work area's rectangle, physical pixels.
#[cfg_attr(not(windows), allow(dead_code))]
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Rect {
    pub left: i32,
    pub top: i32,
    pub right: i32,
    pub bottom: i32,
}

/// The side or corner a resize drags (Windows `WMSZ_*`).
#[cfg_attr(not(windows), allow(dead_code))]
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Edge {
    Left = 1,
    Right,
    Top,
    TopLeft,
    TopRight,
    Bottom,
    BottomLeft,
    BottomRight,
}

/// The rectangle of a resize, its picture kept at 16:9 and its width between the limits (`scale`: the monitor's DPI scale). The side across
/// from the dragged one stays where it is; a top or bottom edge drives the size by the height, every other one by the
/// width.
#[cfg_attr(not(windows), allow(dead_code))]
pub fn fit(edge: Edge, rect: Rect, scale: f64) -> Rect {
    let (min, max) = ((MIN_WIDTH * scale).round() as i32, (MAX_WIDTH * scale).round() as i32);
    let by_height = matches!(edge, Edge::Top | Edge::Bottom);
    let width = if by_height { (f64::from(rect.bottom - rect.top) - CHROME * scale) * 16.0 / 9.0 + SIDES * scale } else { f64::from(rect.right - rect.left) };
    let width = (width.round() as i32).clamp(min, max);
    let height = height_for(f64::from(width), scale).round() as i32;
    let (left, right) = if matches!(edge, Edge::Left | Edge::TopLeft | Edge::BottomLeft) { (rect.right - width, rect.right) } else { (rect.left, rect.left + width) };
    let (top, bottom) = if matches!(edge, Edge::Top | Edge::TopLeft | Edge::TopRight) { (rect.bottom - height, rect.bottom) } else { (rect.top, rect.top + height) };
    Rect { left, top, right, bottom }
}

/// Where a moved window goes: to the work area's edge (with a small gap) when it came near it or went past it.
#[cfg_attr(not(windows), allow(dead_code))]
pub fn snap(rect: Rect, work: Rect, scale: f64) -> (i32, i32) {
    let (gap, reach) = ((SNAP_GAP * scale).round() as i32, (SNAP_REACH * scale).round() as i32);
    let (width, height) = (rect.right - rect.left, rect.bottom - rect.top);
    let x = if rect.left - work.left < reach {
        work.left + gap
    } else if work.right - rect.right < reach {
        work.right - gap - width
    } else {
        rect.left
    };
    let y = if rect.top - work.top < reach {
        work.top + gap
    } else if work.bottom - rect.bottom < reach {
        work.bottom - gap - height
    } else {
        rect.top
    };
    (x, y)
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

/// The Windows look and behaviour of the window: DWM's rounded corners, and a subclass that keeps the picture 16:9 while the
/// person resizes and snaps the window to the edges after a move.
#[cfg(windows)]
mod native {
    use std::ffi::c_void;

    use windows_sys::Win32::Foundation::{HWND, LPARAM, LRESULT, RECT, WPARAM};
    use windows_sys::Win32::Graphics::Dwm::{DWMWA_WINDOW_CORNER_PREFERENCE, DWMWCP_ROUND, DwmSetWindowAttribute};
    use windows_sys::Win32::Graphics::Gdi::{GetMonitorInfoW, MONITOR_DEFAULTTONEAREST, MONITORINFO, MonitorFromWindow};
    use windows_sys::Win32::UI::HiDpi::GetDpiForWindow;
    use windows_sys::Win32::UI::Shell::{DefSubclassProc, SetWindowSubclass};
    use windows_sys::Win32::UI::WindowsAndMessaging::{GetWindowRect, SWP_NOACTIVATE, SWP_NOSIZE, SWP_NOZORDER, SetWindowPos, WM_EXITSIZEMOVE, WM_SIZING};

    use super::{Edge, Rect, fit, snap};

    const SUBCLASS_ID: usize = 0x0b1d;

    pub fn style(hwnd: isize) {
        let hwnd = hwnd as HWND;
        let round = DWMWCP_ROUND;
        // SAFETY: plain Win32 calls on the window's own handle; `round` outlives the call, and the subclass procedure
        // is a `'static` function without data.
        unsafe {
            DwmSetWindowAttribute(hwnd, DWMWA_WINDOW_CORNER_PREFERENCE as u32, (&raw const round).cast::<c_void>(), size_of_val(&round) as u32);
            SetWindowSubclass(hwnd, Some(procedure), SUBCLASS_ID, 0);
        }
    }

    fn scale(hwnd: HWND) -> f64 {
        // SAFETY: a plain Win32 call on the window's own handle.
        let dpi = unsafe { GetDpiForWindow(hwnd) };
        if dpi == 0 { 1.0 } else { f64::from(dpi) / 96.0 }
    }

    const fn edge(sizing: usize) -> Option<Edge> {
        Some(match sizing {
            1 => Edge::Left,
            2 => Edge::Right,
            3 => Edge::Top,
            4 => Edge::TopLeft,
            5 => Edge::TopRight,
            6 => Edge::Bottom,
            7 => Edge::BottomLeft,
            8 => Edge::BottomRight,
            _ => return None,
        })
    }

    const fn ours(rect: &RECT) -> Rect {
        Rect { left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom }
    }

    unsafe extern "system" fn procedure(hwnd: HWND, message: u32, wparam: WPARAM, lparam: LPARAM, _id: usize, _data: usize) -> LRESULT {
        match message {
            WM_SIZING => {
                if let Some(edge) = edge(wparam) {
                    // SAFETY: for WM_SIZING, `lparam` points to the window's drag rectangle, which the handler may change.
                    let rect = unsafe { &mut *(lparam as *mut RECT) };
                    let fitted = fit(edge, ours(rect), scale(hwnd));
                    *rect = RECT { left: fitted.left, top: fitted.top, right: fitted.right, bottom: fitted.bottom };
                    return 1;
                }
            }
            WM_EXITSIZEMOVE => {
                let mut rect = RECT { left: 0, top: 0, right: 0, bottom: 0 };
                let mut info = MONITORINFO { cbSize: size_of::<MONITORINFO>() as u32, rcMonitor: rect, rcWork: rect, dwFlags: 0 };
                // SAFETY: plain Win32 calls on the window's own handle with structures that live on this stack.
                unsafe {
                    if GetWindowRect(hwnd, &mut rect) != 0 && GetMonitorInfoW(MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST), &mut info) != 0 {
                        let (x, y) = snap(ours(&rect), ours(&info.rcWork), scale(hwnd));
                        if (x, y) != (rect.left, rect.top) {
                            SetWindowPos(hwnd, std::ptr::null_mut(), x, y, 0, 0, SWP_NOSIZE | SWP_NOZORDER | SWP_NOACTIVATE);
                        }
                    }
                }
            }
            _ => {}
        }
        // SAFETY: the next procedure of the chain, with the message as it came.
        unsafe { DefSubclassProc(hwnd, message, wparam, lparam) }
    }
}

#[cfg(test)]
mod tests {
    use tao::dpi::{PhysicalPosition, PhysicalSize};
    use tao::window::ResizeDirection;

    use super::{Edge, Op, Rect, corner, fit, on_screen, snap};
    use crate::settings::Area;

    #[test]
    fn the_page_asks_for_known_things_only() {
        assert_eq!(Op::parse("ready", ""), Some(Op::Ready));
        assert_eq!(Op::parse("show", ""), Some(Op::Show));
        assert_eq!(Op::parse("drag", ""), Some(Op::Drag));
        assert_eq!(Op::parse("resize", "se"), Some(Op::Resize(ResizeDirection::SouthEast)));
        assert_eq!(Op::parse("resize", "up"), None);
        assert_eq!(Op::parse("close", ""), None);
    }

    #[test]
    fn a_saved_place_must_still_be_on_a_monitor() {
        let monitors = [Area { x: 0, y: 0, width: 1920, height: 1080 }];
        assert!(on_screen(1500, 800, &monitors));
        assert!(!on_screen(2500, 800, &monitors), "a monitor that was unplugged");
        assert!(!on_screen(100, -50, &monitors), "the top above the screen");
        assert!(!on_screen(100, 100, &[]));
    }

    #[test]
    fn the_first_place_is_the_bottom_right_corner() {
        let at = corner(PhysicalPosition::new(1920, 0), PhysicalSize::new(1920, 1080), (320, 255));
        assert_eq!((at.x, at.y), (1920 + 1920 - 320 - 24, 1080 - 255 - 24 - 56));
    }

    #[test]
    fn a_resize_keeps_the_picture_16_by_9_within_the_limits_and_the_far_side_stays() {
        // 400 wide: a picture of 384 × 216, with the header and buttons 300 high
        assert_eq!(super::height_for(400.0, 1.0), 300.0);
        let rect = Rect { left: 100, top: 100, right: 500, bottom: 300 };
        assert_eq!(fit(Edge::BottomRight, rect, 1.0), Rect { left: 100, top: 100, right: 500, bottom: 400 });
        assert_eq!(fit(Edge::TopLeft, rect, 1.0), Rect { left: 100, top: 0, right: 500, bottom: 300 }, "the bottom right corner stays");
        assert_eq!(fit(Edge::Bottom, Rect { left: 100, top: 100, right: 500, bottom: 400 }, 1.0), Rect { left: 100, top: 100, right: 500, bottom: 400 }, "by the height");
        let tiny = Rect { left: 0, top: 0, right: 50, bottom: 30 };
        assert_eq!(fit(Edge::Right, tiny, 1.5), Rect { left: 0, top: 0, right: 360, bottom: 315 }, "240 logical at 150 %");
        let huge = Rect { left: 0, top: 0, right: 2000, bottom: 1000 };
        assert_eq!(fit(Edge::Left, huge, 1.0).right - fit(Edge::Left, huge, 1.0).left, 640);
    }

    #[test]
    fn a_window_near_an_edge_snaps_to_it() {
        let work = Rect { left: 0, top: 0, right: 1920, bottom: 1040 };
        let window = |left: i32, top: i32| Rect { left, top, right: left + 320, bottom: top + 180 };
        assert_eq!(snap(window(30, 500), work, 1.0), (12, 500), "near the left edge");
        assert_eq!(snap(window(1580, 840), work, 1.0), (1920 - 12 - 320, 1040 - 12 - 180), "near the bottom right corner");
        assert_eq!(snap(window(800, 400), work, 1.0), (800, 400), "in the middle it stays");
        assert_eq!(snap(window(-200, -50), work, 2.0), (24, 24), "partly off the screen comes back");
    }
}
