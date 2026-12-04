//! All integration tests in one test binary: one link step and one file in `target/`, not one
//! binary for each file. Run one file with `cargo test -p orbit-server --test it -- <file>::`.

#![recursion_limit = "256"]

mod collab_support;
mod database_fixture;
mod db_fixture;
mod fake_github;
mod shared_postgres;
mod task_support;

mod account_api;
mod agent_api;
mod agent_drive;
mod agent_integrations;
mod agent_profiles;
mod agent_sandbox;
mod agent_shopify_image;
mod agent_skills;
mod agent_task_runs;
mod agent_trash;
mod api_agent_tools;
mod api_tokens_backends;
mod app_smoke;
mod apps_api;
mod attachments_api;
mod backup_items_api;
mod billing_api;
mod chat_api;
mod chat_apps;
mod chat_live;
mod chat_media;
mod chat_safety;
mod cloud_limits;
mod collab_api;
mod collab_convert;
mod collab_reconcile;
mod database_api_fixes;
mod database_api_tools;
mod database_buttons;
mod database_calendar;
mod database_csv;
mod database_export;
mod database_fields;
mod database_forms;
mod database_formula_bench;
mod database_formulas;
mod database_gallery_timeline;
mod database_moves;
mod database_relations;
mod database_templates;
mod databases;
mod doc_markdown_writes;
mod drive_api;
mod drive_import;
mod drive_shares_api;
mod email_api;
mod export_api;
mod export_markdown;
mod external_agents;
mod github_comments;
mod github_connect;
mod github_demo;
mod github_notifications;
mod github_pulls;
mod github_reviews;
mod guest_access;
mod home_layout_api;
mod improvements_api;
mod integrations_api;
mod job_limits_api;
mod label_rules_api;
mod markdown_import;
mod markdown_merge;
mod mcp_api;
mod mcp_drive_api;
mod member_suspension;
mod notifications_api;
mod notion_client;
mod notion_convert;
mod notion_import_api;
mod oauth_api;
mod openapi_contract;
mod page_comments_api;
mod page_drive_files_api;
mod page_files_api;
mod page_options_api;
mod page_versions_api;
mod pages_api;
mod private_projects;
mod profiles_api;
mod project_icons_api;
mod public_api;
mod public_api_rate_limits;
mod public_hooks_url;
mod push_api;
mod push_devices_api;
mod realtime;
mod recurring_tasks_api;
mod routine_scripts;
mod scheduled_api;
mod shortcuts_api;
mod storage_api;
mod support_api;
mod task_collab_api;
mod task_doc_links;
mod task_fields_tokens;
mod task_followers_api;
mod task_trash_api;
mod tasks_api;
mod teamspaces_api;
mod time_entries_api;
mod two_factor_api;
mod views_api;
mod webhooks_api;
mod workspace_export_api;
mod workspace_logo_api;
mod workspace_roles_api;
mod workspace_storage_api;
mod workspaces_api;

/// With `autotests = false`, cargo skips a file in `tests/` that has no `mod` line above.
#[test]
fn every_test_file_is_a_module_of_it() {
    let root = include_str!("it.rs");
    let dir = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("tests");
    let missing: Vec<String> = std::fs::read_dir(dir)
        .unwrap()
        .map(|entry| entry.unwrap().file_name().into_string().unwrap())
        .filter_map(|name| name.strip_suffix(".rs").map(str::to_owned))
        .filter(|name| name != "it" && !root.contains(&format!("\nmod {name};\n")))
        .collect();
    assert!(
        missing.is_empty(),
        "add `mod <file>;` to tests/it.rs for: {missing:?}"
    );
}
