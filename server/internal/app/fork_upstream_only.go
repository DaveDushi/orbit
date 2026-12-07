package app

import "strings"

// Fork: upstream-only domains that the fork keeps off: mail (web, transport, SMTP listener), the Asana, Linear,
// Trello, Obsidian and Orbit importers, import people, and custom pages. Their mount files call
// registerUpstreamOnly instead of register, so their routes answer route_not_found as on the Rust fork, and their
// jobs and schedules are not set up. To turn one on, change its call back to register and add its routes to
// packages/api/src/generated/openapi.json.
var upstreamOnly []func(*Mount) error

// forkMailOff keeps the mail store out of the public API and MCP too (withPublicMail).
const forkMailOff = true

func registerUpstreamOnly(mount func(*Mount) error) { upstreamOnly = append(upstreamOnly, mount) }

// upstreamOnlySchedule reports a built-in schedule of an upstream-only domain: ensureSchedules leaves it out, so
// the schedules table (shared with the Rust fork on a rollback) gets no job kind that no server handles.
func upstreamOnlySchedule(kind string) bool { return strings.HasPrefix(kind, "mail.") }
