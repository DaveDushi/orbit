//! Windows: a page that stops responding comes back by itself. WebView2 reports a hung page (`ProcessFailed`,
//! "render process unresponsive", after the person tried to use it) but does nothing about it, and a reload stays in
//! the hung renderer. So the app ends the renderer processes of its own WebView2 environment (never another app's)
//! and reloads the page when WebView2 reports the renderer gone. A renderer that ends by itself (out of memory) is
//! reloaded too. At most `MAX` recoveries in `WINDOW`, so a page that hangs again at once cannot loop; each step goes
//! to the diagnostics log (2026-12-09: a page loop had frozen the app).

use std::collections::VecDeque;
use std::time::{Duration, Instant};

const MAX: usize = 3;
const WINDOW: Duration = Duration::from_secs(10 * 60);

/// The recoveries of the last `WINDOW`.
#[derive(Default)]
pub struct Budget(VecDeque<Instant>);

impl Budget {
    /// Takes one recovery at `now`, or returns false when `MAX` were taken in the last `WINDOW`.
    pub fn take(&mut self, now: Instant) -> bool {
        while self.0.front().is_some_and(|at| now.duration_since(*at) >= WINDOW) {
            self.0.pop_front();
        }
        if self.0.len() >= MAX {
            return false;
        }
        self.0.push_back(now);
        true
    }
}

#[cfg(windows)]
pub use win::watch;

#[cfg(windows)]
mod win {
    use std::time::{Duration, Instant};

    use webview2_com::Microsoft::Web::WebView2::Win32::{
        COREWEBVIEW2_PROCESS_FAILED_KIND, COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED,
        COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE, COREWEBVIEW2_PROCESS_KIND,
        COREWEBVIEW2_PROCESS_KIND_RENDERER, ICoreWebView2Environment8,
    };
    use webview2_com::ProcessFailedEventHandler;
    use windows::core::Interface;
    use windows_sys::Win32::Foundation::CloseHandle;
    use windows_sys::Win32::System::Threading::{OpenProcess, PROCESS_TERMINATE, TerminateProcess};
    use wry::{WebView, WebViewExtWindows};

    use super::Budget;
    use crate::diagnostics;

    /// Watches the main web view's processes for the rest of the app's life.
    pub fn watch(webview: &WebView) {
        let environment = webview.environment().cast::<ICoreWebView2Environment8>().ok();
        let mut budget = Budget::default();
        // When the app ended the renderers: their exit is the recovery already counted. WebView2 repeats "unresponsive"
        // while the page hangs; those are not new hangs for a while.
        let mut ending: Option<Instant> = None;
        let mut token = 0i64;
        let added = unsafe {
            webview.webview().add_ProcessFailed(
                &ProcessFailedEventHandler::create(Box::new(move |sender, args| {
                    let (Some(sender), Some(args)) = (sender, args) else { return Ok(()) };
                    let mut kind = COREWEBVIEW2_PROCESS_FAILED_KIND::default();
                    args.ProcessFailedKind(&mut kind)?;
                    if kind == COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE {
                        if ending.is_some_and(|at| at.elapsed() < Duration::from_secs(30)) {
                            return Ok(());
                        }
                        if !budget.take(Instant::now()) {
                            diagnostics::log("page unresponsive: no recovery (3 in the last 10 minutes)");
                            return Ok(());
                        }
                        let ended = environment.as_ref().map_or(0, end_renderers);
                        diagnostics::log(&format!("page unresponsive: ended {ended} renderer process(es), the page reloads"));
                        if ended > 0 {
                            ending = Some(Instant::now());
                        } else {
                            sender.Reload()?;
                        }
                    } else if kind == COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED {
                        if ending.take().is_some() || budget.take(Instant::now()) {
                            diagnostics::log("page renderer gone: reload");
                            sender.Reload()?;
                        } else {
                            diagnostics::log("page renderer gone: no reload (3 in the last 10 minutes)");
                        }
                    } else {
                        diagnostics::log(&format!("web view process failed: kind {}", kind.0));
                    }
                    Ok(())
                })),
                &mut token,
            )
        };
        if let Err(e) = added {
            diagnostics::log(&format!("cannot watch the page for hangs: {e}"));
        }
    }

    /// Ends the renderer processes of this app's WebView2 environment. Returns how many it ended.
    fn end_renderers(environment: &ICoreWebView2Environment8) -> usize {
        let Ok(processes) = (unsafe { environment.GetProcessInfos() }) else { return 0 };
        let mut count = 0u32;
        if unsafe { processes.Count(&mut count) }.is_err() {
            return 0;
        }
        let mut ended = 0;
        for index in 0..count {
            let Ok(info) = (unsafe { processes.GetValueAtIndex(index) }) else { continue };
            let (mut kind, mut pid) = (COREWEBVIEW2_PROCESS_KIND::default(), 0i32);
            if unsafe { info.Kind(&mut kind) }.is_err() || kind != COREWEBVIEW2_PROCESS_KIND_RENDERER || unsafe { info.ProcessId(&mut pid) }.is_err() {
                continue;
            }
            // SAFETY: plain Win32 calls; the handle is checked and closed.
            unsafe {
                let process = OpenProcess(PROCESS_TERMINATE, 0, pid as u32);
                if process.is_null() {
                    continue;
                }
                if TerminateProcess(process, 1) != 0 {
                    ended += 1;
                }
                CloseHandle(process);
            }
        }
        ended
    }
}

#[cfg(test)]
mod tests {
    use std::time::{Duration, Instant};

    use super::Budget;

    #[test]
    fn three_recoveries_in_ten_minutes_then_none_until_the_first_is_old() {
        let start = Instant::now();
        let at = |secs| start + Duration::from_secs(secs);
        let mut budget = Budget::default();
        assert!(budget.take(at(0)));
        assert!(budget.take(at(5)));
        assert!(budget.take(at(10)));
        assert!(!budget.take(at(20)));
        assert!(!budget.take(at(599)));
        // Ten minutes after the first one, one more is allowed.
        assert!(budget.take(at(600)));
        assert!(!budget.take(at(601)));
    }
}
