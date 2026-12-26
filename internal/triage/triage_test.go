package triage

import (
	"strings"
	"testing"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

var today = time.Date(2026, 5, 10, 15, 0, 0, 0, time.UTC)

func rows() []appflow.Row {
	return []appflow.Row{
		{"id": "a", "stage": "applied", "company": "A", "nextAction": "Follow up 2026-05-14 if no reply"},
		{"id": "b", "stage": "applied", "company": "B", "followUp": "2026-05-30"},
		{"id": "c", "stage": "scouted", "company": "C", "status": "BLOCKED captcha", "deadline": "2026-05-01"},
		{"id": "d", "stage": "applied", "company": "D", "followUp": "2026-05-02T10:00:00Z"},
		{"id": "e", "stage": "rejected", "company": "E", "followUp": "2026-05-11"},
		{"id": "f", "stage": "applied", "company": "F", "deadline": "2026-01-01"},
		{"id": "g", "stage": "prep", "company": "G", "followUp": "2026-05-10"},
	}
}

func ids(a []Item) string {
	var s []string
	for _, i := range a {
		s = append(s, i.ID)
	}
	return strings.Join(s, ",")
}

func TestCompute(t *testing.T) {
	rep := Compute(rows(), Options{Today: today})
	if rep.Total != 7 || rep.StageCounts["applied"] != 4 || rep.Date != "2026-05-10" || rep.DueBy != "2026-05-17" {
		t.Fatalf("%+v", rep)
	}
	if ids(rep.FollowUps) != "g,a" {
		t.Errorf("followups %s", ids(rep.FollowUps))
	}
	if ids(rep.Overdue) != "c,d" {
		t.Errorf("overdue %s", ids(rep.Overdue))
	}
	if ids(rep.Blocked) != "c" {
		t.Errorf("blocked %s", ids(rep.Blocked))
	}
	if rep.FollowUps[1].Days != 4 {
		t.Errorf("days %d", rep.FollowUps[1].Days)
	}
}

func TestDueFlagsAndStageFilter(t *testing.T) {
	by := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	rep := Compute(rows(), Options{Today: today, DueBy: &by})
	if ids(rep.FollowUps) != "g,a,b" {
		t.Errorf("%s", ids(rep.FollowUps))
	}
	rep = Compute(rows(), Options{Today: today, DueDays: 1})
	if ids(rep.FollowUps) != "g" {
		t.Errorf("%s", ids(rep.FollowUps))
	}
	rep = Compute(rows(), Options{Today: today, Stage: "SCOUTED"})
	if rep.Total != 1 || len(rep.Blocked) != 1 {
		t.Errorf("%+v", rep)
	}
	if !strings.Contains(Compute(rows(), Options{Today: today}).Text(), "BLOCKED (1)") {
		t.Error("text output")
	}
}

func TestDueByNormalizedToUTCMidnight(t *testing.T) {
	by := time.Date(2026, 5, 10, 23, 59, 0, 0, time.UTC)
	rep := Compute(rows(), Options{Today: today, DueBy: &by})
	if rep.DueBy != "2026-05-10" || ids(rep.FollowUps) != "g" {
		t.Errorf("dueBy=%s followups=%s", rep.DueBy, ids(rep.FollowUps))
	}
}
