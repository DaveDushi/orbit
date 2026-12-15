package scheduled

// Parts of the wake-up context packs (proactive.go, team_pa.go): sections of lines read with one query each, item
// tags (task:<id>, thread:<root message id>, mail:<mail thread id>) that the heartbeat's check names back, and the
// "handled by another agent" section of the shared log (agent_nudges).

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// HandledWindowMs: after an agent nudged about or acted on an item for a person, other agents stay quiet about it for
// this long.
const HandledWindowMs = 12 * 60 * 60 * 1000

// contextSection is one titled list of a context pack: its query, and how a row becomes a line.
type contextSection struct {
	title, query string
	args         []any
	line         func(values []sql.NullString) string
}

// taskSelect reads open tasks (id, key, number, title, status, due) of the workspace $1.
const taskSelect = "SELECT t.id, p.project_key, CAST(t.number AS TEXT), t.title, s.name, CAST(t.due_at AS TEXT) " +
	"FROM tasks t JOIN projects p ON p.id = t.project_id JOIN task_statuses s ON s.id = t.status_id " +
	"WHERE t.workspace_id = $1 AND t.deleted_at IS NULL AND s.category NOT IN ('completed', 'cancelled') "

func whenIn(zone string) func(sql.NullString) string {
	return func(value sql.NullString) string {
		var ms int64
		if _, err := fmt.Sscan(value.String, &ms); err != nil {
			return ""
		}
		return LocalTime(ms, zone)
	}
}

// taskLineIn is a taskSelect row as a line: `- [task:<id>] KEY-12 Title (Status, due …)`.
func taskLineIn(zone string) func([]sql.NullString) string {
	when := whenIn(zone)
	return func(v []sql.NullString) string {
		line := "- [task:" + v[0].String + "] " + v[1].String + "-" + v[2].String + " " + excerpt(v[3].String, 120) +
			" (" + v[4].String
		if v[5].Valid {
			line += ", due " + when(v[5])
		}
		return line + ")"
	}
}

func placeOf(kind, name sql.NullString) string {
	if kind.String == "dm" {
		return "a DM"
	}
	return "#" + name.String
}

// handledSection lists what other agents handled lately for user (nil: anyone) or the team: the agent stays quiet
// about those items. Mail items are left out: they name threads of mailboxes that not everyone reads, and the mail
// sections leave out every thread nudged about lately themselves (mail_checks.go).
func handledSection(workspaceID, agentID id.ID, user *id.ID, since int64, when func(sql.NullString) string) contextSection {
	query := "SELECT n.item, u.display_name, CAST(n.created_at AS TEXT), p.display_name FROM agent_nudges n " +
		"JOIN users u ON u.id = n.agent_user_id LEFT JOIN users p ON p.id = n.user_id WHERE n.workspace_id = $1 " +
		"AND n.agent_user_id <> $2 AND n.created_at > $3 AND n.item NOT LIKE 'mail:%' "
	args := []any{workspaceID, agentID, since, contextItems}
	if user != nil {
		query += "AND (n.user_id = $5 OR n.user_id IS NULL) "
		args = append(args, *user)
	}
	query += "ORDER BY n.created_at DESC LIMIT $4"
	return contextSection{"Handled lately by another agent (stay quiet about these items; it already nudged or acted)",
		query, args, func(v []sql.NullString) string {
			who := "the team"
			if v[3].Valid {
				who = v[3].String
			}
			return "- [" + v[0].String + "] by " + v[1].String + " for " + who + ", " + when(v[2])
		}}
}

// writeSections appends each section that has rows to b.
func writeSections(ctx context.Context, q db.Querier, b *strings.Builder, sections []contextSection) error {
	for _, s := range sections {
		rows, err := q.QueryContext(ctx, s.query, s.args...)
		if err != nil {
			return err
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			return err
		}
		var lines []string
		for rows.Next() {
			values := make([]sql.NullString, len(columns))
			pointers := make([]any, len(values))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, s.line(values))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(lines) > 0 {
			b.WriteString("\n" + s.title + ":\n" + strings.Join(lines, "\n") + "\n")
		}
	}
	return nil
}
