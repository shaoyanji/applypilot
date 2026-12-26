package ingest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

type rec struct {
	calls []map[string]any
	fail  bool
}

func (r *rec) Update(_ context.Context, f map[string]any) (any, error) {
	if r.fail {
		return nil, errors.New("boom")
	}
	r.calls = append(r.calls, f)
	return nil, nil
}

var now = time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

func res(url, status string, extra map[string]any) Result {
	r := Result{"url": url, "status": status}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

func TestStageGuardNeverOverwrites(t *testing.T) {
	var rows []appflow.Row
	results := map[string]Result{}
	protected := []string{"applied", "screening", "interview", "contacted", "rejected"}
	for i, st := range protected {
		u := "https://boards.greenhouse.io/x/jobs/" + string(rune('a'+i))
		rows = append(rows, appflow.Row{"id": st, "stage": st, "applyUrl": u})
		results[appflow.NormURL(u)] = res(u, "done", map[string]any{"submitClicked": true})
	}
	for i, st := range []string{"scouted", "prep", "lead"} {
		u := "https://jobs.lever.co/x/" + string(rune('a'+i))
		rows = append(rows, appflow.Row{"id": st, "stage": st, "applyUrl": u})
		results[appflow.NormURL(u)] = res(u, "done", map[string]any{"submitClicked": true})
	}
	up := &rec{}
	sum := Run(context.Background(), rows, results, nil, up, Options{Now: now})
	if sum.Applied != 3 || sum.Skipped != 5 || sum.SkipReasons["stage_guard"] != 5 {
		t.Fatalf("%+v", sum)
	}
	for _, c := range up.calls {
		if !appflow.Writable(c["id"].(string)) {
			t.Fatalf("wrote protected row %v", c)
		}
		if c["stage"] != "applied" || c["status"] == "" || c["nextAction"] == "" {
			t.Fatalf("update needs all four fields: %v", c)
		}
	}
}

func TestDuplicateRowsMostAdvancedWins(t *testing.T) {
	u := "https://jobs.ashbyhq.com/x/1"
	rows := []appflow.Row{
		{"id": "fresh", "stage": "scouted", "applyUrl": u},
		{"id": "old", "stage": "applied", "applyUrl": u + "/"},
	}
	up := &rec{}
	sum := Run(context.Background(), rows, map[string]Result{appflow.NormURL(u): res(u, "blocked", map[string]any{"blocker": "turnstile"})}, nil, up, Options{Now: now})
	if len(up.calls) != 0 || sum.Skipped != 1 {
		t.Fatalf("%+v %v", sum, up.calls)
	}
}

func TestDecide(t *testing.T) {
	cases := []struct {
		name  string
		r     Result
		kind  string
		stage string
		has   string
	}{
		{"done+clicked", res("https://a.com/1", "done", map[string]any{"submitClicked": true}), Applied, "applied", "Applied 2026-05-10"},
		{"done+thanks", res("https://a.com/1", "done", map[string]any{"note": "Thank you for applying!"}), Applied, "applied", ""},
		{"done bare", res("https://a.com/1", "done", nil), Unverified, "prep", "not counted as applied"},
		{"status applied", res("https://a.com/1", "applied", nil), Applied, "applied", ""},
		{"unverified", res("https://a.com/1", "unverified", nil), Unverified, "prep", ""},
		{"captcha blocker", res("https://a.com/1", "blocked", map[string]any{"blocker": "turnstile", "note": "x"}), Blocked, "prep", "turnstile"},
		{"captcha status", res("https://a.com/1", "captcha", nil), Blocked, "prep", "captcha"},
		{"failed", res("https://a.com/1", "failed", map[string]any{"note": "timeout"}), Blocked, "prep", "failed"},
		{"no-form", res("https://a.com/1", "blocked", map[string]any{"blocker": "no-form"}), Blocked, "prep", "no application form"},
		{"dry_run", res("https://a.com/1", "dry_run", nil), None, "", ""},
		{"prepared", res("https://a.com/1", "prepared", nil), None, "", ""},
	}
	for _, c := range cases {
		v := Decide(c.r, "prep", "https://a.com/1", now)
		if v.Kind != c.kind {
			t.Errorf("%s: kind %s", c.name, v.Kind)
			continue
		}
		if c.kind != None && (v.Stage != c.stage || !strings.Contains(v.Status, c.has) || v.NextAction == "") {
			t.Errorf("%s: %+v", c.name, v)
		}
	}
	// blocked/unverified never move the stage forward
	if v := Decide(res("u", "blocked", nil), "lead", "u", now); v.Stage != "lead" {
		t.Error("stage moved")
	}
}

func TestRunSummaryDryRunAndSeen(t *testing.T) {
	rows := []appflow.Row{
		{"id": "a", "stage": "scouted", "applyUrl": "https://a.com/1"},
		{"id": "b", "stage": "prep", "applyUrl": "https://b.com/1"},
		{"id": "c", "stage": "lead", "applyUrl": "https://c.com/1"},
		{"id": "d", "stage": "lead", "applyUrl": "https://d.com/1"},
	}
	results := map[string]Result{}
	for u, r := range map[string]Result{
		"https://a.com/1": res("https://a.com/1", "done", map[string]any{"submitClicked": true}),
		"https://b.com/1": res("https://b.com/1", "blocked", map[string]any{"blocker": "recaptcha"}),
		"https://c.com/1": res("https://c.com/1", "unverified", nil),
		"https://d.com/1": res("https://d.com/1", "dry_run", nil),
		"https://z.com/1": res("https://z.com/1", "done", nil),
	} {
		results[appflow.NormURL(u)] = r
	}
	up := &rec{}
	seen := Seen{}
	sum := Run(context.Background(), rows, results, seen, up, Options{DryRun: true, Now: now})
	if len(up.calls) != 0 || len(seen) != 0 {
		t.Fatal("dry run wrote")
	}
	if sum.Applied != 1 || sum.Blocked != 1 || sum.Unverified != 1 || sum.Unchanged != 1 || sum.Skipped != 1 {
		t.Fatalf("%+v", sum)
	}
	sum = Run(context.Background(), rows, results, seen, up, Options{Now: now})
	if len(up.calls) != 3 || len(seen) != 3 {
		t.Fatalf("%d calls %d seen", len(up.calls), len(seen))
	}
	// second run: seen hashes make everything unchanged
	up.calls = nil
	sum = Run(context.Background(), rows, results, seen, up, Options{Now: now})
	if len(up.calls) != 0 || sum.Unchanged != 4 || sum.Applied != 0 {
		t.Fatalf("%+v", sum)
	}
	// failing writes are counted, not remembered
	up.fail = true
	seen2 := Seen{}
	sum = Run(context.Background(), rows, results, seen2, up, Options{Now: now})
	if sum.Errors != 3 || len(seen2) != 0 {
		t.Fatalf("%+v", sum)
	}
	if !strings.Contains(sum.String(), "errors=3") {
		t.Fatal(sum.String())
	}
}

func TestParseFilesNewestWins(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.jsonl")
	newer := filepath.Join(dir, "new.jsonl")
	os.WriteFile(old, []byte("garbage\n{\"url\":\"https://a.com/1/\",\"status\":\"blocked\"}\n{\"url\":\"https://only-old.com\",\"status\":\"done\"}\n{bad json\n"), 0o600)
	os.WriteFile(newer, []byte("{\"url\":\"https://a.com/1\",\"status\":\"done\",\"submitClicked\":true}\n"), 0o600)
	t0 := time.Now().Add(-time.Hour)
	os.Chtimes(old, t0, t0)
	// pass in reverse order: mtime, not argument order, decides
	got, err := ParseFiles([]string{newer, old})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[appflow.NormURL("https://a.com/1")]["status"] != "done" {
		t.Fatalf("%v", got)
	}
	if _, err := ParseFiles([]string{filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("missing file must error")
	}
}
