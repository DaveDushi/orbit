//! Checks the desktop's view of `/api/v1` against the server's contract
//! (`packages/api/src/generated/openapi.json`): every path and method `--check-gateway` calls
//! exists, and every field its types read is a property of the schema.
//! Run it on each server change that touches the sign-in or session routes.

use std::path::Path;

use orbit_client::{AuthUser, SetupStatus, WorkspaceRecord};
use serde_json::Value;

fn openapi() -> Value {
    let path = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../../../packages/api/src/generated/openapi.json");
    serde_json::from_slice(&std::fs::read(&path).unwrap_or_else(|e| panic!("{}: {e}", path.display()))).unwrap()
}

fn schema<'a>(doc: &'a Value, name: &str) -> &'a Value {
    &doc["components"]["schemas"][name]
}

/// The fields one of our types writes back are the fields it reads.
fn fields_of<T: serde::Serialize>(value: &T) -> Vec<String> {
    serde_json::to_value(value).unwrap().as_object().unwrap().keys().cloned().collect()
}

/// The properties of a schema, also when it is an `allOf` of objects.
fn properties(doc: &Value, name: &str) -> Vec<String> {
    let schema = schema(doc, name);
    let parts: Vec<&Value> = match schema["allOf"].as_array() {
        Some(parts) => parts.iter().collect(),
        None => vec![schema],
    };
    let mut names = Vec::new();
    for part in parts {
        let part = match part["$ref"].as_str() {
            Some(r) => self::schema(doc, r.trim_start_matches("#/components/schemas/")),
            None => part,
        };
        names.extend(part["properties"].as_object().into_iter().flat_map(|p| p.keys().cloned()));
    }
    assert!(!names.is_empty(), "no schema {name}");
    names
}

fn assert_subset(doc: &Value, name: &str, ours: &[String]) {
    let properties = properties(doc, name);
    for field in ours {
        assert!(properties.contains(field), "{name}.{field} is not in openapi.json");
    }
}

/// The sign-in, session and probe calls, and the schema of each status the client reads.
const AUTH_CALLS: &[(&str, &str, &str, &str)] = &[
    ("get", "/api/v1/setup/status", "200", "SetupStatus"),
    ("post", "/api/v1/auth/login", "200", "LoginResponse"),
    ("post", "/api/v1/auth/login", "202", "TwoFactorChallenge"),
    ("post", "/api/v1/auth/login/two-factor", "200", "LoginResponse"),
    ("get", "/api/v1/auth/me", "200", "AuthUserResponse"),
];

#[test]
fn the_auth_calls_exist_with_the_schemas_we_read() {
    let doc = openapi();
    for (method, path, status, name) in AUTH_CALLS {
        let response = &doc["paths"][path][method]["responses"][status]["content"]["application/json"]["schema"];
        assert_eq!(response["$ref"], format!("#/components/schemas/{name}"), "{method} {path} {status}");
    }
    assert!(doc["paths"]["/api/v1/auth/logout"]["post"]["responses"]["204"].is_object());
    let workspaces = &doc["paths"]["/api/v1/workspaces"]["get"]["responses"]["200"]["content"]["application/json"]["schema"];
    assert_eq!(workspaces["items"]["$ref"], "#/components/schemas/WorkspaceRecord");

    let user = AuthUser { id: "u".into(), email: "e".into(), display_name: "d".into() };
    assert_subset(&doc, "AuthUserResponse", &fields_of(&user));
    assert_subset(&doc, "WorkspaceRecord", &fields_of(&WorkspaceRecord { id: "w".into(), name: "n".into() }));
    assert_subset(&doc, "SetupStatus", &fields_of(&SetupStatus { complete: true }));
    let strings = |v: &[&str]| v.iter().map(|s| s.to_string()).collect::<Vec<_>>();
    assert_subset(&doc, "LoginResponse", &strings(&["user", "session_id", "session_token"]));
    assert_subset(&doc, "TwoFactorChallenge", &strings(&["two_factor_token"]));
}
