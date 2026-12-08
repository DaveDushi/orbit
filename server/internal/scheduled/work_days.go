package scheduled

// A person's work days for the agents' heartbeat (docs/agent.md, "Work days"): the days their personal check-ins
// run, and, for the owner or admin who set a workspace's Team PA, the days of the team beat. Their own choice
// (agent_work_days) wins; else the default of their time zone.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// sundayToThursday is the time zones of countries whose work week is Sunday to Thursday (a Friday–Saturday weekend):
// Israel, Saudi Arabia, Kuwait, Qatar, Bahrain, Oman, Jordan, Iraq, Yemen, Egypt, Algeria, Libya and Sudan. The UAE
// (Asia/Dubai) moved to Monday–Friday in 2022.
var sundayToThursday = map[string]bool{
	"Asia/Jerusalem": true, "Asia/Tel_Aviv": true, "Israel": true, "Asia/Riyadh": true, "Asia/Kuwait": true,
	"Asia/Qatar": true, "Asia/Bahrain": true, "Asia/Muscat": true, "Asia/Amman": true, "Asia/Baghdad": true,
	"Asia/Aden": true, "Africa/Cairo": true, "Egypt": true, "Africa/Algiers": true, "Africa/Tripoli": true,
	"Libya": true, "Africa/Khartoum": true,
}

// DayNames are the short names of the cron weekdays (0 = Sunday).
var DayNames = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// DefaultWorkDays is the work days of a time zone: Sunday to Thursday where that is the work week, else Monday to
// Friday.
func DefaultWorkDays(zone string) []int {
	if sundayToThursday[zone] {
		return []int{0, 1, 2, 3, 4}
	}
	return []int{1, 2, 3, 4, 5}
}

// cleanDays is days sorted, without repeats; an error for an empty list or a day outside 0–6.
func cleanDays(days []int) ([]int, error) {
	out := []int{}
	for _, day := range days {
		if day < 0 || day > 6 {
			return nil, invalid("Work days are 0 (Sunday) to 6 (Saturday).")
		}
		if !slices.Contains(out, day) {
			out = append(out, day)
		}
	}
	if len(out) == 0 {
		return nil, invalid("Pick at least one work day.")
	}
	slices.Sort(out)
	return out, nil
}

// daysField is days as a cron weekday field and as the stored text: "0,1,2,3,4".
func daysField(days []int) string {
	parts := make([]string, len(days))
	for i, day := range days {
		parts[i] = strconv.Itoa(day)
	}
	return strings.Join(parts, ",")
}

func parseDays(text string) []int {
	var out []int
	for _, part := range strings.Split(text, ",") {
		if day, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && day >= 0 && day <= 6 {
			out = append(out, day)
		}
	}
	return out
}

// DaysText is days in words: "Sun–Thu", "Mon–Fri", "every day", or a list ("Mon, Wed, Fri").
func DaysText(days []int) string {
	if len(days) == 7 {
		return "every day"
	}
	consecutive := len(days) > 2
	for i := 1; i < len(days); i++ {
		consecutive = consecutive && days[i] == days[i-1]+1
	}
	if consecutive {
		return DayNames[days[0]] + "–" + DayNames[days[len(days)-1]]
	}
	names := make([]string, len(days))
	for i, day := range days {
		names[i] = DayNames[day]
	}
	return strings.Join(names, ", ")
}

// workDays is the person's work days: their choice, else the default of zone; isDefault tells which.
func workDays(ctx context.Context, q db.Querier, userID id.ID, zone string) (days []int, isDefault bool, err error) {
	var text string
	err = q.QueryRowContext(ctx, "SELECT days FROM agent_work_days WHERE user_id = $1", userID).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultWorkDays(zone), true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if days = parseDays(text); len(days) == 0 {
		return DefaultWorkDays(zone), true, nil
	}
	return days, false, nil
}

// WorkDaysRecord is the person's work days as Settings shows them.
type WorkDaysRecord struct {
	Days        []int  `json:"days"`
	DefaultDays []int  `json:"default_days"`
	IsDefault   bool   `json:"is_default"`
	TimeZone    string `json:"time_zone"`
	Text        string `json:"text"`
}

// GetWorkDays is the person's work days (with the default of their profile time zone).
func (s *Store) GetWorkDays(ctx context.Context, workspaceID, userID id.ID) (*WorkDaysRecord, error) {
	pool := s.db.Pool()
	if _, err := member(ctx, pool, workspaceID, userID); err != nil {
		return nil, err
	}
	zone, err := profileZone(ctx, pool, userID)
	if err != nil {
		return nil, err
	}
	days, isDefault, err := workDays(ctx, pool, userID, zone)
	if err != nil {
		return nil, err
	}
	return &WorkDaysRecord{Days: days, DefaultDays: DefaultWorkDays(zone), IsDefault: isDefault, TimeZone: zone,
		Text: DaysText(days)}, nil
}

// SetWorkDays saves the person's work days (nil: back to the default of their time zone) and moves the next beat of
// each of their heartbeats, and of the team beat of each Team PA they set, to the new days. Their work days are the
// same in every workspace.
func (s *Store) SetWorkDays(ctx context.Context, workspaceID, userID id.ID, days *[]int, now int64) (*WorkDaysRecord, error) {
	pool := s.db.Pool()
	if _, err := member(ctx, pool, workspaceID, userID); err != nil {
		return nil, err
	}
	var cleaned []int
	if days != nil {
		var err error
		if cleaned, err = cleanDays(*days); err != nil {
			return nil, err
		}
	}
	type beat struct {
		workspace, agent, zone string
		every, start, end      int64
	}
	rows, err := pool.QueryContext(ctx, "SELECT workspace_id, agent_user_id, time_zone, every_hours, start_hour, end_hour "+
		"FROM agent_heartbeats WHERE user_id = $1 AND enabled = 1", userID)
	if err != nil {
		return nil, err
	}
	var beats []beat
	for rows.Next() {
		var b beat
		if err := rows.Scan(&b.workspace, &b.agent, &b.zone, &b.every, &b.start, &b.end); err != nil {
			rows.Close()
			return nil, err
		}
		beats = append(beats, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	teams, err := dueIDs(ctx, pool, "SELECT workspace_id FROM agent_team_pa WHERE driver_id = $1", userID)
	if err != nil {
		return nil, err
	}
	profile, err := profileZone(ctx, pool, userID)
	if err != nil {
		return nil, err
	}
	// The days of each beat: the new choice, or the default of that beat's own time zone.
	daysFor := func(zone string) []int {
		if cleaned != nil {
			return cleaned
		}
		return DefaultWorkDays(zone)
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if cleaned == nil {
		if _, err := tx.ExecContext(ctx, "DELETE FROM agent_work_days WHERE user_id = $1", userID); err != nil {
			return nil, err
		}
	} else if _, err := tx.ExecContext(ctx, "INSERT INTO agent_work_days (user_id, days, updated_at) VALUES ($1, $2, $3) "+
		"ON CONFLICT (user_id) DO UPDATE SET days = excluded.days, updated_at = excluded.updated_at", userID,
		daysField(cleaned), now); err != nil {
		return nil, err
	}
	for _, b := range beats {
		next := nextBeat(HeartbeatSchedule(b.every, b.start, b.end, daysFor(b.zone)), b.zone, now)
		if _, err := tx.ExecContext(ctx, "UPDATE agent_heartbeats SET next_beat_at = $1, updated_at = $2 WHERE workspace_id = $3 "+
			"AND agent_user_id = $4 AND user_id = $5 AND enabled = 1", next, now, b.workspace, b.agent, userID); err != nil {
			return nil, err
		}
	}
	for _, workspace := range teams {
		var beats int64
		if err := tx.QueryRowContext(ctx, "SELECT beats_per_day FROM agent_team_pa WHERE workspace_id = $1", workspace).
			Scan(&beats); err != nil {
			return nil, err
		}
		next := nextBeat(teamSchedule(beats, daysFor(profile)), profile, now)
		if _, err := tx.ExecContext(ctx, "UPDATE agent_team_pa SET next_beat_at = $1, updated_at = $2 WHERE workspace_id = $3",
			next, now, workspace); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetWorkDays(ctx, workspaceID, userID)
}

// nextBeat is the first run of schedule after now in zone; nil when it never runs or does not parse.
func nextBeat(schedule, zone string, now int64) *int64 {
	parsed, err := ParseSchedule(schedule, zone)
	if err != nil {
		return nil
	}
	value, ok := parsed.NextAfter(now)
	if !ok {
		return nil
	}
	return &value
}
