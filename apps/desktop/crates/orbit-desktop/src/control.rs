//! The agent's trusted input and pictures (`agent_run.rs`). On Windows the app drives the agent's tab through the tab's
//! own, in-process Chrome DevTools Protocol (`ICoreWebView2::CallDevToolsProtocolMethod`), never through
//! `--remote-debugging-port`: that port has no authentication and would serve every tab and the whole profile to any
//! process on the PC. Only the fixed calls below are made; no DevTools call comes from outside.

use serde_json::{Value, json};

/// A click at a point of the page (CSS pixels of the viewport): move, press, release.
#[cfg_attr(not(windows), allow(dead_code))]
pub fn click_at_point(x: f64, y: f64) -> Vec<(&'static str, Value)> {
    let event = |kind: &str| json!({ "type": kind, "x": x, "y": y, "button": "left", "clickCount": 1 });
    vec![
        ("Input.dispatchMouseEvent", json!({ "type": "mouseMoved", "x": x, "y": y })),
        ("Input.dispatchMouseEvent", event("mousePressed")),
        ("Input.dispatchMouseEvent", event("mouseReleased")),
    ]
}

/// Enter in the focused field (a search box submits).
#[cfg_attr(not(windows), allow(dead_code))]
pub fn enter_key() -> Vec<(&'static str, Value)> {
    let key = |kind: &str| json!({ "type": kind, "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "nativeVirtualKeyCode": 13, "text": "\r" });
    vec![("Input.dispatchKeyEvent", key("keyDown")), ("Input.dispatchKeyEvent", json!({ "type": "keyUp", "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13 }))]
}

/// Windows: one DevTools call on a tab, in process. `done` gets the result's JSON text, on the UI thread.
#[cfg(windows)]
pub fn call(view: &wry::WebView, method: &str, params: &Value, done: impl FnOnce(Result<String, String>) + 'static) -> windows::core::Result<()> {
    use webview2_com::CallDevToolsProtocolMethodCompletedHandler;
    use windows::core::HSTRING;
    use wry::WebViewExtWindows;
    let handler = CallDevToolsProtocolMethodCompletedHandler::create(Box::new(move |result, json| {
        done(result.map(|()| json).map_err(|e| e.to_string()));
        Ok(())
    }));
    unsafe { view.webview().CallDevToolsProtocolMethod(&HSTRING::from(method), &HSTRING::from(params.to_string()), &handler) }
}

/// A picture as a JPEG at most `width` pixels wide, base64 (Linux takes the tab's picture as pixels).
#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
pub fn jpeg_base64(image: image::RgbImage, width: f64, quality: u8) -> String {
    let image = if f64::from(image.width()) > width {
        let height = (f64::from(image.height()) * width / f64::from(image.width())).round().max(1.0) as u32;
        image::imageops::resize(&image, width as u32, height, image::imageops::FilterType::Triangle)
    } else {
        image
    };
    let mut bytes = Vec::new();
    let _ = image::codecs::jpeg::JpegEncoder::new_with_quality(&mut bytes, quality).encode_image(&image);
    base64(&bytes)
}

fn base64(bytes: &[u8]) -> String {
    const ABC: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(bytes.len().div_ceil(3) * 4);
    for chunk in bytes.chunks(3) {
        let n = (u32::from(chunk[0]) << 16) | (u32::from(*chunk.get(1).unwrap_or(&0)) << 8) | u32::from(*chunk.get(2).unwrap_or(&0));
        for i in 0..4 {
            out.push(if i <= chunk.len() { ABC[(n >> (18 - 6 * i) & 63) as usize] as char } else { '=' });
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_click_is_a_move_a_press_and_a_release_at_the_point() {
        let events = click_at_point(60.0, 40.0);
        assert_eq!(events.len(), 3);
        assert_eq!(events[1].1, json!({ "type": "mousePressed", "x": 60.0, "y": 40.0, "button": "left", "clickCount": 1 }));
        assert_eq!(enter_key()[0].1["key"], "Enter");
    }

    #[test]
    fn pictures_are_small_jpegs_in_base64() {
        assert_eq!(base64(b""), "");
        assert_eq!(base64(b"f"), "Zg==");
        assert_eq!(base64(b"fo"), "Zm8=");
        assert_eq!(base64(b"foobar"), "Zm9vYmFy");
        let wide = image::RgbImage::from_pixel(1600, 900, image::Rgb([225, 29, 116]));
        let jpeg = jpeg_base64(wide, 640.0, 55);
        assert!(jpeg.starts_with("/9j/"), "a JPEG");
        assert!(jpeg.len() < 40_000);
    }
}
