//! Windows: a page that stops responding comes back by itself. WebView2 reports a hung page (`ProcessFailed`,
//! "render process unresponsive", after the person tried to use it) but does nothing about it, and a reload stays in
//! the hung renderer. So the app ends the renderer processes of its own WebView2 environment (never another app's)
//! and reloads the page when WebView2 reports the renderer gone. A renderer that ends by itself (out of memory) is
//! reloaded too. At most `MAX` recoveries in `WINDOW`, so a page that hangs again at once cannot loop; each step goes
//! to the diagnostics log (2026-12-09: a page loop had frozen the app).
//!
//! 0.1.26: every other failure goes to the log with its kind's name, reason, exit code and process (the audio service
//! of a huddle is a utility process), and when WebView2's browser process ends, the web view is dead for good: the
//! app starts again (once its run is older than [`RESTART_AFTER`], so a failure at each start cannot loop).

use std::collections::VecDeque;
use std::time::{Duration, Instant};

const MAX: usize = 3;
const WINDOW: Duration = Duration::from_secs(10 * 60);
/// The browser process failed this soon after the start: no restart (it would fail again).
pub const RESTART_AFTER: Duration = Duration::from_secs(60);

/// The name of a `COREWEBVIEW2_PROCESS_FAILED_KIND` for the log.
pub fn kind_name(kind: i32) -> &'static str {
    match kind {
        0 => "browser process exited",
        1 => "page renderer exited",
        2 => "page unresponsive",
        3 => "frame renderer exited",
        4 => "utility process exited",
        5 => "sandbox helper exited",
        6 => "GPU process exited",
        7 => "plugin process exited",
        8 => "plugin broker exited",
        _ => "unknown process exited",
    }
}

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

    use webview2_com::CoTaskMemPWSTR;
    use webview2_com::Microsoft::Web::WebView2::Win32::{
        COREWEBVIEW2_PROCESS_FAILED_KIND, COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED, COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED,
        COREWEBVIEW2_PROCESS_FAILED_REASON, ICoreWebView2ProcessFailedEventArgs, ICoreWebView2ProcessFailedEventArgs2,
        COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE, COREWEBVIEW2_PROCESS_KIND,
        COREWEBVIEW2_PROCESS_KIND_RENDERER, ICoreWebView2Environment8,
    };
    use webview2_com::ProcessFailedEventHandler;
    use windows::core::{Interface, PWSTR};
    use windows_sys::Win32::Foundation::CloseHandle;
    use windows_sys::Win32::System::Threading::{OpenProcess, PROCESS_TERMINATE, TerminateProcess};
    use wry::{WebView, WebViewExtWindows};

    use super::{Budget, RESTART_AFTER, kind_name};
    use crate::diagnostics;

    /// Watches the main web view's processes for the rest of the app's life. `restart`: WebView2's browser process
    /// ended; the app starts again.
    pub fn watch(webview: &WebView, restart: impl Fn() + 'static) {
        let started = Instant::now();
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
                    // a hung page repeats its event and has its own lines below
                    if kind != COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE {
                        diagnostics::log(&format!("web view: {} (kind {}){}", kind_name(kind.0), kind.0, details(&args)));
                    }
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
                    } else if kind == COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED {
                        if started.elapsed() >= RESTART_AFTER {
                            diagnostics::log("web view gone: Orbit starts again");
                            restart();
                        } else {
                            diagnostics::log("web view gone right after the start: no restart (quit and open Orbit again)");
                        }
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

    /// The failure's reason, exit code and process, when the runtime has them (`…EventArgs2`, runtime 1.0.1072+).
    fn details(args: &ICoreWebView2ProcessFailedEventArgs) -> String {
        let Ok(args) = args.cast::<ICoreWebView2ProcessFailedEventArgs2>() else { return String::new() };
        let (mut reason, mut code, mut description) = (COREWEBVIEW2_PROCESS_FAILED_REASON::default(), 0i32, PWSTR::null());
        unsafe {
            let _ = args.Reason(&mut reason);
            let _ = args.ExitCode(&mut code);
            let _ = args.ProcessDescription(&mut description);
        }
        let description = CoTaskMemPWSTR::from(description).to_string();
        format!(": reason {}, exit code {code:#x}{}", reason.0, if description.is_empty() { String::new() } else { format!(", process \"{description}\"") })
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
