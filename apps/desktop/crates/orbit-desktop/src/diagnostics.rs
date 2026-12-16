//! A small log for reports from people's machines: what the app sees and we cannot test here (the WebView2
//! version, its permission requests, the page's voice input errors). `<local data dir>/orbit-desktop/diagnostics.log`,
//! opened from the tray menu. It holds no message text and no cookies; above 64 KB it moves to `diagnostics.old.log`
//! and starts again.
//!
//! 0.1.26: a crash leaves a trace. A panic writes its message, place and backtrace here before the app ends (a panic
//! in a window or WebView2 callback ends the whole process, Rust cannot unwind through it), and a run marker tells the
//! next start that the last run ended without a quit (a crash in native code, a kill, or Windows shutting down).

use std::io::Write;
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

const MAX_LEN: u64 = 64 * 1024;

fn dir() -> Option<PathBuf> {
    Some(dirs::data_local_dir()?.join("orbit-desktop"))
}

pub fn path() -> Option<PathBuf> {
    Some(dir()?.join("diagnostics.log"))
}

/// Appends one line, after the time in Unix seconds.
pub fn log(line: &str) {
    let Some(path) = path() else { return };
    append(&path, now(), line);
}

fn now() -> u64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map_or(0, |d| d.as_secs())
}

fn append(path: &Path, secs: u64, line: &str) {
    if let Some(dir) = path.parent() {
        let _ = std::fs::create_dir_all(dir);
    }
    if std::fs::metadata(path).is_ok_and(|m| m.len() > MAX_LEN) {
        let _ = std::fs::rename(path, path.with_extension("old.log"));
    }
    if let Ok(mut file) = std::fs::OpenOptions::new().create(true).append(true).open(path) {
        let _ = writeln!(file, "{secs} {}", line.replace(['\r', '\n'], " "));
    }
}

/// Logs every panic, on any thread, with its backtrace (release builds have no symbols: the frames are addresses,
/// the panic's file and line are always there). The default hook still runs after it.
pub fn log_panics() {
    let default = std::panic::take_hook();
    std::panic::set_hook(Box::new(move |info| {
        let message = info.payload().downcast_ref::<&str>().map(|s| (*s).to_owned()).or_else(|| info.payload().downcast_ref::<String>().cloned()).unwrap_or_default();
        let place = info.location().map(|l| format!("{}:{}", l.file(), l.line())).unwrap_or_default();
        let thread = std::thread::current().name().unwrap_or("unnamed").to_owned();
        log(&format!("PANIC on thread {thread} at {place}: {message}"));
        log(&format!("backtrace: {}", backtrace_line(&std::backtrace::Backtrace::force_capture().to_string())));
        default(info);
    }));
}

/// A backtrace on one line, at most 80 lines of it, without the standard library's source lines.
fn backtrace_line(trace: &str) -> String {
    trace
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty() && !l.starts_with("at /rustc/"))
        .take(80)
        .collect::<Vec<_>>()
        .join(" | ")
}

/// The run marker: there while the app runs, removed by a normal end (quit, update, restart).
pub struct RunMarker(PathBuf);

impl RunMarker {
    /// Logs when the last run did not end normally, then marks this run.
    pub fn start(version: &str) -> Option<RunMarker> {
        let path = dir()?.join("running");
        if let Some(line) = Self::check(&path, version) {
            log(&line);
        }
        Some(RunMarker(path))
    }

    /// The log line about the last run (`None` after a normal end); writes this run's marker.
    fn check(path: &Path, version: &str) -> Option<String> {
        let last = std::fs::read_to_string(path).ok();
        if let Some(dir) = path.parent() {
            let _ = std::fs::create_dir_all(dir);
        }
        let _ = std::fs::write(path, format!("{} {version}", now()));
        let last = last?;
        let (started, version) = last.trim().split_once(' ').unwrap_or((last.trim(), "?"));
        Some(format!("last run ended unexpectedly: Orbit {version} started at {started} and did not quit (a crash, a kill, or Windows shut down; see the lines above)"))
    }

    /// A normal end.
    pub fn finish(&self) {
        let _ = std::fs::remove_file(&self.0);
    }
}

#[cfg(test)]
mod tests {
    use super::{RunMarker, append, backtrace_line};

    #[test]
    fn a_marker_left_behind_is_reported_once() {
        let dir = tempfile::tempdir().expect("a temp dir");
        let path = dir.path().join("running");
        assert_eq!(RunMarker::check(&path, "0.1.26"), None, "the first run");
        let line = RunMarker::check(&path, "0.1.26").expect("the first run did not finish");
        assert!(line.contains("Orbit 0.1.26 started at"), "{line}");
        RunMarker(path.clone()).finish();
        assert_eq!(RunMarker::check(&path, "0.1.26"), None, "a normal end");
    }

    #[test]
    fn a_full_log_keeps_its_old_part() {
        let dir = tempfile::tempdir().expect("a temp dir");
        let path = dir.path().join("diagnostics.log");
        std::fs::write(&path, vec![b'x'; 70 * 1024]).expect("written");
        append(&path, 7, "after");
        assert_eq!(std::fs::read_to_string(&path).expect("read"), "7 after\n");
        assert_eq!(std::fs::metadata(dir.path().join("diagnostics.old.log")).expect("kept").len(), 70 * 1024);
    }

    #[test]
    fn a_backtrace_goes_on_one_line() {
        let trace = "   0: orbit_desktop::shell::run\n             at /rustc/abc/library/core.rs:1\n   1: main\n";
        assert_eq!(backtrace_line(trace), "0: orbit_desktop::shell::run | 1: main");
    }
}
