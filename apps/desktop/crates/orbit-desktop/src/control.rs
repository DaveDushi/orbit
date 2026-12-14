//! Prepared for phase 3 ("an agent uses my Orbit browser"), **not wired to anything in 0.1.12**: no message, menu
//! or port reaches it. Design: `/root/ops/desktop-browser/agent-control-design.md`.
//!
//! The agent will drive one browser tab through the tab's own, in-process Chrome DevTools Protocol
//! (`ICoreWebView2::CallDevToolsProtocolMethod`), never through `--remote-debugging-port`: that port has no
//! authentication, serves every tab and the whole profile to any local process, and the server could not reach it
//! anyway. The commands and the page snapshot follow Vercel's agent-browser and Playwright MCP: an outline of the
//! accessibility tree where each element an agent can act on has a ref (`- button "Save" [ref=e3]`), actions by ref.
#![allow(dead_code)]

use serde::Deserialize;
use serde_json::{Value, json};

use crate::browser::{self, Nav};

const MAX_LINES: usize = 600;
const MAX_NAME: usize = 100;
const MAX_TEXT: usize = 2_000;
/// `extract`: the page's visible text, at most this many characters.
const MAX_EXTRACT: usize = 50_000;

/// Roles an agent acts on: they get a ref.
const ACTIONABLE: &[&str] = &[
    "button", "link", "textbox", "searchbox", "checkbox", "radio", "combobox", "listbox", "option", "menuitem",
    "menuitemcheckbox", "menuitemradio", "tab", "switch", "slider", "spinbutton", "treeitem",
];
/// Roles that give the outline its shape when they have a name.
const STRUCTURE: &[&str] = &["heading", "dialog", "alertdialog", "alert", "img", "main", "navigation", "form", "region", "table", "row", "cell", "list", "listitem"];

/// One tool call of an agent.
#[derive(Debug, PartialEq, Eq)]
pub enum Command {
    Navigate(String),
    Snapshot,
    /// `ref` index from the last snapshot (`e3` → 3).
    Click(usize),
    Type { target: usize, text: String },
    Screenshot,
    Extract,
}

#[derive(Deserialize)]
#[serde(tag = "tool", rename_all = "lowercase")]
enum Wire {
    Navigate { url: String },
    Snapshot {},
    Click { r#ref: String },
    Type { r#ref: String, text: String },
    Screenshot {},
    Extract {},
}

pub fn parse(text: &str) -> Option<Command> {
    let index = |r: &str| r.trim_start_matches('@').strip_prefix('e').and_then(|n| n.parse::<usize>().ok()).filter(|n| *n > 0);
    Some(match serde_json::from_str::<Wire>(text).ok()? {
        // web pages only, as in the address bar
        Wire::Navigate { url } => Command::Navigate(browser::address(&url).filter(|u| browser::navigation(u) == Nav::Allow)?),
        Wire::Snapshot {} => Command::Snapshot,
        Wire::Click { r#ref } => Command::Click(index(&r#ref)?),
        Wire::Type { r#ref, text } if text.chars().count() <= MAX_TEXT => Command::Type { target: index(&r#ref)?, text },
        Wire::Type { .. } => return None,
        Wire::Screenshot {} => Command::Screenshot,
        Wire::Extract {} => Command::Extract,
    })
}

/// A snapshot: the outline for the agent, and the DOM node behind each ref (`refs[n - 1]` for `en`).
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Snapshot {
    pub text: String,
    pub refs: Vec<i64>,
}

/// The outline of a CDP `Accessibility.getFullAXTree` result.
pub fn snapshot(tree: &Value) -> Snapshot {
    let nodes = tree["nodes"].as_array().map(Vec::as_slice).unwrap_or_default();
    let by_id: std::collections::HashMap<&str, &Value> = nodes.iter().filter_map(|n| Some((n["nodeId"].as_str()?, n))).collect();
    let mut out = Snapshot::default();
    let mut lines = 0;
    // the root has no parent; walk depth first, keeping the children's order
    let mut stack: Vec<(&Value, usize)> = nodes.iter().filter(|n| n.get("parentId").is_none()).take(1).map(|n| (n, 0)).collect();
    while let Some((node, depth)) = stack.pop() {
        if lines >= MAX_LINES {
            out.text.push_str("- … (more; the page is long)\n");
            break;
        }
        let role = node["role"]["value"].as_str().unwrap_or_default();
        let name = node["name"]["value"].as_str().unwrap_or_default().trim();
        let ignored = node["ignored"].as_bool().unwrap_or(false);
        let actionable = !ignored && ACTIONABLE.contains(&role) && node["backendDOMNodeId"].is_i64();
        let shown = actionable || (!ignored && !name.is_empty() && (STRUCTURE.contains(&role) || role == "StaticText"));
        if shown {
            let role = if role == "StaticText" { "text" } else { role };
            out.text.push_str(&"  ".repeat(depth));
            out.text.push_str(&format!("- {role}"));
            if !name.is_empty() {
                out.text.push_str(&format!(" {}", serde_json::to_string(&clip(name)).expect("a string")));
            }
            if actionable {
                out.refs.push(node["backendDOMNodeId"].as_i64().expect("checked"));
                out.text.push_str(&format!(" [ref=e{}]", out.refs.len()));
            }
            out.text.push('\n');
            lines += 1;
        }
        let children = node["childIds"].as_array().map(Vec::as_slice).unwrap_or_default();
        for child in children.iter().rev().filter_map(|id| by_id.get(id.as_str()?)) {
            stack.push((child, depth + usize::from(shown)));
        }
    }
    out
}

fn clip(text: &str) -> String {
    match text.char_indices().nth(MAX_NAME) {
        Some((at, _)) => format!("{}…", &text[..at]),
        None => text.to_owned(),
    }
}

/// The CDP calls of a command (method, params), in order. `Click` needs the element's box first (`click_at`).
pub fn calls(command: &Command, refs: &[i64]) -> Option<Vec<(&'static str, Value)>> {
    let node = |n: usize| refs.get(n.checked_sub(1)?).copied();
    Some(match command {
        Command::Navigate(url) => vec![("Page.navigate", json!({ "url": url }))],
        Command::Snapshot => vec![("Accessibility.getFullAXTree", json!({}))],
        Command::Screenshot => vec![("Page.captureScreenshot", json!({ "format": "jpeg", "quality": 60 }))],
        Command::Extract => vec![(
            "Runtime.evaluate",
            json!({ "expression": format!("(document.body ? document.body.innerText : '').slice(0, {MAX_EXTRACT})"), "returnByValue": true }),
        )],
        Command::Click(n) => {
            let id = node(*n)?;
            vec![("DOM.scrollIntoViewIfNeeded", json!({ "backendNodeId": id })), ("DOM.getBoxModel", json!({ "backendNodeId": id }))]
        }
        Command::Type { target, text } => {
            let id = node(*target)?;
            vec![("DOM.focus", json!({ "backendNodeId": id })), ("Input.insertText", json!({ "text": text }))]
        }
    })
}

/// The mouse events of a click in the middle of a `DOM.getBoxModel` result's content quad.
pub fn click_at(box_model: &Value) -> Option<Vec<(&'static str, Value)>> {
    let quad: Vec<f64> = box_model["model"]["content"].as_array()?.iter().filter_map(Value::as_f64).collect();
    if quad.len() != 8 {
        return None;
    }
    let x = (quad[0] + quad[2] + quad[4] + quad[6]) / 4.0;
    let y = (quad[1] + quad[3] + quad[5] + quad[7]) / 4.0;
    let event = |kind: &str| json!({ "type": kind, "x": x, "y": y, "button": "left", "clickCount": 1 });
    Some(vec![
        ("Input.dispatchMouseEvent", json!({ "type": "mouseMoved", "x": x, "y": y })),
        ("Input.dispatchMouseEvent", event("mousePressed")),
        ("Input.dispatchMouseEvent", event("mouseReleased")),
    ])
}

/// Windows: one CDP call on a tab, in process. `done` gets the result's JSON text, on the UI thread.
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

#[cfg(test)]
mod tests {
    use super::*;

    fn tree() -> Value {
        json!({ "nodes": [
            { "nodeId": "1", "role": { "value": "RootWebArea" }, "name": { "value": "Shop" }, "childIds": ["2", "3", "6"] },
            { "nodeId": "2", "parentId": "1", "role": { "value": "heading" }, "name": { "value": "Checkout" }, "childIds": [] },
            { "nodeId": "3", "parentId": "1", "role": { "value": "generic" }, "childIds": ["4", "5"], "ignored": false },
            { "nodeId": "4", "parentId": "3", "role": { "value": "textbox" }, "name": { "value": "Email" }, "backendDOMNodeId": 41 },
            { "nodeId": "5", "parentId": "3", "role": { "value": "button" }, "name": { "value": "Pay \"now\"" }, "backendDOMNodeId": 52 },
            { "nodeId": "6", "parentId": "1", "role": { "value": "button" }, "name": { "value": "Hidden" }, "backendDOMNodeId": 60, "ignored": true },
        ]})
    }

    #[test]
    fn the_snapshot_is_an_outline_with_refs_on_what_an_agent_can_use() {
        let snap = snapshot(&tree());
        assert_eq!(snap.text, "- heading \"Checkout\"\n- textbox \"Email\" [ref=e1]\n- button \"Pay \\\"now\\\"\" [ref=e2]\n");
        assert_eq!(snap.refs, vec![41, 52]);
        assert_eq!(snapshot(&json!({})), Snapshot::default(), "no tree, no outline");
    }

    #[test]
    fn commands_are_checked_before_they_reach_the_page() {
        assert_eq!(parse(r#"{"tool":"navigate","url":"example.com"}"#), Some(Command::Navigate("https://example.com".into())));
        assert_eq!(parse(r#"{"tool":"navigate","url":"file:///C:/secret.txt"}"#), None);
        assert_eq!(parse(r#"{"tool":"navigate","url":"javascript:alert(1)"}"#), None);
        assert_eq!(parse(r#"{"tool":"click","ref":"e2"}"#), Some(Command::Click(2)));
        assert_eq!(parse(r#"{"tool":"click","ref":"@e7"}"#), Some(Command::Click(7)));
        assert_eq!(parse(r#"{"tool":"click","ref":"e0"}"#), None);
        assert_eq!(parse(r#"{"tool":"type","ref":"e1","text":"ada@example.com"}"#), Some(Command::Type { target: 1, text: "ada@example.com".into() }));
        assert_eq!(parse(&format!(r#"{{"tool":"type","ref":"e1","text":"{}"}}"#, "x".repeat(MAX_TEXT + 1))), None);
        assert_eq!(parse(r#"{"tool":"evaluate","code":"document.cookie"}"#), None, "no free JavaScript");
    }

    #[test]
    fn a_click_goes_to_the_middle_of_the_element() {
        let refs = [41, 52];
        assert_eq!(calls(&Command::Click(2), &refs).unwrap()[1], ("DOM.getBoxModel", json!({ "backendNodeId": 52 })));
        assert_eq!(calls(&Command::Click(3), &refs), None, "a ref from another snapshot");
        let events = click_at(&json!({ "model": { "content": [10.0, 20.0, 110.0, 20.0, 110.0, 60.0, 10.0, 60.0] } })).unwrap();
        assert_eq!(events.len(), 3);
        assert_eq!(events[1].1, json!({ "type": "mousePressed", "x": 60.0, "y": 40.0, "button": "left", "clickCount": 1 }));
        assert_eq!(click_at(&json!({ "model": {} })), None);
    }
}
