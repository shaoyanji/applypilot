// Package triage turns an appflow export into the daily pipeline report.
package triage

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

// Options controls Compute.
type Options struct {
	Today   time.Time  // reference day; zero means now (UTC)
	DueDays int        // follow-ups within this many days; 0 means 7
	DueBy   *time.Time // overrides DueDays: follow-ups up to and including this day
	Stage   string     // restrict to one stage
}

// Item is one row worth attention.
type Item struct {
	ID      string `json:"id"`
	Company string `json:"company"`
	Role    string `json:"role"`
	Stage   string `json:"stage"`
	Kind    string `json:"kind"` // followUp, nextAction, deadline, blocked
	Date    string `json:"date,omitempty"`
	Days    int    `json:"days,omitempty"` // days from today; negative = overdue
	Detail  string `json:"detail,omitempty"`
}

// Report is the triage output.
type Report struct {
	Date        string         `json:"date"`
	Total       int            `json:"total"`
	StageCounts map[string]int `json:"stage_counts"`
	DueBy       string         `json:"due_by"`
	FollowUps   []Item         `json:"follow_ups"`
	Blocked     []Item         `json:"blocked"`
	Overdue     []Item         `json:"overdue"`
}

var dateRE = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})\b`)

// ParseDate reads YYYY-MM-DD, optionally followed by a time (RFC3339 too).
func ParseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 10 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", s[:10])
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func closed(stage string) bool {
	switch stage {
	case "rejected", "dead", "duplicate":
		return true
	}
	return false
}

// Compute builds the report.
func Compute(rows []appflow.Row, o Options) Report {
	today := o.Today
	if today.IsZero() {
		today = time.Now().UTC()
	}
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	days := o.DueDays
	if days <= 0 {
		days = 7
	}
	cutoff := today.AddDate(0, 0, days)
	if o.DueBy != nil {
		d := o.DueBy.UTC()
		cutoff = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	}
	rep := Report{
		Date: today.Format("2006-01-02"), StageCounts: map[string]int{}, DueBy: cutoff.Format("2006-01-02"),
		FollowUps: []Item{}, Blocked: []Item{}, Overdue: []Item{},
	}
	want := strings.ToLower(strings.TrimSpace(o.Stage))
	for _, r := range rows {
		stage := strings.ToLower(r.Str("stage"))
		if want != "" && stage != want {
			continue
		}
		rep.Total++
		label := stage
		if label == "" {
			label = "-"
		}
		rep.StageCounts[label]++
		mk := func(kind string, d time.Time, detail string) Item {
			return Item{ID: r.Str("id"), Company: r.Str("company"), Role: r.Str("role"), Stage: label, Kind: kind,
				Date: d.Format("2006-01-02"), Days: int(d.Sub(today).Hours() / 24), Detail: detail}
		}
		if strings.Contains(strings.ToUpper(r.Str("status")), "BLOCKED") || stage == "blocked" {
			rep.Blocked = append(rep.Blocked, Item{ID: r.Str("id"), Company: r.Str("company"), Role: r.Str("role"),
				Stage: label, Kind: "blocked", Detail: clip(r.Str("status"), 100)})
		}
		if closed(stage) {
			continue
		}
		type src struct {
			kind, val string
		}
		var dates []src
		if v := r.Str("followUp"); v != "" {
			dates = append(dates, src{"followUp", v})
		}
		if m := dateRE.FindString(r.Str("nextAction")); m != "" {
			dates = append(dates, src{"nextAction", m})
		}
		for _, s := range dates {
			d, ok := ParseDate(s.val)
			if !ok {
				if m := dateRE.FindString(s.val); m != "" {
					d, ok = ParseDate(m)
				}
			}
			if !ok {
				continue
			}
			switch {
			case d.Before(today):
				rep.Overdue = append(rep.Overdue, mk(s.kind, d, clip(r.Str("nextAction"), 100)))
			case !d.After(cutoff):
				rep.FollowUps = append(rep.FollowUps, mk(s.kind, d, clip(r.Str("nextAction"), 100)))
			}
		}
		if dl := r.Str("deadline"); dl != "" && !appflow.AppliedSide(stage) {
			if d, ok := ParseDate(dl); ok && d.Before(today) {
				rep.Overdue = append(rep.Overdue, mk("deadline", d, "deadline passed"))
			}
		}
	}
	byDate := func(a []Item) {
		sort.SliceStable(a, func(i, j int) bool {
			if a[i].Date != a[j].Date {
				return a[i].Date < a[j].Date
			}
			return a[i].ID < a[j].ID
		})
	}
	byDate(rep.FollowUps)
	byDate(rep.Overdue)
	return rep
}

// Text renders the report for a terminal.
func (r Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Triage %s: %d applications\n\nStages:\n", r.Date, r.Total)
	keys := make([]string, 0, len(r.StageCounts))
	for k := range r.StageCounts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if r.StageCounts[keys[i]] != r.StageCounts[keys[j]] {
			return r.StageCounts[keys[i]] > r.StageCounts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		fmt.Fprintf(&b, "  %-12s %d\n", k, r.StageCounts[k])
	}
	section := func(title string, items []Item) {
		fmt.Fprintf(&b, "\n%s (%d):\n", title, len(items))
		for _, it := range items {
			when := it.Date
			if when != "" {
				when += fmt.Sprintf(" (%+dd)", it.Days)
			}
			fmt.Fprintf(&b, "  %-28s %-12s %-10s %s | %s %s\n", clip(it.ID, 28), it.Stage, it.Kind, when, it.Company, clip(it.Detail, 70))
		}
	}
	section("Follow-ups due by "+r.DueBy, r.FollowUps)
	section("Overdue", r.Overdue)
	section("BLOCKED", r.Blocked)
	return b.String()
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
