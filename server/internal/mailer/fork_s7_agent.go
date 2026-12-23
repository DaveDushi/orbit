package mailer

// Fork (S7): the team agent's mail.

import "fmt"

// AgentToolSignIn: the sign-in of an agent tool (a connected MCP server) ends in daysLeft days, or (nil) stopped
// working.
func AgentToolSignIn(to, workspace, tool string, daysLeft *int64, url string, personal bool) OutgoingEmail {
	subject, state := "An agent tool needs a new sign-in", "stopped working"
	if daysLeft != nil {
		unit := "days"
		if *daysLeft == 1 {
			unit = "day"
		}
		subject, state = "An agent tool's sign-in ends soon", fmt.Sprintf("ends in %d %s", *daysLeft, unit)
	}
	body := fmt.Sprintf("The sign-in of the agent tool %s in the workspace %s %s. Until an owner or admin connects "+
		"it again, the agent cannot use it.\n\nOpen Settings → Connectors and click Reconnect:\n%s\n",
		quotedName(tool), quotedName(workspace), state, url)
	if personal {
		// A person's own sign-in (Connectors): only they can connect it again.
		body = fmt.Sprintf("Your own sign-in to %s in the workspace %s %s. Until you connect it again, agents cannot "+
			"use it for your requests.\n\nOpen Settings → Connectors and click Reconnect:\n%s\n",
			quotedName(tool), quotedName(workspace), state, url)
	}
	return OutgoingEmail{To: to, Subject: subject, Body: body}
}
