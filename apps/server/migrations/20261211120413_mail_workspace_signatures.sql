-- Workspace signature (Settings → Mail → Workspace signature): a template that owners and admins set, the title and
-- phone of each member for its {title} and {phone}, and the signature of a shared mailbox.
CREATE TABLE mail_workspace_signatures (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    template_html TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL
);

CREATE TABLE mail_signature_fields (
    membership_id TEXT PRIMARY KEY REFERENCES memberships(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    title TEXT NOT NULL DEFAULT '',
    phone TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL
);
CREATE INDEX mail_signature_fields_workspace ON mail_signature_fields(workspace_id);

CREATE TABLE mail_mailbox_signatures (
    mailbox_id TEXT PRIMARY KEY REFERENCES mailboxes(id) ON DELETE CASCADE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    body_html TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL
);
CREATE INDEX mail_mailbox_signatures_workspace ON mail_mailbox_signatures(workspace_id);
