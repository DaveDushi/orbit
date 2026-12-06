//! Request paths in logs. Some routes carry a secret in the path (a hook secret, a share token):
//! the logs show that segment as `[redacted]`. Routing still sees the real path.

const REDACTED: &str = "[redacted]";

/// The path to write in logs: the request path with each secret segment replaced by `[redacted]`.
pub(crate) fn redact_path(path: &str) -> String {
    let mut segments: Vec<&str> = path.split('/').collect();
    let secret = match segments.as_slice() {
        // Inbound support email: /api/v1/hooks/support/{mailbox_id}/{secret}
        ["", "api", "v1", "hooks", "support", _, _, ..] => Some(6),
        // Chat interaction response URL: /api/v1/hooks/chat/{webhook_id}/responses/{token}
        ["", "api", "v1", "hooks", "chat", _, "responses", _, ..] => Some(7),
        // Chat incoming webhook: /api/v1/hooks/chat/{webhook_id}/{secret}
        ["", "api", "v1", "hooks", "chat", _, segment, ..]
            if !matches!(*segment, "messages" | "responses") =>
        {
            Some(6)
        }
        // Public Drive share: /api/v1/public/drive/shares/{token}[/unlock|/folder|/download]
        ["", "api", "v1", "public", "drive", "shares", _, ..] => Some(6),
        // Push device: /api/v1/push/devices/{token}
        ["", "api", "v1", "push", "devices", _, ..] => Some(5),
        // Public share page of the web app: /s/{token}
        ["", "s", _, ..] => Some(2),
        _ => None,
    };
    if let Some(index) = secret {
        segments[index] = REDACTED;
    }
    segments.join("/")
}

#[cfg(test)]
mod tests {
    use super::redact_path;

    #[test]
    fn secret_path_segments_are_redacted() {
        let mailbox = "01a1ea06-bf79-7000-8000-000000000001";
        let cases = [
            (
                format!("/api/v1/hooks/support/{mailbox}/s3cr3t"),
                format!("/api/v1/hooks/support/{mailbox}/[redacted]"),
            ),
            (
                format!("/api/v1/hooks/support/{mailbox}/s3cr3t/extra"),
                format!("/api/v1/hooks/support/{mailbox}/[redacted]/extra"),
            ),
            (
                "/api/v1/hooks/chat/hook-1/s3cr3t".into(),
                "/api/v1/hooks/chat/hook-1/[redacted]".into(),
            ),
            (
                "/api/v1/hooks/chat/hook-1/responses/t0ken".into(),
                "/api/v1/hooks/chat/hook-1/responses/[redacted]".into(),
            ),
            (
                "/api/v1/public/drive/shares/t0ken".into(),
                "/api/v1/public/drive/shares/[redacted]".into(),
            ),
            (
                "/api/v1/public/drive/shares/t0ken/download".into(),
                "/api/v1/public/drive/shares/[redacted]/download".into(),
            ),
            (
                "/api/v1/push/devices/t0ken".into(),
                "/api/v1/push/devices/[redacted]".into(),
            ),
            ("/s/t0ken".into(), "/s/[redacted]".into()),
        ];
        for (path, logged) in cases {
            assert_eq!(redact_path(&path), logged, "{path}");
        }
    }

    #[test]
    fn paths_without_a_secret_are_unchanged() {
        for path in [
            "/",
            "/api/v1/hooks/support/mailbox-1",
            "/api/v1/hooks/chat/hook-1",
            "/api/v1/hooks/chat/hook-1/messages",
            "/api/v1/hooks/chat/hook-1/responses",
            "/api/v1/public/drive/shares",
            "/api/v1/push/devices",
            "/api/v1/workspaces/ws-1/drive/shares/share-1/revoke",
            "/settings/s",
            "/assets/s/index.js",
        ] {
            assert_eq!(redact_path(path), path);
        }
    }
}
