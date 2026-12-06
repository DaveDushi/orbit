package access

// MayHoldGrantsSQL is the SQL condition that the membership row alias may hold a custom role or a project grant:
// an ordinary member whose account is active, and not an agent (Fork: membership::may_hold_grants_sql).
func MayHoldGrantsSQL(membership string) string {
	return "(" + membership + ".role = 'member' " +
		"AND EXISTS (SELECT 1 FROM users AS grantee WHERE grantee.id = " + membership + ".user_id " +
		"AND grantee.suspended_at IS NULL AND grantee.deleted_at IS NULL) " +
		"AND NOT EXISTS (SELECT 1 FROM agent_bot WHERE agent_bot.user_id = " + membership + ".user_id) " +
		"AND NOT EXISTS (SELECT 1 FROM agent_profiles AS grantee_agent WHERE grantee_agent.user_id = " +
		membership + ".user_id))"
}
