package github

// GithubPersonSQL is the SQL condition "user may use GitHub in workspace" (Rust github_person_sql): an active
// member, not a guest, not suspended or deleted, and not an agent's bot user. Fork (S6).
func GithubPersonSQL(workspace, user string) string {
	return "EXISTS (SELECT 1 FROM memberships gm JOIN users gu ON gu.id = gm.user_id " +
		"WHERE gm.workspace_id = " + workspace + " AND gm.user_id = " + user + " AND gm.role <> 'guest' " +
		"AND gu.suspended_at IS NULL AND gu.deleted_at IS NULL " +
		"AND NOT EXISTS (SELECT 1 FROM agent_bot WHERE agent_bot.user_id = gm.user_id) " +
		"AND NOT EXISTS (SELECT 1 FROM agent_profiles WHERE agent_profiles.user_id = gm.user_id))"
}
