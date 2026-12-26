package loopcv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

func TestNegTitle(t *testing.T) {
	for _, bad := range []string{"Werkstudent Cloud (m/w/d)", "Praktikum Softwareentwicklung", "Praktikant DevOps", "Ausbildung Fachinformatiker", "Software Intern", "Internship Platform", "Trainee Programm", "Teilzeit Admin"} {
		if !NegTitle.MatchString(bad) {
			t.Errorf("should reject %q", bad)
		}
	}
	for _, ok := range []string{"International Platform Engineer", "Internal Tools Engineer", "Senior SRE (m/w/d)", "Site Reliability Engineer"} {
		if NegTitle.MatchString(ok) {
			t.Errorf("should accept %q", ok)
		}
	}
}

func TestGate(t *testing.T) {
	good := map[string]any{"status": "EASY_APPLY", "matchingScore": 0.7, "jobTitle": "SRE", "companyName": "Acme", "applyLink": "https://x/1"}
	c, why := Gate(good, nil, MinScore)
	if why != "" || c.ID != "acme-sre" {
		t.Fatalf("%v %+v", why, c)
	}
	mod := func(k string, v any) map[string]any {
		m := map[string]any{}
		for kk, vv := range good {
			m[kk] = vv
		}
		m[k] = v
		return m
	}
	for name, d := range map[string]map[string]any{
		"status":  mod("status", "ALREADY_SENT"),
		"nostat":  mod("status", ""),
		"score":   mod("matchingScore", 0.54),
		"title":   mod("jobTitle", "Werkstudent SRE"),
		"company": mod("companyName", ""),
		"link":    mod("applyLink", ""),
	} {
		if _, why := Gate(d, nil, MinScore); why == "" {
			t.Errorf("%s should be gated", name)
		}
	}
	if _, why := Gate(mod("status", "FORM_HAS_QUESTIONS"), nil, MinScore); why != "" {
		t.Error("FORM_HAS_QUESTIONS is actionable")
	}
	if _, why := Gate(mod("matchingScore", 0.55), nil, MinScore); why != "" {
		t.Error("score == 0.55 passes")
	}
}

func TestPace(t *testing.T) {
	p := &Pace{}
	d1 := time.Date(2026, 5, 10, 9, 0, 0, 0, time.UTC)
	if b := p.Budget(d1, 10, 300); b != 10 {
		t.Fatal(b)
	}
	p.Add(7)
	if b := p.Budget(d1, 10, 300); b != 3 {
		t.Fatal(b)
	}
	if b := p.Budget(d1.AddDate(0, 0, 1), 10, 300); b != 10 || p.MonthCount != 7 {
		t.Fatalf("next day: %d %+v", b, p)
	}
	p.MonthCount = 298
	if b := p.Budget(d1.AddDate(0, 0, 1), 10, 300); b != 2 {
		t.Fatalf("monthly cap: %d", b)
	}
	if b := p.Budget(d1.AddDate(0, 1, 0), 10, 300); b != 10 || p.MonthCount != 0 {
		t.Fatalf("new month: %d %+v", b, p)
	}
	p.Count = 10
	if p.Budget(d1.AddDate(0, 1, 0), 10, 300) != 0 {
		t.Fatal("daily cap")
	}
}

func TestFitFor(t *testing.T) {
	for s, want := range map[float64]int{0.55: 2, 0.6: 3, 0.67: 3, 0.68: 4, 0.75: 5} {
		if FitFor(s) != want {
			t.Errorf("%.2f -> %d", s, FitFor(s))
		}
	}
}

type fakeTools struct {
	mu      sync.Mutex
	details map[string]map[string]any
}

func (f *fakeTools) Tool(_ context.Context, name string, a map[string]any) (map[string]any, error) {
	switch name {
	case "list_job_searches":
		return map[string]any{"searches": []any{
			map[string]any{"searchId": "s1", "title": "Platform", "location": "Germany"},
			map[string]any{"searchId": "s2", "title": "Rust dev", "location": "Germany"},
			map[string]any{"searchId": "s3", "title": "Platform", "location": "France"},
		}}, nil
	case "get_job_results":
		if a["searchId"] != "s1" {
			return nil, fmt.Errorf("unexpected search %v", a["searchId"])
		}
		var jobs []any
		for id := range f.details {
			jobs = append(jobs, map[string]any{"jobId": id})
		}
		return map[string]any{"jobs": jobs}, nil
	case "get_match_details":
		return f.details[a["matchId"].(string)], nil
	}
	return nil, fmt.Errorf("unknown tool %s", name)
}

type fakeStore struct {
	rows    []appflow.Row
	upserts []map[string]any
	docs    []string
}

func (s *fakeStore) Export(context.Context) ([]appflow.Row, error) { return s.rows, nil }
func (s *fakeStore) Upsert(_ context.Context, f map[string]any) (any, error) {
	s.upserts = append(s.upserts, f)
	return nil, nil
}
func (s *fakeStore) AddDocument(_ context.Context, id, kind, body, src string) (any, error) {
	s.docs = append(s.docs, id+":"+kind)
	return nil, nil
}

func det(status string, score float64, title, company, link string) map[string]any {
	return map[string]any{"status": status, "matchingScore": score, "jobTitle": title, "companyName": company,
		"applyLink": link, "jobSummary": "JD text", "platform": "lever"}
}

func seedFixture() (*fakeTools, *fakeStore) {
	ft := &fakeTools{details: map[string]map[string]any{
		"m1": det("EASY_APPLY", 0.80, "SRE", "Acme", "https://jobs.lever.co/acme/1"),
		"m2": det("FORM_HAS_QUESTIONS", 0.70, "Platform Engineer", "Beta", "https://boards.greenhouse.io/beta/2"),
		"m3": det("EASY_APPLY", 0.60, "DevOps", "Gamma", "https://jobs.lever.co/gamma/3"),
		"m4": det("CLOSED", 0.90, "Closed Job", "Delta", "https://x/4"),
		"m5": det("EASY_APPLY", 0.30, "Low Score", "Eps", "https://x/5"),
		"m6": det("EASY_APPLY", 0.90, "Werkstudent DevOps", "Zeta", "https://x/6"),
		"m7": det("EASY_APPLY", 0.90, "Existing URL", "Eta", "https://www.example.com/existing/"),
		"m8": det("EASY_APPLY", 0.90, "SRE (m/w/d)", "Theta GmbH", "https://x/8"),
		"m9": det("EASY_APPLY", 0.65, "Systems Engineer", "Iota", "https://x/9"),
	}}
	fs := &fakeStore{rows: []appflow.Row{
		{"id": "old", "company": "Other", "role": "Role", "applyUrl": "https://example.com/existing"},
		{"id": "t", "company": "Theta", "role": "sre", "stage": "applied"},
	}}
	return ft, fs
}

func TestSeedGatesDedupesAndPaces(t *testing.T) {
	ft, fs := seedFixture()
	var logs []string
	pace := &Pace{}
	now := time.Date(2026, 5, 10, 9, 0, 0, 0, time.UTC)
	skip := DefaultSkipTitle
	sum, err := Seed(context.Background(), ft, fs, pace, Options{Location: "Germany", SkipTitle: skip, Max: 3, Now: now,
		Log: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Written != 3 || len(fs.upserts) != 3 || len(fs.docs) != 3 {
		t.Fatalf("%+v %d\n%s", sum, len(fs.upserts), strings.Join(logs, "\n"))
	}
	// highest scores first: m1 (0.80), m2 (0.70), m9 (0.65); m3 (0.60) loses to the cap.
	var ids []string
	for _, u := range fs.upserts {
		ids = append(ids, u["id"].(string))
		if u["stage"] != "scouted" || u["origin"] != "loopcv" {
			t.Errorf("%v", u)
		}
		if _, ok := u["fit"].(int); !ok {
			t.Errorf("fit must be int: %T", u["fit"])
		}
	}
	if strings.Join(ids, ",") != "acme-sre,beta-platform-engineer,iota-systems-engineer" {
		t.Fatalf("%v", ids)
	}
	if pace.Count != 3 || pace.MonthCount != 3 {
		t.Fatalf("%+v", pace)
	}
	if sum.Statuses["CLOSED"] != 1 {
		t.Fatalf("%v", sum.Statuses)
	}
}

func TestSeedDryRunDoesNotWriteOrPace(t *testing.T) {
	ft, fs := seedFixture()
	pace := &Pace{}
	sum, err := Seed(context.Background(), ft, fs, pace, Options{SearchIDs: []string{"s1"}, DryRun: true, Max: 10, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Written != 4 || len(fs.upserts) != 0 || pace.Count != 0 {
		t.Fatalf("%+v %+v", sum, pace)
	}
}

func TestSeedStopsWhenPaceExhausted(t *testing.T) {
	ft, fs := seedFixture()
	now := time.Date(2026, 5, 10, 9, 0, 0, 0, time.UTC)
	pace := &Pace{Date: "2026-05-10", Month: "2026-05", Count: 10, MonthCount: 10}
	sum, err := Seed(context.Background(), ft, fs, pace, Options{Max: 5, Now: now})
	if err != nil || sum.Written != 0 || len(fs.upserts) != 0 {
		t.Fatalf("%v %+v", err, sum)
	}
}

func TestClientHandshakeAndSSE(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req map[string]any
		json.Unmarshal(b, &req)
		mu.Lock()
		methods = append(methods, req["method"].(string))
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		switch req["method"] {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-1")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{"protocolVersion":"2025-06-18"}}`, req["id"])
		case "notifications/initialized":
			if r.Header.Get("Mcp-Session-Id") != "sess-1" {
				http.Error(w, "no session", 400)
				return
			}
			w.WriteHeader(202)
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			inner, _ := json.Marshal(map[string]any{"searches": []any{map[string]any{"searchId": "a"}}})
			res, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": string(inner)}}}})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", res)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "sekret")
	out, err := c.Tool(context.Background(), "list_job_searches", nil)
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := out["searches"].([]any); len(l) != 1 {
		t.Fatalf("%v", out)
	}
	if strings.Join(methods, ",") != "initialize,notifications/initialized,tools/call" {
		t.Fatalf("%v", methods)
	}
	for _, a := range auth {
		if a != "Bearer sekret" {
			t.Fatalf("auth %q", a)
		}
	}
	// second call must not re-handshake
	if _, err := c.Tool(context.Background(), "list_job_searches", nil); err != nil {
		t.Fatal(err)
	}
	if len(methods) != 4 {
		t.Fatalf("%v", methods)
	}
}

func TestClientErrorsDoNotLeakKey(t *testing.T) {
	c := NewClient("http://127.0.0.1:1/mcp", "sekret-key")
	_, err := c.Tool(context.Background(), "x", nil)
	if err == nil || strings.Contains(err.Error(), "sekret-key") {
		t.Fatalf("%v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "nope", 401) }))
	defer srv.Close()
	if _, err := NewClient(srv.URL, "k").Tool(context.Background(), "x", nil); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("%v", err)
	}
}

func TestNegTitleRestoredTerms(t *testing.T) {
	for _, bad := range []string{"Working Student DevOps", "Azubi Fachinformatiker", "Vertrieb Innendienst", "Sales Engineer",
		"Elektriker (m/w/d)", "Pflege Assistenz", "Fahrer Logistik", "Lager Mitarbeiter", "Bauleiter Hochbau",
		"Servicetechniker Kälte", "Absolvent Informatik", "Graduate Engineer", "Duales Studium Informatik", "HiWi Backend",
		"Junior Platform Engineer", "Teilzeit Admin", "Werkstudent Cloud", "Praktikum IT", "Praktikant DevOps", "Ausbildung IT", "Intern", "Internship", "Trainee"} {
		if !NegTitle.MatchString(bad) {
			t.Errorf("should reject %q", bad)
		}
	}
	for _, ok := range []string{"International Software Engineer", "Internal Platform Engineer", "Salesforce Developer", "LaGerhaus Planner", "Senior Platform Engineer"} {
		if NegTitle.MatchString(ok) {
			t.Errorf("should accept %q", ok)
		}
	}
}

type failTools struct{ key string }

func (f failTools) Tool(_ context.Context, name string, a map[string]any) (map[string]any, error) {
	switch name {
	case "list_job_searches":
		return map[string]any{"searches": []any{map[string]any{"searchId": "s1", "title": "Platform"}}}, nil
	case "get_job_results":
		var jobs []any
		for i := 0; i < 14; i++ {
			jobs = append(jobs, map[string]any{"jobId": fmt.Sprintf("m%02d", i)})
		}
		return map[string]any{"jobs": jobs}, nil
	}
	return nil, fmt.Errorf("transport down: Authorization: Bearer %s", f.key)
}

func TestSeedReportsScrubbedErrorSamples(t *testing.T) {
	const key = "lc_secretkey123"
	sum, err := Seed(context.Background(), failTools{key}, &fakeStore{}, &Pace{}, Options{Max: 5, Now: time.Now(), Key: key})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Errors != 14 {
		t.Fatalf("errors = %d, want 14", sum.Errors)
	}
	if len(sum.ErrorSamples) != 10 {
		t.Fatalf("samples = %d, want bounded to 10", len(sum.ErrorSamples))
	}
	for _, s := range sum.ErrorSamples {
		if !strings.Contains(s, "transport down") || strings.Contains(s, "secretkey") {
			t.Errorf("bad sample %q", s)
		}
	}
	// key-like token is redacted even when the key is not supplied
	sum, _ = Seed(context.Background(), failTools{"abcdefghijklmnopqrstuvwxyz0123456789"}, &fakeStore{}, &Pace{}, Options{Max: 5, Now: time.Now()})
	if len(sum.ErrorSamples) == 0 || strings.Contains(sum.ErrorSamples[0], "abcdefghij") {
		t.Fatalf("token leaked: %v", sum.ErrorSamples)
	}
}
