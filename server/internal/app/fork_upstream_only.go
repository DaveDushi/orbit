package app

// Fork: upstream-only domains that the fork keeps off: the Asana, Linear,
// Trello, Obsidian and Orbit importers, import people, and custom pages. Their mount files call
// registerUpstreamOnly instead of register, so their routes answer route_not_found as the fork always did, and their
// jobs and schedules are not set up. To turn one on, change its call back to register and add its routes to
// packages/api/src/generated/openapi.json.
var upstreamOnly []func(*Mount) error

// forkMailOff keeps the mail store out of the public API and MCP (withPublicMail): no token can hold a mail:* scope
// (apitokens.AllScopes). The web app's mail routes and the agent's mail tools (agent/mail_tools.go) are on.
const forkMailOff = true

func registerUpstreamOnly(mount func(*Mount) error) { upstreamOnly = append(upstreamOnly, mount) }
