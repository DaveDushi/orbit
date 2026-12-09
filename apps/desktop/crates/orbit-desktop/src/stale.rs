//! Windows: a WebView2 browser process that outlived its app still holds the web view profile, and the next start
//! hangs on it (2026-12-09: the page had frozen, Orbit was ended, its `msedgewebview2.exe` stayed). So before the web
//! view is made, the first start (`instance.rs`: no other Orbit runs) ends that process.
//!
//! Only the profile's own browser process is ended: WebView2 keeps `<profile>\EBWebView\lockfile` open in exactly
//! that process, and Restart Manager names the processes that hold the file. Other apps' `msedgewebview2.exe` do not
//! hold it. A holder that is not `msedgewebview2.exe` is never ended. The renderers end with their browser process.

use std::ffi::OsStr;
use std::os::windows::ffi::OsStrExt;
use std::path::Path;
use std::ptr::null;

use windows_sys::Win32::Foundation::{CloseHandle, ERROR_MORE_DATA, HANDLE, WAIT_OBJECT_0};
use windows_sys::Win32::System::RestartManager::{
    CCH_RM_SESSION_KEY, RM_PROCESS_INFO, RmEndSession, RmGetList, RmRegisterResources, RmStartSession,
};
use windows_sys::Win32::System::Threading::{
    OpenProcess, PROCESS_NAME_WIN32, PROCESS_QUERY_LIMITED_INFORMATION, PROCESS_SYNCHRONIZE, PROCESS_TERMINATE,
    QueryFullProcessImageNameW, TerminateProcess, WaitForSingleObject,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{MB_ICONERROR, MB_OK, MessageBoxW};

use crate::diagnostics;

/// How long a holder may take to end by itself (an app that just restarted, for an update or a new server).
const GRACE_MS: u32 = 3000;
/// How long an ended process may take to go.
const END_MS: u32 = 5000;

/// Frees the profile at `dir`, or tells the person and ends the app when that is not possible.
pub fn free_profile_or_exit(dir: &Path) {
    match free_profile(dir) {
        Ok(ended) if ended.is_empty() => {}
        Ok(ended) => diagnostics::log(&format!("start: freed the web view profile from a WebView2 process of an earlier start ({ended:?})")),
        Err(Check::Unknown(e)) => diagnostics::log(&format!("start: cannot check the web view profile: {e}")),
        Err(Check::Held(e)) => {
            diagnostics::log(&format!("start: the web view profile is still in use: {e}"));
            message(
                "Orbit cannot start: a part of an earlier Orbit window (\"Microsoft Edge WebView2\") still runs and \
                 could not be ended.\n\nEnd the \"Microsoft Edge WebView2\" processes under Orbit in Task Manager, or \
                 restart Windows, then start Orbit again.",
            );
            std::process::exit(1);
        }
    }
}

enum Check {
    /// Restart Manager failed: the app goes on (a hang is less likely than a false alarm).
    Unknown(String),
    /// A process holds the profile and was not ended.
    Held(String),
}

/// Ends the profile's leftover browser process. Returns the ids of the processes it ended.
fn free_profile(dir: &Path) -> Result<Vec<u32>, Check> {
    let lockfile = dir.join("EBWebView").join("lockfile");
    let mut ended = Vec::new();
    for pid in holders(&lockfile).map_err(|e| Check::Unknown(format!("Restart Manager error {e}")))? {
        // SAFETY: plain Win32 calls; the handle is checked and closed below.
        unsafe {
            let process = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_TERMINATE | PROCESS_SYNCHRONIZE, 0, pid);
            if process.is_null() {
                return Err(Check::Held(format!("process {pid} cannot be opened")));
            }
            let name = image_name(process);
            let gone = if WaitForSingleObject(process, GRACE_MS) == WAIT_OBJECT_0 {
                true
            } else if name.as_deref().is_some_and(is_webview2) {
                TerminateProcess(process, 1) != 0 && WaitForSingleObject(process, END_MS) == WAIT_OBJECT_0
            } else {
                false
            };
            CloseHandle(process);
            if !gone {
                return Err(Check::Held(format!("process {pid} ({})", name.as_deref().unwrap_or("unknown"))));
            }
            ended.push(pid);
        }
    }
    Ok(ended)
}

fn is_webview2(image: &str) -> bool {
    image.rsplit(['\\', '/']).next().is_some_and(|file| file.eq_ignore_ascii_case("msedgewebview2.exe"))
}

/// The ids of the processes that hold `file` open (none when the file does not exist).
fn holders(file: &Path) -> Result<Vec<u32>, u32> {
    let mut session = 0u32;
    let mut key = [0u16; CCH_RM_SESSION_KEY as usize + 1];
    // SAFETY: the out pointers live for the call; the session ends below.
    let started = unsafe { RmStartSession(&mut session, 0, key.as_mut_ptr()) };
    if started != 0 {
        return Err(started);
    }
    let name = wide(file.as_os_str());
    let names = [name.as_ptr()];
    // SAFETY: `names` and `infos` live for the calls, and `count` says how many entries `infos` has.
    let result = unsafe {
        match RmRegisterResources(session, 1, names.as_ptr(), 0, null(), 0, null()) {
            0 => {
                let mut infos: Vec<RM_PROCESS_INFO> = Vec::new();
                let mut result = Err(ERROR_MORE_DATA);
                // The list can grow between two calls; three tries are plenty for one file.
                for _ in 0..3 {
                    let (mut needed, mut count, mut reasons) = (0u32, infos.len() as u32, 0u32);
                    match RmGetList(session, &mut needed, &mut count, infos.as_mut_ptr(), &mut reasons) {
                        0 => {
                            result = Ok(infos[..count as usize].iter().map(|info| info.Process.dwProcessId).collect());
                            break;
                        }
                        ERROR_MORE_DATA => infos = vec![std::mem::zeroed(); needed as usize],
                        e => {
                            result = Err(e);
                            break;
                        }
                    }
                }
                result
            }
            e => Err(e),
        }
    };
    // SAFETY: the session was started above.
    unsafe { RmEndSession(session) };
    result
}

/// The full path of a process's program file.
fn image_name(process: HANDLE) -> Option<String> {
    let mut buffer = [0u16; 1024];
    let mut len = buffer.len() as u32;
    // SAFETY: `len` is the buffer's length in characters; the call writes at most that many.
    let ok = unsafe { QueryFullProcessImageNameW(process, PROCESS_NAME_WIN32, buffer.as_mut_ptr(), &mut len) };
    (ok != 0).then(|| String::from_utf16_lossy(&buffer[..len as usize]))
}

fn wide(text: &OsStr) -> Vec<u16> {
    text.encode_wide().chain(Some(0)).collect()
}

fn message(text: &str) {
    let (text, caption) = (wide(OsStr::new(text)), wide(OsStr::new("Orbit")));
    // SAFETY: both strings end with a 0 and live for the call.
    unsafe { MessageBoxW(std::ptr::null_mut(), text.as_ptr(), caption.as_ptr(), MB_OK | MB_ICONERROR) };
}

#[cfg(test)]
mod tests {
    use super::is_webview2;

    #[test]
    fn only_the_webview2_program_is_ended() {
        assert!(is_webview2(r"C:\Program Files (x86)\Microsoft\EdgeWebView\Application\131.0.2903.86\msedgewebview2.exe"));
        assert!(is_webview2(r"C:\X\MSEdgeWebView2.EXE"));
        assert!(!is_webview2(r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"));
        assert!(!is_webview2(r"C:\Users\a\AppData\Local\Orbit\Orbit.exe"));
        assert!(!is_webview2(r"C:\evil\msedgewebview2.exe.bak"));
    }
}
