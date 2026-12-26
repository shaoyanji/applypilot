// Package loopcv is the LoopCV MCP client (JSON-RPC 2.0 over HTTP) and the
// quality-gated seeding logic that turns matches into appflow leads.
package loopcv

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

// DefaultURL is LoopCV's MCP endpoint.
const DefaultURL = "https://api.loopcv.com/mcp"

// Client calls LoopCV MCP tools. The key is held privately and is only ever
// sent in the Authorization header.
type Client struct {
	URL  string
	HTTP *http.Client

	key     string
	mu      sync.Mutex
	nextID  int
	session string
	ready   bool
}

// NewClient returns a client for url ("" = DefaultURL).
func NewClient(url, key string) *Client {
	if url == "" {
		url = DefaultURL
	}
	return &Client{URL: url, key: key, HTTP: &http.Client{Timeout: 90 * time.Second}}
}

type rpcResp struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

var sseData = regexp.MustCompile(`(?m)^data:\s*(\{.*\})\s*$`)

func (c *Client) post(ctx context.Context, body any, wantReply bool) (json.RawMessage, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "applypilot-loopcv/1")
	c.mu.Lock()
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	c.mu.Unlock()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("loopcv: %w", scrub(err, c.key))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.mu.Lock()
		c.session = sid
		c.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("loopcv: HTTP %d: %s", resp.StatusCode, clip(strings.TrimSpace(string(raw)), 200))
	}
	if !wantReply {
		return nil, nil
	}
	text := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(text, "{") {
		m := sseData.FindStringSubmatch(text)
		if m == nil {
			return nil, fmt.Errorf("loopcv: unexpected response: %s", clip(text, 200))
		}
		text = m[1]
	}
	var r rpcResp
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return nil, fmt.Errorf("loopcv: bad JSON: %w", err)
	}
	if r.Error != nil {
		return nil, fmt.Errorf("loopcv: MCP error %d: %s", r.Error.Code, r.Error.Message)
	}
	return r.Result, nil
}

func scrub(err error, key string) error {
	if key == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "***"))
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	return c.post(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}, true)
}

// Initialize performs the MCP handshake once.
func (c *Client) Initialize(ctx context.Context) error {
	c.mu.Lock()
	ready := c.ready
	c.mu.Unlock()
	if ready {
		return nil
	}
	_, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "applypilot", "version": "1"},
	})
	if err != nil {
		return err
	}
	// Notification: no reply expected; servers may answer 202 with no body.
	if _, err := c.post(ctx, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}, false); err != nil {
		return err
	}
	c.mu.Lock()
	c.ready = true
	c.mu.Unlock()
	return nil
}

// Tool calls a tool and decodes the first text content as a JSON object. A
// non-JSON text is returned as {"text": ...}.
func (c *Client) Tool(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	if err := c.Initialize(ctx); err != nil {
		return nil, err
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	if len(res.Content) == 0 {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return m, nil
	}
	if res.IsError {
		return nil, fmt.Errorf("loopcv tool %s: %s", name, clip(res.Content[0].Text, 200))
	}
	var m map[string]any
	if json.Unmarshal([]byte(res.Content[0].Text), &m) != nil {
		return map[string]any{"text": res.Content[0].Text}, nil
	}
	return m, nil
}

// ToolCaller is what Seed needs from the client.
type ToolCaller interface {
	Tool(ctx context.Context, name string, args map[string]any) (map[string]any, error)
}

// Store is what Seed needs from appflow.
type Store interface {
	Export(ctx context.Context) ([]appflow.Row, error)
	Upsert(ctx context.Context, fields map[string]any) (any, error)
	AddDocument(ctx context.Context, appID, kind, body, source string) (any, error)
}

// Gate settings.
var (
	// Actionable match statuses; everything else is done or has no way in.
	Actionable = map[string]bool{"EASY_APPLY": true, "FORM_HAS_QUESTIONS": true}
	// NegTitle rejects trainee-level, part-time, and off-profile postings. It
	// ports NEG_TITLE from sources/loopcv-seed.py plus teilzeit. Word boundaries
	// keep "intern" from matching "international" or "internal".
	NegTitle = regexp.MustCompile(`(?i)\b(werkstudent\w*|working student|praktik\w*|ausbildung|azubi|` +
		`intern(ship)?|trainee|vertrieb|sales|elektriker|pflege|fahrer|lager|` +
		`bauleiter|servicetechniker|absolvent|graduate|duales studium|hiwi|junior|teilzeit)\b`)
)

// MinScore is the default matching-score gate.
const MinScore = 0.55

// Pace is the persisted seed counter.
type Pace struct {
	Date       string `json:"date"`
	Count      int    `json:"count"`
	Month      string `json:"month"`
	MonthCount int    `json:"month_count"`
}

// Budget returns how many leads may still be written under the daily and
// monthly caps, rolling the counters over when the day or month changed.
func (p *Pace) Budget(now time.Time, daily, monthly int) int {
	today, month := now.Format("2006-01-02"), now.Format("2006-01")
	if p.Month != month {
		*p = Pace{Date: today, Month: month}
	}
	if p.Date != today {
		p.Date, p.Count = today, 0
	}
	b := daily - p.Count
	if m := monthly - p.MonthCount; m < b {
		b = m
	}
	if b < 0 {
		b = 0
	}
	return b
}

// Add records written leads.
func (p *Pace) Add(n int) { p.Count += n; p.MonthCount += n }

// FitFor maps a matching score to the 1..5 fit scale.
func FitFor(score float64) int {
	switch {
	case score >= 0.75:
		return 5
	case score >= 0.68:
		return 4
	case score >= 0.60:
		return 3
	}
	return 2
}

// Options controls Seed.
type Options struct {
	Location   string
	SearchIDs  []string
	SkipTitle  *regexp.Regexp // search titles to skip
	Max        int
	DailyMax   int
	MonthlyMax int
	PerSearch  int
	MinScore   float64
	DryRun     bool
	Key        string // API key, used only to redact error samples
	Now        time.Time
	Log        func(format string, args ...any)
}

// Candidate is a match that passed the gates.
type Candidate struct {
	Score    float64
	JobID    string
	ID       string
	Company  string
	Title    string
	ApplyURL string
	Status   string
	Detail   map[string]any
	Search   map[string]any
}

// Summary is the Seed outcome.
type Summary struct {
	Checked int `json:"checked"`
	Written int `json:"written"`
	Skipped int `json:"skipped"`
	Errors  int `json:"errors"`
	// ErrorSamples holds up to maxErrorSamples redacted error messages.
	ErrorSamples []string `json:"error_samples,omitempty"`
	Budget       int      `json:"budget"`
	DryRun       bool     `json:"dry_run"`
	// Statuses counts match statuses seen.
	Statuses map[string]int `json:"statuses"`
}

const maxErrorSamples = 10

var keyLike = regexp.MustCompile(`(?i)bearer\s+\S+|[A-Za-z0-9_\-]{32,}`)

// sampleError records a redacted error message, bounded to maxErrorSamples.
func (s *Summary) sampleError(what string, err error, key string) {
	if len(s.ErrorSamples) >= maxErrorSamples {
		return
	}
	text := keyLike.ReplaceAllString(scrub(err, key).Error(), "***")
	s.ErrorSamples = append(s.ErrorSamples, clip(what+": "+text, 300))
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func num(m map[string]any, k string) float64 {
	switch v := m[k].(type) {
	case float64:
		return v
	case string:
		var f float64
		fmt.Sscanf(v, "%f", &f)
		return f
	}
	return 0
}

// Gate decides whether a match detail may become a lead. It returns the reason
// when it may not. Deduping against appflow is done separately by the caller.
func Gate(detail, job map[string]any, minScore float64) (Candidate, string) {
	status := str(detail, "status")
	if !Actionable[status] {
		return Candidate{}, "status " + orNone(status)
	}
	score := num(detail, "matchingScore")
	if score < minScore {
		return Candidate{}, fmt.Sprintf("score %.2f < %.2f", score, minScore)
	}
	title := strings.TrimSpace(firstNonEmpty(str(detail, "jobTitle"), str(job, "title")))
	company := strings.TrimSpace(firstNonEmpty(str(detail, "companyName"), str(job, "company")))
	if title == "" || company == "" {
		return Candidate{}, "missing title or company"
	}
	if NegTitle.MatchString(title) {
		return Candidate{}, "title rejected: " + title
	}
	link := firstNonEmpty(str(detail, "applyLink"), str(detail, "jobUrl"), str(job, "url"))
	if link == "" {
		return Candidate{}, "no apply link"
	}
	return Candidate{Score: score, Company: company, Title: title, ApplyURL: link, Status: status,
		ID: appflow.Slug(company + " " + title), Detail: detail}, ""
}

func orNone(s string) string {
	if s == "" {
		return "NONE"
	}
	return s
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// Seed finds matches, gates and dedupes them, and writes leads. pace is
// updated in place when leads are written (the caller persists it).
func Seed(ctx context.Context, tc ToolCaller, st Store, pace *Pace, o Options) (Summary, error) {
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.MinScore == 0 {
		o.MinScore = MinScore
	}
	if o.PerSearch <= 0 {
		o.PerSearch = 100
	}
	if o.DailyMax <= 0 {
		o.DailyMax = 10
	}
	if o.MonthlyMax <= 0 {
		o.MonthlyMax = 300
	}
	sum := Summary{DryRun: o.DryRun, Statuses: map[string]int{}}

	budget := pace.Budget(o.Now, o.DailyMax, o.MonthlyMax)
	cap := budget
	if o.Max > 0 && o.Max < cap {
		cap = o.Max
	}
	sum.Budget = cap
	if cap <= 0 {
		logf("pace: cap reached (%d/%d today, %d/%d this month); nothing written", pace.Count, o.DailyMax, pace.MonthCount, o.MonthlyMax)
		return sum, nil
	}

	res, err := tc.Tool(ctx, "list_job_searches", nil)
	if err != nil {
		return sum, err
	}
	searches, _ := res["searches"].([]any)
	var chosen []map[string]any
	want := map[string]bool{}
	for _, id := range o.SearchIDs {
		want[id] = true
	}
	for _, s := range searches {
		sm, _ := s.(map[string]any)
		if sm == nil {
			continue
		}
		if len(want) > 0 {
			if want[str(sm, "searchId")] {
				chosen = append(chosen, sm)
			}
			continue
		}
		if o.Location != "" && !strings.Contains(strings.ToLower(str(sm, "location")), strings.ToLower(o.Location)) {
			continue
		}
		if o.SkipTitle != nil && o.SkipTitle.MatchString(str(sm, "title")) {
			continue
		}
		chosen = append(chosen, sm)
	}
	if len(chosen) == 0 {
		logf("no LoopCV searches matched")
		return sum, nil
	}

	rows, err := st.Export(ctx)
	if err != nil {
		return sum, fmt.Errorf("appflow export: %w", err)
	}
	ix := appflow.NewIndex(rows)
	logf("appflow rows %d", len(rows))

	type jobRef struct {
		search, job map[string]any
	}
	jobs := map[string]jobRef{}
	var order []string
	for _, s := range chosen {
		r, err := tc.Tool(ctx, "get_job_results", map[string]any{"searchId": str(s, "searchId"), "limit": o.PerSearch, "offset": 0})
		if err != nil {
			sum.Errors++
			sum.sampleError("get_job_results "+clip(str(s, "searchId"), 8), err, o.Key)
			logf("search %s: %v", str(s, "searchId"), scrub(err, o.Key))
			continue
		}
		list, _ := r["jobs"].([]any)
		logf("search %s %s -> %d jobs", clip(str(s, "searchId"), 8), clip(str(s, "title"), 55), len(list))
		for _, j := range list {
			jm, _ := j.(map[string]any)
			id := str(jm, "jobId")
			if jm == nil || id == "" {
				continue
			}
			if _, dup := jobs[id]; !dup {
				jobs[id] = jobRef{s, jm}
				order = append(order, id)
			}
		}
	}

	// Fetch match details with a small worker pool.
	details := make(map[string]map[string]any, len(order))
	var dmu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	var errCount int
	detailErrs := map[string]error{}
	for _, id := range order {
		wg.Add(1)
		sem <- struct{}{}
		go func(id string) {
			defer wg.Done()
			defer func() { <-sem }()
			d, err := tc.Tool(ctx, "get_match_details", map[string]any{"matchId": id})
			dmu.Lock()
			defer dmu.Unlock()
			if err != nil {
				errCount++
				detailErrs[id] = err
				return
			}
			details[id] = d
		}(id)
	}
	wg.Wait()
	sum.Errors += errCount
	for _, id := range order {
		if err := detailErrs[id]; err != nil {
			sum.sampleError("get_match_details "+clip(id, 12), err, o.Key)
		}
	}
	sum.Checked = len(order)

	var eligible []Candidate
	for _, id := range order {
		d, ok := details[id]
		if !ok {
			continue
		}
		sum.Statuses[orNone(str(d, "status"))]++
		c, why := Gate(d, jobs[id].job, o.MinScore)
		if why != "" {
			continue
		}
		if ix.Has(c.ApplyURL, c.ID, c.Company, c.Title) {
			continue
		}
		c.JobID, c.Search = id, jobs[id].search
		eligible = append(eligible, c)
	}
	// Best matches first so they win the daily cap; id breaks ties stably.
	sort.SliceStable(eligible, func(i, j int) bool {
		if eligible[i].Score != eligible[j].Score {
			return eligible[i].Score > eligible[j].Score
		}
		return eligible[i].ID < eligible[j].ID
	})

	now := o.Now.UTC().Format(time.RFC3339)
	for _, c := range eligible {
		if sum.Written >= cap {
			break
		}
		// Re-check inside the run: two matches can share company+role.
		if ix.Has(c.ApplyURL, c.ID, c.Company, c.Title) {
			continue
		}
		nextAction := "Triage: review and draft"
		switch c.Status {
		case "EASY_APPLY":
			nextAction = "Auto-apply: LoopCV EASY_APPLY"
		case "FORM_HAS_QUESTIONS":
			nextAction = "Triage: form has questions"
		}
		loc := firstNonEmpty(str(c.Detail, "jobLocation"), str(c.Search, "location"))
		payload := map[string]any{
			"id": c.ID, "company": clip(c.Company, 120), "role": clip(c.Title, 180),
			"fit":        FitFor(c.Score),
			"status":     fmt.Sprintf("LoopCV %s: %s %.2f · %s", now[:10], c.Status, c.Score, loc),
			"stage":      "scouted",
			"nextAction": nextAction,
			"applyUrl":   c.ApplyURL,
			"notes":      fmt.Sprintf("loopcv matchId %s; search %s; platform %s", c.JobID, str(c.Search, "searchId"), str(c.Detail, "platform")),
			"createdAt":  now, "updatedAt": now,
			"origin": "loopcv",
		}
		if o.DryRun {
			logf("+ [%s %.2f] %s | %s | %s", c.Status, c.Score, c.ID, c.Company, clip(c.Title, 70))
		} else {
			if _, err := st.Upsert(ctx, payload); err != nil {
				sum.Errors++
				logf("! upsert failed %s: %v", c.ID, err)
				continue
			}
			if body := strings.TrimSpace(str(c.Detail, "jobSummary")); body != "" {
				if _, err := st.AddDocument(ctx, c.ID, "jd", body, c.ApplyURL); err != nil {
					sum.Errors++
					logf("! jd document failed %s: %v", c.ID, err)
				}
			}
			logf("+ [%s %.2f] %s | %s | %s", c.Status, c.Score, c.ID, c.Company, clip(c.Title, 60))
		}
		ix.Add(c.ApplyURL, c.ID, c.Company, c.Title)
		sum.Written++
	}
	sum.Skipped = sum.Checked - sum.Written
	if !o.DryRun && sum.Written > 0 {
		pace.Add(sum.Written)
	}
	return sum, nil
}

// Sha256 is exposed for callers that store JD bodies themselves.
func Sha256(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// DefaultSkipTitle is the default regex of search titles to skip.
var DefaultSkipTitle = regexp.MustCompile(`(?i)\bRust\b`)
