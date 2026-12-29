# Agent parity audit: what an agent can do in Orbit (2026-12-11)

Goal (David, 2026-12-11): "Agents should be able to manage everything in this app that I can do." This file lists every
documented operation of the OpenAPI contract (`packages/api/src/generated/openapi.json`) and how an agent reaches it.
It is made from the classifier in `server/internal/agent/api_catalog.go` (dump: `AGENT_PARITY_OUT=/tmp/p.json go test
./internal/agent/ -run TestAPICatalogDump`), so the kinds below are what the server does.

## Summary

- Operations in the contract: **742** (136 of them are the public API for API tokens, duplicates of workspace operations).
- Before this change, a hand-made agent tool covered **99** operations; **323** user-facing operations that a person can do had no agent path.
- With `orbit_api`: **151** read (no question), **115** write (asks; "Always allow" per operation), **152** risky (asks every time), **324** denied (never for agents).
- The hand-made tools stay: they are better for common work (names instead of ids, approvals that act as the agent). The prompt says: specific tools first, `orbit_api` for everything else.
- Undocumented routes (agent settings, approvals, routines and scheduled messages, skills, integrations, internal routes) are not in the contract, so `orbit_api` cannot name them. Routines, triggers, scheduled messages and follow-ups have their own tools.

## How orbit_api works

- `orbit_api_search` (`GET …/agent-tools/api?q=`) finds operations by words, or one by its exact id with its body schema.
- `orbit_api` (`POST …/agent-tools/api`) checks the operation, its path, query and body against the contract, then runs it in the server's process through the router, the scope layer and the billing guard, with the same agent session: the driver's permissions and role decide (a member's agent cannot do admin things). The workspace is always the session's.
- Reads run at once. Writes go through `Approve` (rule `orbit:api:<operationId>`, label "Orbit: <summary> (<id>)"). Risky calls offer no rule. A write whose body changes `role`, `kind`, `private`, `visibility`, `permissions`, `custom_role_id` or `is_admin`, or has a list of more than 20 items, is risky too.
- The driver's private areas (mail, notifications, own account settings) run only in a DM of the driver and the agent alone.
- Limits: 60 calls a minute per driver and agent (per server), 256 KB body, 4 MB answer read, 24 000 JSON characters to the model (the longest lists are halved, with a note to page). Secret-like keys (`*secret*`, `*password*`, `token`, `*_token`, `api_key`, `private_key`, `inbound_url`) are hidden in results and in the question. Results are fenced as data (`<orbit-data>`).
- Every write is audited: `agent_api.called` with operation, method, path, HTTP status, kind, approval id, agent; never the body or query.
- Card: custom agents get a "Full app access" switch (the `orbit_api_search` + `orbit_api` tools); the default agent always has them. Migration `20261211110543_agent_full_app_access` turned it on for custom agents with at least 42 of the 84 earlier tools (rollback: `scripts/rollback/20261211110543_*`).

## Denied (never callable through orbit_api)

- **Accounts, sign-in, sessions, passwords, two-factor, passkeys, instance administration and public endpoints are for people only.** (259): `create_discord_event`, `public_get_me`, `public_list_conversations`, `public_list_messages`, `public_search_messages`, `public_get_thread`, `public_create_database`, `public_list_docs`, `public_create_doc`, `public_list_favorite_docs`, `public_move_favorite_doc`, `public_list_recent_docs`, `public_search_docs`, `public_list_doc_trash`, `public_get_doc`, `public_update_doc`, `public_delete_doc`, `public_list_doc_comments`, `public_create_doc_comment`, `public_get_database`, `public_create_database_link`, `public_delete_database_link`, `public_create_database_property`, `public_update_database_property`, `public_delete_database_property`, `public_query_database`, `public_list_database_views`, `public_create_database_view`, `public_get_database_view`, `public_update_database_view`, `public_delete_database_view`, `public_duplicate_doc`, `public_add_favorite_doc`, `public_remove_favorite_doc`, `public_upload_doc_file`, `public_download_doc_file`, `public_lock_doc`, `public_move_doc`, `public_restore_doc`, `public_create_database_row` … (259 in all)
- **The workspace's danger zone (delete, restore from a backup, transfer ownership) is for people only.** (3): `delete_workspace`, `restore_workspace`, `transfer_ownership`
- **It creates or shows a token, secret or credential in clear: people do it in the app.** (16): `list_api_tokens`, `create_api_token`, `revoke_api_token`, `create_chat_webhook`, `rotate_chat_webhook`, `get_chat_webhook_signing_secret`, `rotate_chat_webhook_signing_secret`, `create_mail_view_url`, `get_support_mailbox`, `create_support_mailbox`, `update_support_mailbox`, `delete_support_mailbox`, `rotate_support_mailbox`, `test_support_mailbox`, `create_webhook`, `rotate_webhook_secret`
- **The agent never posts, edits, forwards, pins or clicks cards as the driver: a message or a click as the driver could approve its own action. Use post_in_channel, send_direct_message and pin_message, which act as the agent.** (5): `send_chat_message`, `edit_chat_message`, `click_chat_action`, `forward_chat_message`, `pin_chat_message`
- **File uploads and downloads do not go through orbit_api: use the Drive, Docs and chat file tools.** (34): `create_chat_emoji`, `get_chat_emoji_image`, `upload_chat_file`, `download_chat_file`, `get_chat_file_preview_file`, `download_chat_voice_copy`, `create_chat_sticker`, `get_chat_sticker_image`, `create_drive_downloads`, `get_drive_download`, `begin_drive_media`, `complete_drive_media`, `start_drive_upload`, `cancel_drive_upload`, `complete_drive_upload`, `sign_drive_upload_parts`, `download_workspace_export`, `get_workspace_logo`, `upload_workspace_logo`, `download_mail_attachment`, `upload_mail_draft_file`, `get_mail_draft_file`, `download_mail_message`, `export_page`, `upload_page_file`, `download_page_file`, `download_page_file_version`, `project_icon`, `upload_project_icon`, `upload_task_attachments`, `download_task_attachment`, `create_attachment_comment`, `upload_comment_attachments`, `download_comment_attachment`
- **A person's own GitHub connection and the workspace's GitHub app are for people only.** (7): `github_workspace_settings`, `save_github_app_client`, `start_github_manifest`, `github_connection`, `start_github_connection`, `delete_github_connection`, `finish_github_connection`

- **A huddle is a live call between people: an agent cannot join one or act in it.** (9, since 2026-12-16; the join
  answers with TURN credentials): `join_chat_huddle`, `publish_chat_huddle_tracks`, `unpublish_chat_huddle_tracks`,
  `subscribe_chat_huddle_tracks`, `renegotiate_chat_huddle`, `unsubscribe_chat_huddle_tracks`,
  `set_chat_huddle_state`, `heartbeat_chat_huddle`, `leave_chat_huddle`, and (part 2) `join_chat_huddle_by_id`,
  `invite_to_chat_huddle`, `decline_chat_huddle`, `ring_chat_huddle` (2026-12-29). `list_chat_huddles` is a read; the three
  `*_huddle_settings` operations are instance administration. An agent session is refused the same routes by
  `agent/scope.go`.

Also denied by path (none of them is in the contract today): `agent`, `agents`, `agent-*`, `bots`, `apps`, `workspace-apps`, `mcp-apps`, `live` segments.

## Risky (asks every time, no Always allow)

- **Permissions, roles, members, sharing and credentials** (37): `rename_workspace`, `add_chat_members`, `create_invitation`, `create_mail_domain`, `set_mail_domain_catch_all`, `check_mail_domain`, `rotate_mail_domain_dkim`, `set_mail_domain_enabled`, `set_mail_domain_route`, `set_mail_domain_send_route`, `create_mailbox`, `update_mailbox`, `add_mailbox_alias`, `update_mailbox_address`, `add_mailbox_member`, `set_mailbox_status`, `create_workspace_mail_provider`, `update_workspace_mail_provider`, `create_workspace_mail_provider_send_route`, `create_workspace_mail_send_route`, `update_workspace_mail_send_route`, `set_mail_sender_pref`, `set_mail_trusted_sender`, `change_member_role`, `set_member_custom_role`, `set_member_suspension`, `set_page_lock`, `set_project_grant`, `save_github_project_connection`, `add_project_member`, `create_role`, `update_role`, `save_workspace_bucket`, `set_task_properties`, `create_teamspace`, `update_teamspace`, `move_teamspace`
- **Money, payments, orders, prices and stock** (2): `billing_checkout`, `billing_portal`
- **Deleting or moving anything to the trash (tasks, pages, rows, Drive files, routines)** (79): `delete_chat_category`, `delete_chat_dm`, `archive_chat_channel`, `remove_chat_member`, `delete_chat_webhook`, `delete_chat_emoji`, `delete_chat_message`, `remove_chat_reaction`, `delete_reported_chat_message`, `delete_chat_sticker`, `delete_database_link`, `delete_database_property`, `trash_database_rows`, `delete_database_template`, `delete_database_view`, `purge_drive_node`, `trash_drive_node`, `revoke_drive_share`, `empty_drive_trash`, `delete_github_pull_branch`, `delete_github_review_comment`, `discard_github_review`, `unresolve_github_review_thread`, `unmark_github_file_viewed`, `revoke_invitation`, `remove_workspace_logo`, `delete_mail_contact`, `delete_mail_domain`, `delete_mail_draft`, `delete_mail_draft_file`, `delete_mail_label`, `delete_mailbox`, `remove_mailbox_address`, `remove_mailbox_member`, `delete_mail_my_address`, `cancel_mail_outbound`, `delete_workspace_mail_provider`, `delete_workspace_mail_send_route`, `delete_mail_signature`, `delete_mail_snippet`, `delete_mail_suppression`, `revoke_mail_file_link`, `remove_member`, `empty_page_trash`, `delete_page`, `remove_page_drive_file`, `remove_page_favorite`, `purge_page`, `delete_page_thread`, `delete_page_comment`, `revoke_project_grant`, `delete_project`, `delete_cycle`, `delete_github_project_connection`, `remove_project_icon`, `delete_label_rule`, `delete_label`, `remove_project_member`, `delete_milestone`, `purge_project`, `delete_status`, `delete_role`, `remove_workspace_bucket`, `delete_storage_file`, `delete_task_field`, `empty_task_trash`, `delete_task`, `delete_task_attachment`, `delete_comment`, `delete_comment_attachment`, `unfollow_task`, `unlink_doc`, `purge_task`, `delete_task_relation`, `delete_teamspace`, `delete_time_entry`, `delete_view`, `unfavorite_view`, `delete_webhook`
- **Sending to people outside Orbit (email, messages, webhooks, posts, public links), and GraphQL that Orbit cannot read as one mutation** (25): `update_chat_webhook`, `set_chat_webhook_interactivity`, `set_chat_webhook_read`, `press_database_button`, `create_drive_share`, `create_workspace_export`, `create_github_review_comment`, `update_github_review_comment`, `merge_github_pull`, `submit_github_review`, `reply_github_review_thread`, `resolve_github_review_thread`, `mark_github_file_viewed`, `send_mail_draft`, `put_mailbox_vacation`, `add_mail_my_address`, `verify_mail_my_address`, `retry_mail_recipient`, `retry_mail_receipt`, `test_workspace_mail_send_route`, `add_mail_suppression`, `retry_support_message`, `create_support_reply`, `update_webhook`, `retry_webhook_delivery`
- **Bulk changes: a job, or more than 20 items in one call** (9): `create_database_from_csv`, `import_database_csv`, `create_notion_import`, `cancel_notion_import`, `start_notion_import`, `create_personal_mailboxes`, `update_mail_threads`, `move_unfinished_cycle_tasks`, `bulk_tasks`

## Every operation by area

Columns: operation, method and path (after `/api/v1/workspaces/{id}`), hand-made tool before this change, kind through orbit_api.

### Account, sign-in and personal settings

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `remove_avatar` | `DELETE /api/v1/auth/avatar` | missing | denied |
| `upload_avatar` | `PUT /api/v1/auth/avatar` | missing | denied |
| `confirm_email_change` | `POST /api/v1/auth/email-change/confirm` | missing | denied |
| `login` | `POST /api/v1/auth/login` | missing | denied |
| `login_second_factor` | `POST /api/v1/auth/login/two-factor` | missing | denied |
| `logout` | `POST /api/v1/auth/logout` | missing | denied |
| `delete_account` | `DELETE /api/v1/auth/me` | missing | denied |
| `me` | `GET /api/v1/auth/me` | missing | read (private: DM of two) |
| `update_me` | `PATCH /api/v1/auth/me` | missing | write (private: DM of two) |
| `request_email_change` | `POST /api/v1/auth/me/email` | missing | denied |
| `auth_options` | `GET /api/v1/auth/options` | missing | denied |
| `finish_passkey_login` | `POST /api/v1/auth/passkey/login/finish` | missing | denied |
| `start_passkey_login` | `POST /api/v1/auth/passkey/login/start` | missing | denied |
| `list_passkeys` | `GET /api/v1/auth/passkeys` | missing | denied |
| `finish_passkey_registration` | `POST /api/v1/auth/passkeys/register/finish` | missing | denied |
| `start_passkey_registration` | `POST /api/v1/auth/passkeys/register/start` | missing | denied |
| `delete_passkey` | `DELETE /api/v1/auth/passkeys/{id}` | missing | denied |
| `change_password` | `POST /api/v1/auth/password` | missing | denied |
| `recovery_complete` | `POST /api/v1/auth/recovery/complete` | missing | denied |
| `recovery_request` | `POST /api/v1/auth/recovery/request` | missing | denied |
| `registration_complete` | `POST /api/v1/auth/register/complete` | missing | denied |
| `registration_request` | `POST /api/v1/auth/register/request` | missing | denied |
| `list_sessions` | `GET /api/v1/auth/sessions` | missing | denied |
| `revoke_session` | `DELETE /api/v1/auth/sessions/{id}` | missing | denied |
| `get_shortcuts` | `GET /api/v1/auth/shortcuts` | missing | read (private: DM of two) |
| `put_shortcuts` | `PUT /api/v1/auth/shortcuts` | missing | write (private: DM of two) |
| `socket_ticket` | `POST /api/v1/auth/socket-ticket` | missing | denied |
| `put_status` | `PUT /api/v1/auth/status` | missing | write (private: DM of two) |
| `get_two_factor` | `GET /api/v1/auth/two-factor` | missing | denied |
| `disable_two_factor` | `POST /api/v1/auth/two-factor/disable` | missing | denied |
| `regenerate_recovery_codes` | `POST /api/v1/auth/two-factor/recovery-codes` | missing | denied |
| `enable_totp` | `POST /api/v1/auth/two-factor/totp/enable` | missing | denied |
| `setup_totp` | `POST /api/v1/auth/two-factor/totp/setup` | missing | denied |
| `get_notification_preferences` | `GET /api/v1/notification-preferences` | missing | read (private: DM of two) |
| `put_notification_preferences` | `PUT /api/v1/notification-preferences` | missing | write (private: DM of two) |
| `setup_complete` | `POST /api/v1/setup/complete` | missing | denied |
| `setup_status` | `GET /api/v1/setup/status` | missing | denied |

### Chat

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `list_chat_categories` | `GET /chat/categories` | missing | read |
| `create_chat_category` | `POST /chat/categories` | missing | write |
| `delete_chat_category` | `DELETE /chat/categories/{category_id}` | missing | risky |
| `rename_chat_category` | `PATCH /chat/categories/{category_id}` | missing | write |
| `list_chat_conversations` | `GET /chat/conversations` | read_messages, list_pins, schedule_routine, list_routines, send_later, update_routine | read |
| `create_chat_channel` | `POST /chat/conversations` | missing | write |
| `delete_chat_dm` | `DELETE /chat/conversations/{conversation_id}` | missing | risky |
| `update_chat_channel` | `PATCH /chat/conversations/{conversation_id}` | missing | write |
| `archive_chat_channel` | `POST /chat/conversations/{conversation_id}/archive` | missing | risky |
| `chat_dm_deletion` | `GET /chat/conversations/{conversation_id}/deletion` | missing | read |
| `get_chat_drive_folder` | `POST /chat/conversations/{conversation_id}/drive-folder` | missing | write |
| `list_chat_files` | `GET /chat/conversations/{conversation_id}/files` | missing | read |
| `join_chat_channel` | `POST /chat/conversations/{conversation_id}/join` | missing | write |
| `leave_chat_channel` | `POST /chat/conversations/{conversation_id}/leave` | missing | write |
| `add_chat_members` | `POST /chat/conversations/{conversation_id}/members` | missing | risky |
| `remove_chat_member` | `DELETE /chat/conversations/{conversation_id}/members/{user_id}` | missing | risky |
| `list_chat_messages` | `GET /chat/conversations/{conversation_id}/messages` | read_messages | read |
| `send_chat_message` | `POST /chat/conversations/{conversation_id}/messages` | post_in_channel, send_direct_message (as the agent) | denied |
| `list_chat_pins` | `GET /chat/conversations/{conversation_id}/pins` | list_pins | read |
| `place_chat_channel` | `POST /chat/conversations/{conversation_id}/place` | missing | write |
| `read_chat_conversation` | `POST /chat/conversations/{conversation_id}/read` | missing | write |
| `update_chat_state` | `PATCH /chat/conversations/{conversation_id}/state` | missing | write |
| `list_chat_threads` | `GET /chat/conversations/{conversation_id}/threads` | missing | read |
| `list_chat_webhooks` | `GET /chat/conversations/{conversation_id}/webhooks` | missing | read |
| `create_chat_webhook` | `POST /chat/conversations/{conversation_id}/webhooks` | missing | denied |
| `delete_chat_webhook` | `DELETE /chat/conversations/{conversation_id}/webhooks/{webhook_id}` | missing | risky |
| `update_chat_webhook` | `PATCH /chat/conversations/{conversation_id}/webhooks/{webhook_id}` | missing | risky |
| `list_chat_webhook_deliveries` | `GET /chat/conversations/{conversation_id}/webhooks/{webhook_id}/deliveries` | missing | read |
| `set_chat_webhook_interactivity` | `PUT /chat/conversations/{conversation_id}/webhooks/{webhook_id}/interactivity` | missing | risky |
| `set_chat_webhook_read` | `PUT /chat/conversations/{conversation_id}/webhooks/{webhook_id}/read` | missing | risky |
| `rotate_chat_webhook` | `POST /chat/conversations/{conversation_id}/webhooks/{webhook_id}/rotate` | missing | denied |
| `get_chat_webhook_signing_secret` | `GET /chat/conversations/{conversation_id}/webhooks/{webhook_id}/signing-secret` | missing | denied |
| `rotate_chat_webhook_signing_secret` | `POST /chat/conversations/{conversation_id}/webhooks/{webhook_id}/signing-secret/rotate` | missing | denied |
| `open_chat_dm` | `POST /chat/dms` | missing | write |
| `list_chat_emoji` | `GET /chat/emoji` | missing | read |
| `create_chat_emoji` | `POST /chat/emoji` | missing | denied |
| `delete_chat_emoji` | `DELETE /chat/emoji/{emoji_id}` | missing | risky |
| `get_chat_emoji_image` | `GET /chat/emoji/{emoji_id}/image` | missing | denied |
| `upload_chat_file` | `POST /chat/files` | missing | denied |
| `attach_chat_drive_file` | `POST /chat/files/drive` | missing | write |
| `download_chat_file` | `GET /chat/files/{file_id}` | view_image | denied |
| `get_chat_file_content` | `GET /chat/files/{file_id}/content` | read_chat_file | read |
| `get_chat_file_preview` | `GET /chat/files/{file_id}/preview` | missing | read |
| `request_chat_file_preview` | `POST /chat/files/{file_id}/preview` | missing | write |
| `get_chat_file_preview_file` | `GET /chat/files/{file_id}/preview/{role}` | missing | denied |
| `download_chat_voice_copy` | `GET /chat/files/{file_id}/voice` | missing | denied |
| `get_chat_link_preview` | `GET /chat/link-preview` | missing | read |
| `delete_chat_message` | `DELETE /chat/messages/{message_id}` | missing | risky |
| `edit_chat_message` | `PATCH /chat/messages/{message_id}` | missing | denied |
| `list_sent_chat_actions` | `GET /chat/messages/{message_id}/actions` | missing | read |
| `click_chat_action` | `POST /chat/messages/{message_id}/actions` | missing | denied |
| `forward_chat_message` | `POST /chat/messages/{message_id}/forward` | missing | denied |
| `pin_chat_message` | `PUT /chat/messages/{message_id}/pin` | pin_message / unpin_message (as the agent) | denied |
| `remove_chat_reaction` | `DELETE /chat/messages/{message_id}/reactions/{emoji}` | missing | risky |
| `add_chat_reaction` | `PUT /chat/messages/{message_id}/reactions/{emoji}` | missing | write |
| `report_chat_message` | `POST /chat/messages/{message_id}/report` | missing | write |
| `mark_chat_message_unread` | `POST /chat/messages/{message_id}/unread` | missing | write |
| `move_chat_item` | `POST /chat/move` | missing | write |
| `read_all_chat` | `POST /chat/read-all` | missing | write |
| `restore_chat_read` | `POST /chat/read-restore` | missing | write |
| `list_chat_reports` | `GET /chat/reports` | missing | read |
| `delete_reported_chat_message` | `DELETE /chat/reports/{report_id}/message` | missing | risky |
| `list_chat_search` | `GET /chat/search` | search_messages | read |
| `list_chat_states` | `GET /chat/states` | missing | read |
| `list_chat_stickers` | `GET /chat/stickers` | missing | read |
| `create_chat_sticker` | `POST /chat/stickers` | missing | denied |
| `delete_chat_sticker` | `DELETE /chat/stickers/{sticker_id}` | missing | risky |
| `get_chat_sticker_image` | `GET /chat/stickers/{sticker_id}/image` | missing | denied |
| `list_followed_chat_threads` | `GET /chat/threads` | missing | read |
| `get_chat_thread` | `GET /chat/threads/{root_id}` | read_messages | read |
| `follow_chat_thread` | `PUT /chat/threads/{root_id}/follow` | missing | write |
| `read_chat_thread` | `POST /chat/threads/{root_id}/read` | missing | write |
| `list_unread_chat_threads` | `GET /chat/unread-threads` | missing | read |
| `get_chat_upload_limit` | `GET /chat/upload-limit` | missing | read |

### Databases

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `create_database_from_csv` | `POST /databases/import` | missing | risky |
| `get_database` | `GET /databases/{database_id}` | missing | read |
| `query_database_rows` | `POST /databases/{database_id}/agent-query` | read_database | read |
| `create_agent_row` | `POST /databases/{database_id}/agent-rows` | add_database_row | write |
| `update_agent_row` | `PATCH /databases/{database_id}/agent-rows/{row_id}` | update_database_row | write |
| `submit_database_form` | `POST /databases/{database_id}/forms/{view_id}/submit` | missing | write |
| `preview_database_formula` | `POST /databases/{database_id}/formula/preview` | missing | read |
| `import_database_csv` | `POST /databases/{database_id}/import` | missing | risky |
| `create_database_link` | `POST /databases/{database_id}/links` | missing | write |
| `delete_database_link` | `DELETE /databases/{database_id}/links/{link_id}` | missing | risky |
| `create_database_property` | `POST /databases/{database_id}/properties` | missing | write |
| `delete_database_property` | `DELETE /databases/{database_id}/properties/{property_id}` | missing | risky |
| `update_database_property` | `PATCH /databases/{database_id}/properties/{property_id}` | missing | write |
| `query_database` | `POST /databases/{database_id}/query` | read_database | read |
| `create_database_row` | `POST /databases/{database_id}/rows` | missing | write |
| `trash_database_rows` | `POST /databases/{database_id}/rows/trash` | missing | risky |
| `get_database_row` | `GET /databases/{database_id}/rows/{row_id}` | missing | read |
| `move_database_row` | `POST /databases/{database_id}/rows/{row_id}/move` | missing | write |
| `press_database_button` | `POST /databases/{database_id}/rows/{row_id}/press/{property_id}` | missing | risky |
| `update_database_row_values` | `PATCH /databases/{database_id}/rows/{row_id}/values` | missing | write |
| `database_schema` | `GET /databases/{database_id}/schema` | read_database | read |
| `create_database_template` | `POST /databases/{database_id}/templates` | missing | write |
| `delete_database_template` | `DELETE /databases/{database_id}/templates/{template_id}` | missing | risky |
| `update_database_template` | `PATCH /databases/{database_id}/templates/{template_id}` | missing | write |
| `create_database_view` | `POST /databases/{database_id}/views` | missing | write |
| `delete_database_view` | `DELETE /databases/{database_id}/views/{view_id}` | missing | risky |
| `update_database_view` | `PATCH /databases/{database_id}/views/{view_id}` | missing | write |

### Docs pages

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `list_pages` | `GET /pages` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `create_page` | `POST /pages` | create_page | write |
| `list_drive_file_uses` | `GET /pages/drive-file-uses/{node_id}` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `list_page_favorites` | `GET /pages/favorites` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `move_page_favorite` | `POST /pages/favorites/{page_id}/move` | missing | write |
| `list_recent_pages` | `GET /pages/recent` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `search_pages` | `GET /pages/search` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `list_page_trash` | `GET /pages/trash` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `empty_page_trash` | `POST /pages/trash/empty` | missing | risky |
| `get_trashed_page` | `GET /pages/trash/{page_id}` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `delete_page` | `DELETE /pages/{page_id}` | move_to_trash | risky |
| `get_page` | `GET /pages/{page_id}` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `update_page` | `PATCH /pages/{page_id}` | create_page, update_page | write |
| `list_page_descendants` | `GET /pages/{page_id}/descendants` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `list_page_drive_files` | `GET /pages/{page_id}/drive-files` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `insert_page_drive_file` | `POST /pages/{page_id}/drive-files` | insert_drive_file | write |
| `resolve_page_drive_files` | `POST /pages/{page_id}/drive-files/resolve` | missing | read |
| `remove_page_drive_file` | `DELETE /pages/{page_id}/drive-files/{block_id}` | remove_drive_file | risky |
| `replace_page_drive_file` | `PUT /pages/{page_id}/drive-files/{block_id}` | replace_drive_file | write |
| `duplicate_page` | `POST /pages/{page_id}/duplicate` | missing | write |
| `export_page` | `GET /pages/{page_id}/export` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | denied |
| `remove_page_favorite` | `DELETE /pages/{page_id}/favorite` | missing | risky |
| `add_page_favorite` | `PUT /pages/{page_id}/favorite` | missing | write |
| `list_page_files` | `GET /pages/{page_id}/files` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `upload_page_file` | `POST /pages/{page_id}/files` | missing | denied |
| `download_page_file` | `GET /pages/{page_id}/files/{file_id}` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | denied |
| `get_page_file_content` | `GET /pages/{page_id}/files/{file_id}/content` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `save_page_file` | `PUT /pages/{page_id}/files/{file_id}/content` | write_file | write |
| `list_page_file_versions` | `GET /pages/{page_id}/files/{file_id}/versions` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `download_page_file_version` | `GET /pages/{page_id}/files/{file_id}/versions/{version}` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | denied |
| `restore_page_file_version` | `POST /pages/{page_id}/files/{file_id}/versions/{version}/restore` | missing | write |
| `list_linked_tasks` | `GET /pages/{page_id}/linked-tasks` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `set_page_lock` | `POST /pages/{page_id}/lock` | missing | risky |
| `move_page` | `POST /pages/{page_id}/move` | missing | write |
| `purge_page` | `DELETE /pages/{page_id}/permanent` | missing | risky |
| `restore_page` | `POST /pages/{page_id}/restore` | missing | write |
| `list_page_threads` | `GET /pages/{page_id}/threads` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `create_page_thread` | `POST /pages/{page_id}/threads` | missing | write |
| `delete_page_thread` | `DELETE /pages/{page_id}/threads/{thread_id}` | missing | risky |
| `create_page_comment` | `POST /pages/{page_id}/threads/{thread_id}/comments` | missing | write |
| `delete_page_comment` | `DELETE /pages/{page_id}/threads/{thread_id}/comments/{comment_id}` | missing | risky |
| `update_page_comment` | `PATCH /pages/{page_id}/threads/{thread_id}/comments/{comment_id}` | missing | write |
| `reopen_page_thread` | `POST /pages/{page_id}/threads/{thread_id}/reopen` | missing | write |
| `resolve_page_thread` | `POST /pages/{page_id}/threads/{thread_id}/resolve` | missing | write |
| `list_page_versions` | `GET /pages/{page_id}/versions` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `get_page_version` | `GET /pages/{page_id}/versions/{version_id}` | list_pages, search_pages, read_page, read_file, create_page, update_page, write_file, list_page_drive_files, find_drive_file_pages, insert_drive_file | read |
| `restore_page_version` | `POST /pages/{page_id}/versions/{version_id}/restore` | missing | write |
| `record_page_visit` | `POST /pages/{page_id}/visit` | missing | write |

### Drive

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `create_drive_downloads` | `POST /drive/downloads` | missing | denied |
| `create_drive_folder` | `POST /drive/folders` | drive_create_folder | write |
| `list_drive_nodes` | `GET /drive/nodes` | drive_list | read |
| `purge_drive_node` | `DELETE /drive/nodes/{node_id}` | missing | risky |
| `get_drive_node` | `GET /drive/nodes/{node_id}` | drive_info | read |
| `get_drive_file_content` | `GET /drive/nodes/{node_id}/content` | drive_read | read |
| `get_drive_download` | `GET /drive/nodes/{node_id}/download` | missing | denied |
| `list_drive_folder_files` | `GET /drive/nodes/{node_id}/files` | drive_list | read |
| `begin_drive_media` | `POST /drive/nodes/{node_id}/media` | missing | denied |
| `complete_drive_media` | `POST /drive/nodes/{node_id}/media/complete` | missing | denied |
| `move_drive_node` | `POST /drive/nodes/{node_id}/move` | drive_move | write |
| `request_drive_preview` | `POST /drive/nodes/{node_id}/preview` | missing | write |
| `get_drive_preview_file` | `GET /drive/nodes/{node_id}/preview/{role}` | missing | read |
| `rename_drive_node` | `POST /drive/nodes/{node_id}/rename` | drive_rename | write |
| `restore_drive_node` | `POST /drive/nodes/{node_id}/restore` | missing | write |
| `list_drive_shares` | `GET /drive/nodes/{node_id}/shares` | missing | read |
| `create_drive_share` | `POST /drive/nodes/{node_id}/shares` | drive_share | risky |
| `trash_drive_node` | `POST /drive/nodes/{node_id}/trash` | drive_trash | risky |
| `search_drive` | `GET /drive/search` | drive_search | read |
| `revoke_drive_share` | `POST /drive/shares/{share_id}/revoke` | missing | risky |
| `list_drive_trash` | `GET /drive/trash` | missing | read |
| `empty_drive_trash` | `POST /drive/trash/empty` | missing | risky |
| `list_drive_uploads` | `GET /drive/uploads` | missing | read |
| `start_drive_upload` | `POST /drive/uploads` | missing | denied |
| `cancel_drive_upload` | `DELETE /drive/uploads/{upload_id}` | missing | denied |
| `get_drive_upload` | `GET /drive/uploads/{upload_id}` | missing | read |
| `complete_drive_upload` | `POST /drive/uploads/{upload_id}/complete` | missing | denied |
| `sign_drive_upload_parts` | `POST /drive/uploads/{upload_id}/parts` | missing | denied |

### GitHub

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `github_workspace_settings` | `GET /github` | missing | denied |
| `save_github_app_client` | `PUT /github/client` | missing | denied |
| `start_github_manifest` | `POST /github/manifest` | missing | denied |
| `delete_github_connection` | `DELETE /github/me` | missing | denied |
| `github_connection` | `GET /github/me` | missing | denied |
| `start_github_connection` | `POST /github/me` | missing | denied |
| `finish_github_connection` | `POST /github/me/finish` | missing | denied |
| `get_github_pull` | `GET /github/pulls/{owner}/{repo}/{number}` | missing | read |
| `delete_github_pull_branch` | `DELETE /github/pulls/{owner}/{repo}/{number}/branch` | missing | risky |
| `create_github_review_comment` | `POST /github/pulls/{owner}/{repo}/{number}/comments` | missing | risky |
| `delete_github_review_comment` | `DELETE /github/pulls/{owner}/{repo}/{number}/comments/{comment_id}` | missing | risky |
| `update_github_review_comment` | `PATCH /github/pulls/{owner}/{repo}/{number}/comments/{comment_id}` | missing | risky |
| `get_github_pull_contents` | `GET /github/pulls/{owner}/{repo}/{number}/contents` | missing | read |
| `list_github_pull_conversation` | `GET /github/pulls/{owner}/{repo}/{number}/conversation` | missing | read |
| `list_github_pull_files` | `GET /github/pulls/{owner}/{repo}/{number}/files` | missing | read |
| `merge_github_pull` | `POST /github/pulls/{owner}/{repo}/{number}/merge` | missing | risky |
| `get_github_pull_merge_base` | `GET /github/pulls/{owner}/{repo}/{number}/merge-base` | missing | read |
| `discard_github_review` | `DELETE /github/pulls/{owner}/{repo}/{number}/review` | missing | risky |
| `submit_github_review` | `POST /github/pulls/{owner}/{repo}/{number}/review` | missing | risky |
| `list_github_pull_threads` | `GET /github/pulls/{owner}/{repo}/{number}/threads` | missing | read |
| `reply_github_review_thread` | `POST /github/pulls/{owner}/{repo}/{number}/threads/{thread_id}/replies` | missing | risky |
| `unresolve_github_review_thread` | `DELETE /github/pulls/{owner}/{repo}/{number}/threads/{thread_id}/resolved` | missing | risky |
| `resolve_github_review_thread` | `PUT /github/pulls/{owner}/{repo}/{number}/threads/{thread_id}/resolved` | missing | risky |
| `unmark_github_file_viewed` | `DELETE /github/pulls/{owner}/{repo}/{number}/viewed` | missing | risky |
| `mark_github_file_viewed` | `PUT /github/pulls/{owner}/{repo}/{number}/viewed` | missing | risky |

### Instance administration

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `start_image_compression` | `POST /api/v1/admin/attachments/compress` | missing | denied |
| `list_global_audit` | `GET /api/v1/admin/audit` | missing | denied |
| `export_global_audit` | `GET /api/v1/admin/audit/export` | missing | denied |
| `list_backups` | `GET /api/v1/admin/backups` | missing | denied |
| `create_backup` | `POST /api/v1/admin/backups` | missing | denied |
| `delete_backup` | `DELETE /api/v1/admin/backups/{backup_id}` | missing | denied |
| `download_backup` | `GET /api/v1/admin/backups/{backup_id}/download` | missing | denied |
| `list_backup_workspaces` | `GET /api/v1/admin/backups/{backup_id}/workspaces` | missing | denied |
| `list_backup_items` | `GET /api/v1/admin/backups/{backup_id}/workspaces/{workspace_id}/items` | missing | denied |
| `restore_backup_item` | `POST /api/v1/admin/backups/{backup_id}/workspaces/{workspace_id}/restore` | missing | denied |
| `get_job_limits` | `GET /api/v1/admin/jobs/limits` | missing | denied |
| `save_job_limits` | `PUT /api/v1/admin/jobs/limits` | missing | denied |
| `get_mail_admin` | `GET /api/v1/admin/mail` | missing | denied |
| `set_mail_admin` | `PUT /api/v1/admin/mail` | missing | denied |
| `get_mail_certificate` | `GET /api/v1/admin/mail/certificate` | missing | denied |
| `start_mail_certificate` | `POST /api/v1/admin/mail/certificate` | missing | denied |
| `clear_mail_dns_provider` | `DELETE /api/v1/admin/mail/certificate/dns-provider` | missing | denied |
| `set_mail_dns_provider` | `PUT /api/v1/admin/mail/certificate/dns-provider` | missing | denied |
| `cancel_mail_certificate_order` | `DELETE /api/v1/admin/mail/certificate/order` | missing | denied |
| `verify_mail_certificate` | `POST /api/v1/admin/mail/certificate/verify` | missing | denied |
| `move_mail_domain` | `PUT /api/v1/admin/mail/domains/{name}/workspace` | missing | denied |
| `set_mail_hostname` | `PUT /api/v1/admin/mail/hostname` | missing | denied |
| `list_instance_mail_providers` | `GET /api/v1/admin/mail/providers` | missing | denied |
| `create_instance_mail_provider` | `POST /api/v1/admin/mail/providers` | missing | denied |
| `delete_instance_mail_provider` | `DELETE /api/v1/admin/mail/providers/{provider_id}` | missing | denied |
| `update_instance_mail_provider` | `PATCH /api/v1/admin/mail/providers/{provider_id}` | missing | denied |
| `create_instance_mail_provider_send_route` | `POST /api/v1/admin/mail/providers/{provider_id}/send-route` | missing | denied |
| `set_mail_send_default` | `PUT /api/v1/admin/mail/send-default` | missing | denied |
| `list_mail_send_policies` | `GET /api/v1/admin/mail/send-policies` | missing | denied |
| `get_mail_send_policy_admin` | `GET /api/v1/admin/mail/send-policies/{workspace_id}` | missing | denied |
| `set_mail_send_policy` | `PUT /api/v1/admin/mail/send-policies/{workspace_id}` | missing | denied |
| `resume_mail_sending` | `POST /api/v1/admin/mail/send-policies/{workspace_id}/resume` | missing | denied |
| `list_instance_mail_send_routes` | `GET /api/v1/admin/mail/send-routes` | missing | denied |
| `create_instance_mail_send_route` | `POST /api/v1/admin/mail/send-routes` | missing | denied |
| `delete_instance_mail_send_route` | `DELETE /api/v1/admin/mail/send-routes/{route_id}` | missing | denied |
| `update_instance_mail_send_route` | `PATCH /api/v1/admin/mail/send-routes/{route_id}` | missing | denied |
| `test_instance_mail_send_route` | `POST /api/v1/admin/mail/send-routes/{route_id}/test` | missing | denied |
| `get_mail_send_tiers` | `GET /api/v1/admin/mail/send-tiers` | missing | denied |
| `set_mail_send_tiers` | `PUT /api/v1/admin/mail/send-tiers` | missing | denied |
| `create_mail_test_address` | `POST /api/v1/admin/mail/test-address` | missing | denied |
| `get_mail_test_address` | `GET /api/v1/admin/mail/test-address/{test_id}` | missing | denied |
| `get_instance_settings` | `GET /api/v1/admin/settings` | missing | denied |
| `save_limits` | `PUT /api/v1/admin/settings/limits` | missing | denied |
| `set_registration` | `PUT /api/v1/admin/settings/registration` | missing | denied |
| `remove_s3` | `DELETE /api/v1/admin/settings/s3` | missing | denied |
| `save_s3` | `PUT /api/v1/admin/settings/s3` | missing | denied |
| `remove_smtp` | `DELETE /api/v1/admin/settings/smtp` | missing | denied |
| `save_smtp` | `PUT /api/v1/admin/settings/smtp` | missing | denied |
| `send_test_email` | `POST /api/v1/admin/settings/smtp/test` | missing | denied |
| `save_storage_options` | `PUT /api/v1/admin/settings/storage` | missing | denied |
| `list_admin_users` | `GET /api/v1/admin/users` | missing | denied |
| `get_admin_user_summary` | `GET /api/v1/admin/users/summary` | missing | denied |
| `set_instance_admin` | `PUT /api/v1/admin/users/{user_id}/admin` | missing | denied |
| `change_user_email` | `PUT /api/v1/admin/users/{user_id}/email` | missing | denied |
| `create_recovery_link` | `POST /api/v1/admin/users/{user_id}/recovery-link` | missing | denied |
| `set_account_suspension` | `POST /api/v1/admin/users/{user_id}/suspension` | missing | denied |
| `reset_two_factor` | `POST /api/v1/admin/users/{user_id}/two-factor/reset` | missing | denied |

### Mail

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `download_mail_attachment` | `GET /mail/attachments/{attachment_id}` | missing | denied |
| `search_mail_contacts` | `GET /mail/contacts` | missing | read (private: DM of two) |
| `delete_mail_contact` | `DELETE /mail/contacts/{address}` | missing | risky (private: DM of two) |
| `get_mail_counts` | `GET /mail/counts` | missing | read (private: DM of two) |
| `list_mail_domains` | `GET /mail/domains` | missing | read (private: DM of two) |
| `create_mail_domain` | `POST /mail/domains` | missing | risky (private: DM of two) |
| `delete_mail_domain` | `DELETE /mail/domains/{domain_id}` | missing | risky (private: DM of two) |
| `get_mail_domain` | `GET /mail/domains/{domain_id}` | missing | read (private: DM of two) |
| `set_mail_domain_catch_all` | `PUT /mail/domains/{domain_id}/catch-all` | missing | risky (private: DM of two) |
| `check_mail_domain` | `POST /mail/domains/{domain_id}/check` | missing | risky (private: DM of two) |
| `rotate_mail_domain_dkim` | `POST /mail/domains/{domain_id}/dkim/rotate` | missing | risky (private: DM of two) |
| `set_mail_domain_enabled` | `PUT /mail/domains/{domain_id}/enabled` | missing | risky (private: DM of two) |
| `set_mail_domain_route` | `PUT /mail/domains/{domain_id}/route` | missing | risky (private: DM of two) |
| `set_mail_domain_send_route` | `PUT /mail/domains/{domain_id}/send-route` | missing | risky (private: DM of two) |
| `list_mail_drafts` | `GET /mail/drafts` | missing | read (private: DM of two) |
| `create_mail_draft` | `POST /mail/drafts` | mail_draft | write (private: DM of two) |
| `delete_mail_draft` | `DELETE /mail/drafts/{draft_id}` | missing | risky (private: DM of two) |
| `get_mail_draft` | `GET /mail/drafts/{draft_id}` | missing | read (private: DM of two) |
| `update_mail_draft` | `PATCH /mail/drafts/{draft_id}` | missing | write (private: DM of two) |
| `check_mail_draft` | `POST /mail/drafts/{draft_id}/check` | missing | read (private: DM of two) |
| `upload_mail_draft_file` | `POST /mail/drafts/{draft_id}/files` | missing | denied |
| `delete_mail_draft_file` | `DELETE /mail/drafts/{draft_id}/files/{file_id}` | missing | risky (private: DM of two) |
| `get_mail_draft_file` | `GET /mail/drafts/{draft_id}/files/{file_id}` | missing | denied |
| `update_mail_draft_file` | `PATCH /mail/drafts/{draft_id}/files/{file_id}` | missing | write (private: DM of two) |
| `send_mail_draft` | `POST /mail/drafts/{draft_id}/send` | mail_send | risky (private: DM of two) |
| `list_from_addresses` | `GET /mail/from-addresses` | missing | read (private: DM of two) |
| `list_mail_labels` | `GET /mail/labels` | missing | read (private: DM of two) |
| `create_mail_label` | `POST /mail/labels` | missing | write (private: DM of two) |
| `delete_mail_label` | `DELETE /mail/labels/{label_id}` | missing | risky (private: DM of two) |
| `update_mail_label` | `PATCH /mail/labels/{label_id}` | missing | write (private: DM of two) |
| `list_mailboxes` | `GET /mail/mailboxes` | missing | read (private: DM of two) |
| `create_mailbox` | `POST /mail/mailboxes` | missing | risky (private: DM of two) |
| `create_personal_mailboxes` | `POST /mail/mailboxes/bulk-personal` | missing | risky (private: DM of two) |
| `preview_personal_mailboxes` | `POST /mail/mailboxes/bulk-personal/preview` | missing | read (private: DM of two) |
| `delete_mailbox` | `DELETE /mail/mailboxes/{mailbox_id}` | missing | risky (private: DM of two) |
| `get_mailbox` | `GET /mail/mailboxes/{mailbox_id}` | missing | read (private: DM of two) |
| `update_mailbox` | `PATCH /mail/mailboxes/{mailbox_id}` | missing | risky (private: DM of two) |
| `add_mailbox_alias` | `POST /mail/mailboxes/{mailbox_id}/addresses` | missing | risky (private: DM of two) |
| `remove_mailbox_address` | `DELETE /mail/mailboxes/{mailbox_id}/addresses/{address_id}` | missing | risky (private: DM of two) |
| `update_mailbox_address` | `PATCH /mail/mailboxes/{mailbox_id}/addresses/{address_id}` | missing | risky (private: DM of two) |
| `add_mailbox_member` | `POST /mail/mailboxes/{mailbox_id}/members` | missing | risky (private: DM of two) |
| `remove_mailbox_member` | `DELETE /mail/mailboxes/{mailbox_id}/members/{membership_id}` | missing | risky (private: DM of two) |
| `set_mailbox_status` | `PUT /mail/mailboxes/{mailbox_id}/status` | missing | risky (private: DM of two) |
| `get_mailbox_vacation` | `GET /mail/mailboxes/{mailbox_id}/vacation` | missing | read (private: DM of two) |
| `put_mailbox_vacation` | `PUT /mail/mailboxes/{mailbox_id}/vacation` | missing | risky (private: DM of two) |
| `get_mail_me` | `GET /mail/me` | missing | read (private: DM of two) |
| `download_mail_message` | `GET /mail/messages/{message_id}/raw` | missing | denied |
| `create_mail_view_url` | `POST /mail/messages/{message_id}/view-url` | missing | denied |
| `list_mail_my_addresses` | `GET /mail/my-addresses` | missing | read (private: DM of two) |
| `add_mail_my_address` | `POST /mail/my-addresses` | missing | risky (private: DM of two) |
| `delete_mail_my_address` | `DELETE /mail/my-addresses/{alias_id}` | missing | risky (private: DM of two) |
| `verify_mail_my_address` | `POST /mail/my-addresses/{alias_id}/verify` | missing | risky (private: DM of two) |
| `list_mail_outbound` | `GET /mail/outbound` | missing | read (private: DM of two) |
| `cancel_mail_outbound` | `POST /mail/outbound/{outbound_id}/cancel` | missing | risky (private: DM of two) |
| `retry_mail_recipient` | `POST /mail/outbound/{outbound_id}/recipients/{recipient_id}/retry` | missing | risky (private: DM of two) |
| `list_workspace_mail_providers` | `GET /mail/providers` | missing | read (private: DM of two) |
| `create_workspace_mail_provider` | `POST /mail/providers` | missing | risky (private: DM of two) |
| `delete_workspace_mail_provider` | `DELETE /mail/providers/{provider_id}` | missing | risky (private: DM of two) |
| `update_workspace_mail_provider` | `PATCH /mail/providers/{provider_id}` | missing | risky (private: DM of two) |
| `create_workspace_mail_provider_send_route` | `POST /mail/providers/{provider_id}/send-route` | missing | risky (private: DM of two) |
| `list_failed_mail_receipts` | `GET /mail/receipts` | missing | read (private: DM of two) |
| `retry_mail_receipt` | `POST /mail/receipts/{receipt_id}/retry` | missing | risky (private: DM of two) |
| `search_mail` | `GET /mail/search` | mail_search | read (private: DM of two) |
| `get_mail_send_policy` | `GET /mail/send-policy` | missing | read (private: DM of two) |
| `list_workspace_mail_send_routes` | `GET /mail/send-routes` | missing | read (private: DM of two) |
| `create_workspace_mail_send_route` | `POST /mail/send-routes` | missing | risky (private: DM of two) |
| `delete_workspace_mail_send_route` | `DELETE /mail/send-routes/{route_id}` | missing | risky (private: DM of two) |
| `update_workspace_mail_send_route` | `PATCH /mail/send-routes/{route_id}` | missing | risky (private: DM of two) |
| `test_workspace_mail_send_route` | `POST /mail/send-routes/{route_id}/test` | missing | risky (private: DM of two) |
| `set_mail_sender_pref` | `PUT /mail/sender-prefs` | missing | risky (private: DM of two) |
| `get_mail_settings` | `GET /mail/settings/me` | missing | read (private: DM of two) |
| `put_mail_settings` | `PUT /mail/settings/me` | missing | write (private: DM of two) |
| `delete_mail_signature` | `DELETE /mail/signatures/{address_id}` | missing | risky (private: DM of two) |
| `get_mail_signature` | `GET /mail/signatures/{address_id}` | missing | read (private: DM of two) |
| `put_mail_signature` | `PUT /mail/signatures/{address_id}` | missing | write (private: DM of two) |
| `get_mail_workspace_signature` | `GET /mail/workspace-signature` | missing | read (private: DM of two) |
| `put_mail_workspace_signature` | `PUT /mail/workspace-signature` | missing | write (private: DM of two) |
| `preview_mail_workspace_signature` | `POST /mail/workspace-signature/preview` | missing | read (private: DM of two) |
| `get_mail_signature_fields` | `GET /mail/signature-fields/{membership_id}` | missing | read (private: DM of two) |
| `put_mail_signature_fields` | `PUT /mail/signature-fields/{membership_id}` | missing | write (private: DM of two) |
| `put_mailbox_signature` | `PUT /mail/mailboxes/{mailbox_id}/signature` | missing | write (private: DM of two) |
| `list_mail_snippets` | `GET /mail/snippets` | missing | read (private: DM of two) |
| `create_mail_snippet` | `POST /mail/snippets` | missing | write (private: DM of two) |
| `delete_mail_snippet` | `DELETE /mail/snippets/{snippet_id}` | missing | risky (private: DM of two) |
| `update_mail_snippet` | `PATCH /mail/snippets/{snippet_id}` | missing | write (private: DM of two) |
| `list_mail_suppressions` | `GET /mail/suppressions` | missing | read (private: DM of two) |
| `add_mail_suppression` | `POST /mail/suppressions` | missing | risky (private: DM of two) |
| `delete_mail_suppression` | `DELETE /mail/suppressions/{address}` | missing | risky (private: DM of two) |
| `list_mail_threads` | `GET /mail/threads` | mail_list | read (private: DM of two) |
| `update_mail_threads` | `POST /mail/threads/bulk` | missing | risky (private: DM of two) |
| `get_mail_thread` | `GET /mail/threads/{thread_id}` | mail_read | read (private: DM of two) |
| `update_mail_thread` | `PATCH /mail/threads/{thread_id}` | missing | write (private: DM of two) |
| `revoke_mail_file_link` | `POST /mail/threads/{thread_id}/messages/{message_id}/file-links/{link_id}/revoke` | missing | risky (private: DM of two) |
| `list_mail_trusted_senders` | `GET /mail/trusted-senders` | missing | read (private: DM of two) |
| `set_mail_trusted_sender` | `PUT /mail/trusted-senders` | missing | risky (private: DM of two) |

### Members and roles

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `list_invitations` | `GET /invitations` | missing | read |
| `create_invitation` | `POST /invitations` | missing | risky |
| `revoke_invitation` | `DELETE /invitations/{invitation_id}` | missing | risky |
| `list_members` | `GET /members` | list_members | read |
| `remove_member` | `DELETE /members/{membership_id}` | missing | risky |
| `change_member_role` | `PATCH /members/{membership_id}` | missing | risky |
| `set_member_custom_role` | `PUT /members/{membership_id}/custom-role` | missing | risky |
| `set_member_suspension` | `POST /members/{membership_id}/suspension` | missing | risky |
| `list_project_grants` | `GET /project-grants` | missing | read |
| `set_project_grant` | `PUT /project-grants` | missing | risky |
| `revoke_project_grant` | `DELETE /project-grants/{project_id}/{user_id}` | missing | risky |
| `list_roles` | `GET /roles` | missing | read |
| `create_role` | `POST /roles` | missing | risky |
| `delete_role` | `DELETE /roles/{role_id}` | missing | risky |
| `update_role` | `PATCH /roles/{role_id}` | missing | risky |

### Other non-workspace endpoints (hooks, public shares, push, images, invitations)

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `stripe_webhook` | `POST /api/v1/billing/stripe/webhook` | missing | denied |
| `list_chat_blocks` | `GET /api/v1/chat/blocks` | missing | denied |
| `unblock_chat_user` | `DELETE /api/v1/chat/blocks/{user_id}` | missing | denied |
| `block_chat_user` | `PUT /api/v1/chat/blocks/{user_id}` | missing | denied |
| `read_hook_messages` | `GET /api/v1/hooks/chat/{webhook_id}/messages` | missing | denied |
| `post_action_response` | `POST /api/v1/hooks/chat/{webhook_id}/responses/{token}` | missing | denied |
| `post_incoming_webhook` | `POST /api/v1/hooks/chat/{webhook_id}/{secret}` | missing | denied |
| `receive_support_email` | `POST /api/v1/hooks/support/{mailbox_id}/{secret}` | missing | denied |
| `get_content_image` | `GET /api/v1/image` | missing | denied |
| `github_manifest_callback` | `GET /api/v1/integrations/github/manifest/callback` | missing | denied |
| `github_connection_callback` | `GET /api/v1/integrations/github/user/callback` | missing | denied |
| `github_webhook` | `POST /api/v1/integrations/github/webhook` | missing | denied |
| `get_mail_content` | `GET /api/v1/mail/content/{token}` | missing | denied |
| `post_mail_events` | `POST /api/v1/mail/events/{kind}/{route_id}` | missing | denied |
| `get_mail_image` | `GET /api/v1/mail/image` | missing | denied |
| `post_inbound` | `POST /api/v1/mail/inbound/{kind}/{provider_id}` | missing | denied |
| `get_mail_part` | `GET /api/v1/mail/parts/{token}/{attachment_id}` | missing | denied |
| `open_public_share` | `GET /api/v1/public/drive/shares/{token}` | missing | denied |
| `download_public_share` | `GET /api/v1/public/drive/shares/{token}/download` | missing | denied |
| `public_share_folder` | `GET /api/v1/public/drive/shares/{token}/folder` | missing | denied |
| `unlock_public_share` | `POST /api/v1/public/drive/shares/{token}/unlock` | missing | denied |
| `get_push_badge` | `GET /api/v1/push/badge` | missing | denied |
| `unregister_push_device_by_body` | `DELETE /api/v1/push/devices` | missing | denied |
| `register_push_device` | `POST /api/v1/push/devices` | missing | denied |
| `unregister_push_device` | `DELETE /api/v1/push/devices/{token}` | missing | denied |
| `get_push_key` | `GET /api/v1/push/key` | missing | denied |
| `list_push_subscriptions` | `GET /api/v1/push/subscriptions` | missing | denied |
| `create_push_subscription` | `POST /api/v1/push/subscriptions` | missing | denied |
| `delete_push_subscription` | `DELETE /api/v1/push/subscriptions/{id}` | missing | denied |
| `send_test_push` | `POST /api/v1/push/test` | missing | denied |
| `user_avatar` | `GET /api/v1/users/{user_id}/avatar` | missing | denied |
| `list_workspaces` | `GET /api/v1/workspaces` | missing | read (private: DM of two) |
| `create_workspace` | `POST /api/v1/workspaces` | missing | denied |
| `accept_invitation` | `POST /api/v1/workspaces/invitations/accept` | missing | denied |
| `preview_invitation` | `POST /api/v1/workspaces/invitations/preview` | missing | denied |
| `list_trash` | `GET /api/v1/workspaces/trash` | missing | denied |
| `download_mail_file` | `GET /mail/f/{token}` | missing | denied |

### Projects

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `list_projects` | `GET /projects` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_project` | `POST /projects` | missing | write |
| `list_project_trash` | `GET /projects/trash` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `get_trashed_project` | `GET /projects/trash/{project_id}` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `list_trashed_project_tasks` | `GET /projects/trash/{project_id}/tasks` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `delete_project` | `DELETE /projects/{project_id}` | missing | risky |
| `update_project` | `PATCH /projects/{project_id}` | missing | write |
| `list_cycles` | `GET /projects/{project_id}/cycles` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_cycle` | `POST /projects/{project_id}/cycles` | missing | write |
| `delete_cycle` | `DELETE /projects/{project_id}/cycles/{cycle_id}` | missing | risky |
| `update_cycle` | `PATCH /projects/{project_id}/cycles/{cycle_id}` | missing | write |
| `move_unfinished_cycle_tasks` | `POST /projects/{project_id}/cycles/{cycle_id}/move-unfinished` | missing | risky |
| `list_project_task_fields` | `GET /projects/{project_id}/fields` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `set_project_task_fields` | `PUT /projects/{project_id}/fields` | missing | write |
| `delete_github_project_connection` | `DELETE /projects/{project_id}/github` | missing | risky |
| `github_project_settings` | `GET /projects/{project_id}/github` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `save_github_project_connection` | `PUT /projects/{project_id}/github` | missing | risky |
| `list_github_project_pulls` | `GET /projects/{project_id}/github/pulls` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `remove_project_icon` | `DELETE /projects/{project_id}/icon` | missing | risky |
| `project_icon` | `GET /projects/{project_id}/icon` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | denied |
| `upload_project_icon` | `PUT /projects/{project_id}/icon` | missing | denied |
| `put_label_rule_settings` | `PUT /projects/{project_id}/label-rule-settings` | missing | write |
| `list_label_rules` | `GET /projects/{project_id}/label-rules` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_label_rule` | `POST /projects/{project_id}/label-rules` | create_label_rule | write |
| `delete_label_rule` | `DELETE /projects/{project_id}/label-rules/{rule_id}` | missing | risky |
| `update_label_rule` | `PATCH /projects/{project_id}/label-rules/{rule_id}` | missing | write |
| `list_project_labels` | `GET /projects/{project_id}/labels` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_label` | `POST /projects/{project_id}/labels` | missing | write |
| `delete_label` | `DELETE /projects/{project_id}/labels/{label_id}` | missing | risky |
| `update_label` | `PATCH /projects/{project_id}/labels/{label_id}` | missing | write |
| `list_project_members` | `GET /projects/{project_id}/members` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `add_project_member` | `POST /projects/{project_id}/members` | missing | risky |
| `remove_project_member` | `DELETE /projects/{project_id}/members/{user_id}` | missing | risky |
| `list_milestones` | `GET /projects/{project_id}/milestones` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_milestone` | `POST /projects/{project_id}/milestones` | missing | write |
| `reorder_milestones` | `POST /projects/{project_id}/milestones/reorder` | missing | write |
| `delete_milestone` | `DELETE /projects/{project_id}/milestones/{milestone_id}` | missing | risky |
| `update_milestone` | `PATCH /projects/{project_id}/milestones/{milestone_id}` | missing | write |
| `purge_project` | `DELETE /projects/{project_id}/permanent` | missing | risky |
| `restore_project` | `POST /projects/{project_id}/restore` | missing | write |
| `list_statuses` | `GET /projects/{project_id}/statuses` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_status` | `POST /projects/{project_id}/statuses` | missing | write |
| `reorder_statuses` | `POST /projects/{project_id}/statuses/reorder` | missing | write |
| `delete_status` | `DELETE /projects/{project_id}/statuses/{status_id}` | missing | risky |
| `update_status` | `PATCH /projects/{project_id}/statuses/{status_id}` | missing | write |
| `delete_support_mailbox` | `DELETE /projects/{project_id}/support-mailbox` | missing | denied |
| `get_support_mailbox` | `GET /projects/{project_id}/support-mailbox` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | denied |
| `create_support_mailbox` | `POST /projects/{project_id}/support-mailbox` | missing | denied |
| `update_support_mailbox` | `PUT /projects/{project_id}/support-mailbox` | missing | denied |
| `rotate_support_mailbox` | `POST /projects/{project_id}/support-mailbox/rotate` | missing | denied |
| `test_support_mailbox` | `POST /projects/{project_id}/support-mailbox/test` | missing | denied |

### Public API for API tokens (duplicates of the workspace operations)

136 operations, all denied: API-token clients use them; agents use the workspace operations.

### Tasks

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `list_tasks` | `GET /tasks` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_task` | `POST /tasks` | create_task | write |
| `bulk_tasks` | `POST /tasks/bulk` | missing | risky |
| `query_tasks` | `POST /tasks/query` | missing | read |
| `reorder_tasks` | `POST /tasks/reorder` | missing | write |
| `list_task_trash` | `GET /tasks/trash` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `empty_task_trash` | `POST /tasks/trash/empty` | missing | risky |
| `get_trashed_task` | `GET /tasks/trash/{task_id}` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `delete_task` | `DELETE /tasks/{task_id}` | move_to_trash | risky |
| `get_task` | `GET /tasks/{task_id}` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `update_task` | `PATCH /tasks/{task_id}` | update_task | write |
| `list_task_activity` | `GET /tasks/{task_id}/activity` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `list_task_attachments` | `GET /tasks/{task_id}/attachments` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `upload_task_attachments` | `POST /tasks/{task_id}/attachments` | missing | denied |
| `delete_task_attachment` | `DELETE /tasks/{task_id}/attachments/{attachment_id}` | missing | risky |
| `download_task_attachment` | `GET /tasks/{task_id}/attachments/{attachment_id}/download` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | denied |
| `list_comments` | `GET /tasks/{task_id}/comments` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_comment` | `POST /tasks/{task_id}/comments` | comment_on_task | write |
| `create_attachment_comment` | `POST /tasks/{task_id}/comments/attachments` | missing | denied |
| `delete_comment` | `DELETE /tasks/{task_id}/comments/{comment_id}` | missing | risky |
| `update_comment` | `PATCH /tasks/{task_id}/comments/{comment_id}` | missing | write |
| `list_comment_attachments` | `GET /tasks/{task_id}/comments/{comment_id}/attachments` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `upload_comment_attachments` | `POST /tasks/{task_id}/comments/{comment_id}/attachments` | missing | denied |
| `delete_comment_attachment` | `DELETE /tasks/{task_id}/comments/{comment_id}/attachments/{attachment_id}` | missing | risky |
| `download_comment_attachment` | `GET /tasks/{task_id}/comments/{comment_id}/attachments/{attachment_id}/download` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | denied |
| `list_task_field_values` | `GET /tasks/{task_id}/fields` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `set_task_field_value` | `PUT /tasks/{task_id}/fields/{field_id}` | missing | write |
| `list_task_followers` | `GET /tasks/{task_id}/followers` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `unfollow_task` | `DELETE /tasks/{task_id}/followers/me` | follow_task | risky |
| `follow_task` | `PUT /tasks/{task_id}/followers/me` | follow_task | write |
| `list_github_links` | `GET /tasks/{task_id}/github-links` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `list_linked_docs` | `GET /tasks/{task_id}/linked-docs` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `link_doc` | `POST /tasks/{task_id}/linked-docs` | link_doc_to_task | write |
| `unlink_doc` | `DELETE /tasks/{task_id}/linked-docs/{page_id}` | unlink_doc_from_task | risky |
| `purge_task` | `DELETE /tasks/{task_id}/permanent` | missing | risky |
| `list_task_relations` | `GET /tasks/{task_id}/relations` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_task_relation` | `POST /tasks/{task_id}/relations` | missing | write |
| `delete_task_relation` | `DELETE /tasks/{task_id}/relations/{relation_id}` | missing | risky |
| `restore_task` | `POST /tasks/{task_id}/restore` | missing | write |
| `get_task_support` | `GET /tasks/{task_id}/support` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_support_reply` | `POST /tasks/{task_id}/support/replies` | missing | risky |
| `list_time_entries` | `GET /tasks/{task_id}/time-entries` | list_projects, search_tasks, get_task, create_task, update_task, comment_on_task, follow_task, link_doc_to_task, unlink_doc_from_task, list_label_rules, create_label_rule, list_milestones_cycles | read |
| `create_time_entry` | `POST /tasks/{task_id}/time-entries` | missing | write |

### Workspace

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `delete_workspace` | `DELETE /` | missing | denied |
| `get_workspace` | `GET /` | every agent | read |
| `rename_workspace` | `PATCH /` | missing | risky |

### Workspace settings and other areas

| Operation | Route | Agent tool before | orbit_api |
|---|---|---|---|
| `list_api_tokens` | `GET /api-tokens` | missing | denied |
| `create_api_token` | `POST /api-tokens` | missing | denied |
| `revoke_api_token` | `DELETE /api-tokens/{token_id}` | missing | denied |
| `list_audit` | `GET /audit` | missing | read |
| `get_billing` | `GET /billing` | missing | read |
| `billing_checkout` | `POST /billing/checkout` | missing | risky |
| `billing_portal` | `POST /billing/portal` | missing | risky |
| `list_workspace_exports` | `GET /exports` | missing | read |
| `create_workspace_export` | `POST /exports` | missing | risky |
| `download_workspace_export` | `GET /exports/{export_id}/download` | missing | denied |
| `get_home_layout` | `GET /home-layout` | missing | read |
| `put_home_layout` | `PUT /home-layout` | missing | write |
| `list_notion_imports` | `GET /imports/notion` | missing | read |
| `create_notion_import` | `POST /imports/notion` | missing | risky |
| `get_notion_import` | `GET /imports/notion/{import_id}` | missing | read |
| `cancel_notion_import` | `POST /imports/notion/{import_id}/cancel` | missing | risky |
| `start_notion_import` | `POST /imports/notion/{import_id}/start` | missing | risky |
| `list_labels` | `GET /labels` | missing | read |
| `remove_workspace_logo` | `DELETE /logo` | missing | risky |
| `get_workspace_logo` | `GET /logo` | missing | denied |
| `upload_workspace_logo` | `PUT /logo` | missing | denied |
| `list_notifications` | `GET /notifications` | missing | read (private: DM of two) |
| `read_all_notifications` | `POST /notifications/read-all` | missing | write (private: DM of two) |
| `read_notification` | `POST /notifications/{notification_id}/read` | missing | write (private: DM of two) |
| `delete_workspace_profile` | `DELETE /profile` | missing | risky |
| `get_workspace_profile` | `GET /profile` | missing | read |
| `put_workspace_profile` | `PUT /profile` | missing | write |
| `get_member_profile` | `GET /profiles/{user_id}` | missing | read |
| `put_member_note` | `PUT /profiles/{user_id}/note` | missing | write |
| `get_project_order` | `GET /project-order` | missing | read |
| `put_project_order` | `PUT /project-order` | missing | write |
| `restore_workspace` | `POST /restore` | missing | denied |
| `get_workspace_storage` | `GET /storage` | missing | read |
| `remove_workspace_bucket` | `DELETE /storage/bucket` | missing | risky |
| `get_workspace_bucket` | `GET /storage/bucket` | missing | read |
| `save_workspace_bucket` | `PUT /storage/bucket` | missing | risky |
| `delete_storage_file` | `DELETE /storage/files/{file_id}` | missing | risky |
| `retry_support_message` | `POST /support/messages/{message_id}/retry` | missing | risky |
| `list_task_fields` | `GET /task-fields` | missing | read |
| `create_task_field` | `POST /task-fields` | missing | write |
| `delete_task_field` | `DELETE /task-fields/{field_id}` | missing | risky |
| `update_task_field` | `PATCH /task-fields/{field_id}` | missing | write |
| `set_task_properties` | `PUT /task-properties` | missing | risky |
| `list_teamspaces` | `GET /teamspaces` | missing | read |
| `create_teamspace` | `POST /teamspaces` | missing | risky |
| `delete_teamspace` | `DELETE /teamspaces/{teamspace_id}` | missing | risky |
| `update_teamspace` | `PATCH /teamspaces/{teamspace_id}` | missing | risky |
| `move_teamspace` | `POST /teamspaces/{teamspace_id}/move` | missing | risky |
| `delete_time_entry` | `DELETE /time-entries/{entry_id}` | missing | risky |
| `update_time_entry` | `PATCH /time-entries/{entry_id}` | missing | write |
| `transfer_ownership` | `POST /transfer-ownership` | missing | denied |
| `reorder_view_favorites` | `PUT /view-favorites/order` | missing | write |
| `get_view_preference` | `GET /view-preferences/{page_key}` | missing | read |
| `put_view_preference` | `PUT /view-preferences/{page_key}` | missing | write |
| `list_views` | `GET /views` | missing | read |
| `create_view` | `POST /views` | missing | write |
| `delete_view` | `DELETE /views/{view_id}` | missing | risky |
| `get_view` | `GET /views/{view_id}` | missing | read |
| `update_view` | `PATCH /views/{view_id}` | missing | write |
| `unfavorite_view` | `DELETE /views/{view_id}/favorite` | missing | risky |
| `favorite_view` | `PUT /views/{view_id}/favorite` | missing | write |
| `list_webhooks` | `GET /webhooks` | missing | read |
| `create_webhook` | `POST /webhooks` | missing | denied |
| `delete_webhook` | `DELETE /webhooks/{webhook_id}` | missing | risky |
| `get_webhook` | `GET /webhooks/{webhook_id}` | missing | read |
| `update_webhook` | `PATCH /webhooks/{webhook_id}` | missing | risky |
| `list_webhook_deliveries` | `GET /webhooks/{webhook_id}/deliveries` | missing | read |
| `retry_webhook_delivery` | `POST /webhooks/{webhook_id}/deliveries/{delivery_id}/retry` | missing | risky |
| `rotate_webhook_secret` | `POST /webhooks/{webhook_id}/rotate-secret` | missing | denied |

