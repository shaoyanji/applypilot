package adapters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

func TestClassify(t *testing.T) {
	cases := []struct{ url, name, cap string }{
		{"https://boards.greenhouse.io/acme/jobs/1", "greenhouse", Unattended},
		{"https://job-boards.eu.greenhouse.io/acme/jobs/1", "greenhouse", Unattended},
		{"https://jobs.ashbyhq.com/acme/uuid", "ashby", Unattended},
		{"https://jobs.lever.co/acme/uuid", "lever", Unattended},
		{"https://acme.dvinci.de/jobs/1", "dvinci", Unattended},
		{"https://acme.jobs.personio.de/job/1", "personio-prep", PrepOnly},
		{"https://acme.softgarden.io/job/1", "softgarden", PrepOnly},
		{"https://jobs.smartrecruiters.com/Acme/1", "smartrecruiters", PrepOnly},
		{"https://career5.successfactors.eu/career?x=1", "successfactors", PrepOnly},
		{"https://acme.wd3.myworkdayjobs.com/en-US/x/job/1", "workday", AccountRequired},
		{"https://careers.example.org/job/1", "manual", ManualCaptcha},
		{"not a url", "manual", ManualCaptcha},
		// host must match on a label boundary
		{"https://notgreenhouse.io/x", "manual", ManualCaptcha},
		{"https://evil.com/greenhouse.io", "manual", ManualCaptcha},
	}
	for _, c := range cases {
		a := Classify(c.url)
		if a.Name != c.name || a.Capability != c.cap {
			t.Errorf("%s -> %s/%s, want %s/%s", c.url, a.Name, a.Capability, c.name, c.cap)
		}
	}
}

func TestCaptchaDowngradesCapability(t *testing.T) {
	for page, kind := range map[string]string{
		`<div class="cf-turnstile"></div>`:                         "turnstile",
		`<script src="https://www.google.com/recaptcha/api.js">`:   "recaptcha",
		`<div class="g-recaptcha" data-sitekey="x"></div>`:         "recaptcha",
		`<iframe src="https://newassets.hcaptcha.com/x"></iframe>`: "hcaptcha",
	} {
		a, k := ClassifyPage("https://jobs.lever.co/a/b", page)
		if k != kind || a.Capability != ManualCaptcha || a.Name != "lever" {
			t.Errorf("%s: %s %+v", page, k, a)
		}
	}
	if a, k := ClassifyPage("https://jobs.lever.co/a/b", "<form></form>"); k != "" || a.Capability != Unattended {
		t.Errorf("%s %+v", k, a)
	}
}

func TestExtractApplyLink(t *testing.T) {
	page := `<a href="/privacy">Privacy</a><a href="#top">Apply</a>
	<a class="x" href="/career?career_ns=job_application&amp;company=acme&amp;id=7"><span>Apply now</span></a>`
	got := ExtractApplyLink(page, "https://career5.successfactors.eu/career?career_ns=job_listing&id=7")
	want := "https://career5.successfactors.eu/career?career_ns=job_application&company=acme&id=7"
	if got != want {
		t.Fatalf("%s", got)
	}
	if ExtractApplyLink(`<a href="/about">About</a>`, "https://x.com/") != "" {
		t.Fatal("false positive")
	}
}

func fetcher(status int, body string, err error) Fetcher {
	return func(_ context.Context, u string) (Fetched, error) {
		return Fetched{Status: status, Final: u, Body: body}, err
	}
}

func TestPlanDedupeAcrossDuplicateRows(t *testing.T) {
	rows := []appflow.Row{
		{"id": "dup", "stage": "scouted", "company": "Acme", "applyUrl": "https://boards.greenhouse.io/acme/jobs/1"},
		{"id": "canon", "stage": "applied", "company": "Acme", "applyUrl": "https://boards.greenhouse.io/acme/jobs/1/"},
		{"id": "new", "stage": "scouted", "company": "Beta", "applyUrl": "https://jobs.lever.co/beta/2"},
		{"id": "wd", "stage": "prep", "company": "Gamma", "applyUrl": "https://g.wd1.myworkdayjobs.com/x/job/3"},
		{"id": "done", "stage": "interview", "company": "Delta", "applyUrl": "https://jobs.ashbyhq.com/d/4"},
	}
	// From the export: the applied duplicate hides the scouted row entirely.
	p := BuildPlan(context.Background(), rows, nil, PlanOptions{})
	if len(p.Entries) != 2 {
		t.Fatalf("%+v", p.Entries)
	}
	byAd := map[string]Entry{}
	for _, e := range p.Entries {
		byAd[e.Adapter] = e
	}
	if byAd["lever"].Action != ActionDispatch || byAd["workday"].Action != ActionManual || byAd["workday"].Capability != AccountRequired {
		t.Fatalf("%+v", p.Entries)
	}
	// Explicit URLs: applied side is reported as skip.
	p = BuildPlan(context.Background(), rows, []string{
		"https://boards.greenhouse.io/acme/jobs/1", "https://www.boards.greenhouse.io/acme/jobs/1/", "https://jobs.ashbyhq.com/d/4", "https://acme.softgarden.io/j/9",
	}, PlanOptions{})
	if len(p.Entries) != 3 {
		t.Fatalf("duplicate URLs not collapsed: %+v", p.Entries)
	}
	if p.Entries[0].Action != ActionSkip || p.Entries[0].ID != "canon" || !strings.Contains(p.Entries[0].Reason, "applied") {
		t.Fatalf("%+v", p.Entries[0])
	}
	if p.Entries[1].Action != ActionSkip || p.Entries[2].Action != ActionPrep {
		t.Fatalf("%+v", p.Entries)
	}
}

func TestPlanCheckURL(t *testing.T) {
	u := []string{"https://jobs.lever.co/a/1"}
	p := BuildPlan(context.Background(), nil, u, PlanOptions{CheckURL: true, Fetch: fetcher(404, "", nil)})
	e := p.Entries[0]
	if e.Action != ActionSkip || e.Resolves == nil || *e.Resolves || e.HTTPStatus != 404 {
		t.Fatalf("%+v", e)
	}
	p = BuildPlan(context.Background(), nil, u, PlanOptions{CheckURL: true, Fetch: fetcher(0, "", errors.New("dns"))})
	if p.Entries[0].Action != ActionSkip || !strings.Contains(p.Entries[0].Reason, "dns") {
		t.Fatalf("%+v", p.Entries[0])
	}
	p = BuildPlan(context.Background(), nil, u, PlanOptions{CheckURL: true, Fetch: fetcher(200, `<div class="cf-turnstile"></div>`, nil)})
	e = p.Entries[0]
	if e.Action != ActionManual || e.Capability != ManualCaptcha || e.Captcha != "turnstile" {
		t.Fatalf("%+v", e)
	}
	p = BuildPlan(context.Background(), nil, u, PlanOptions{CheckURL: true, Fetch: fetcher(200, "<form></form>", nil)})
	if p.Entries[0].Action != ActionDispatch || !*p.Entries[0].Resolves {
		t.Fatalf("%+v", p.Entries[0])
	}
	sf := []string{"https://career5.successfactors.eu/career?id=1"}
	p = BuildPlan(context.Background(), nil, sf, PlanOptions{CheckURL: true, Fetch: fetcher(200, `<a href="/apply?id=1">Apply</a>`, nil)})
	if p.Entries[0].ApplyLink != "https://career5.successfactors.eu/apply?id=1" || p.Entries[0].Action != ActionPrep {
		t.Fatalf("%+v", p.Entries[0])
	}
	p = BuildPlan(context.Background(), nil, sf, PlanOptions{CheckURL: true, Fetch: fetcher(200, `<p>nothing</p>`, nil)})
	if p.Entries[0].Action != ActionManual {
		t.Fatalf("%+v", p.Entries[0])
	}
}

func TestNormalizeDriverNeverClaimsApplied(t *testing.T) {
	for _, st := range []string{"applied", "done"} {
		r := NormalizeDriverOutput("u", []byte("log line\n{\"status\":\""+st+"\",\"note\":\"ok\"}\n"))
		if r.Status != "unverified" || r.Confirmed {
			t.Errorf("%s -> %+v", st, r)
		}
	}
	r := NormalizeDriverOutput("u", []byte(`{"url":"https://x","status":"blocked","blocker":"turnstile"}`))
	if r.Status != "blocked" || r.Blocker != "turnstile" || r.URL != "https://x" {
		t.Errorf("%+v", r)
	}
	if r := NormalizeDriverOutput("u", []byte("nothing")); r.Status != "error" {
		t.Errorf("%+v", r)
	}
	if r := NormalizeDriverOutput("u", []byte(`{"status":"prepared"}`)); r.Status != "prepared" {
		t.Errorf("%+v", r)
	}
	if r := NormalizeDriverOutput("u", []byte(`{"status":"filled","note":"dry run"}`)); r.Status != "filled" {
		t.Errorf("%+v", r)
	}
}

func TestExecRunsDriverWithModeFlags(t *testing.T) {
	dir := t.TempDir()
	drv := filepath.Join(dir, "driver.sh")
	script := "#!/bin/sh\necho \"args: $*\" >&2\necho \"{\\\"status\\\":\\\"filled\\\",\\\"note\\\":\\\"$*\\\"}\"\n"
	if err := os.WriteFile(drv, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	p := Plan{Entries: []Entry{
		{URL: "https://jobs.lever.co/a/1", Action: ActionDispatch},
		{URL: "https://x.softgarden.io/j/1", Action: ActionPrep},
		{URL: "https://w.myworkdayjobs.com/j", Action: ActionManual},
		{URL: "https://old", Action: ActionSkip},
	}}
	res, err := Exec(context.Background(), p, drv, "127.0.0.1:9222", false)
	if err != nil || len(res) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	if !strings.Contains(res[0].Note, "--dry") || !strings.Contains(res[1].Note, "--prep") {
		t.Fatalf("%+v", res)
	}
	res, _ = Exec(context.Background(), p, drv, "", true)
	if !strings.Contains(res[0].Note, "--prep") {
		t.Fatalf("%+v", res)
	}
	if _, err := Exec(context.Background(), p, "", "", false); err == nil {
		t.Fatal("missing driver must error")
	}
	n, a := DriverCommand("/x/apply_cdp.js", "u", "--dry")
	if n != "node" || a[0] != "/x/apply_cdp.js" {
		t.Fatalf("%s %v", n, a)
	}
}
