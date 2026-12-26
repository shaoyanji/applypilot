// Package adapters classifies application URLs by ATS, builds the safe
// dispatch plan, and runs the external browser driver. It never solves
// captchas and never reports an application as sent on its own authority.
package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

// Capabilities say how far automation may go for an ATS.
const (
	Unattended      = "unattended"
	PrepOnly        = "prep-only"
	AccountRequired = "account-required"
	ManualCaptcha   = "manual-captcha"
)

// Adapter is one registry entry.
type Adapter struct {
	Name       string   `json:"name"`
	Capability string   `json:"capability"`
	Hosts      []string `json:"hosts"`
	Note       string   `json:"note,omitempty"`
}

// Registry lists the known ATS adapters in match order. "manual" is the
// fallback and is not host-matched.
var Registry = []Adapter{
	{"greenhouse", Unattended, []string{"greenhouse.io"}, "boards.greenhouse.io, job-boards.greenhouse.io"},
	{"ashby", Unattended, []string{"ashbyhq.com"}, "jobs.ashbyhq.com"},
	{"lever", Unattended, []string{"lever.co"}, "jobs.lever.co"},
	{"dvinci", Unattended, []string{"dvinci.de", "dvinci-hr.com", "dvinci-easy.com"}, "generic CDP form filler; no captcha or account, submits and reaches a confirmation page"},
	{"personio-prep", PrepOnly, []string{"personio.de", "personio.com"}, "fill and leave for a human click"},
	{"softgarden", PrepOnly, []string{"softgarden.io", "softgarden.de"}, "three-step wizard; human submits"},
	{"smartrecruiters", PrepOnly, []string{"smartrecruiters.com"}, "fill and leave for a human click"},
	{"successfactors", PrepOnly, []string{"successfactors.com", "successfactors.eu", "sapsf.com", "sapsf.eu"}, "listing page: extract the apply link first"},
	{"workday", AccountRequired, []string{"myworkdayjobs.com", "myworkdaysite.com", "workday.com"}, "needs an account; human only"},
}

// Manual is the fallback entry for unknown hosts.
var Manual = Adapter{Name: "manual", Capability: ManualCaptcha, Note: "unknown ATS; human only"}

// Host returns the lowercase hostname of a URL ("" if unparsable).
func Host(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func hostMatches(host, suffix string) bool {
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}

// Classify maps a URL to its adapter by host.
func Classify(raw string) Adapter {
	h := Host(raw)
	if h != "" {
		for _, a := range Registry {
			for _, s := range a.Hosts {
				if hostMatches(h, s) {
					return a
				}
			}
		}
	}
	return Manual
}

var captchaMarkers = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"turnstile", regexp.MustCompile(`(?i)cf-turnstile|challenges\.cloudflare\.com|turnstile`)},
	{"recaptcha", regexp.MustCompile(`(?i)g-recaptcha|google\.com/recaptcha|recaptcha/api`)},
	{"hcaptcha", regexp.MustCompile(`(?i)h-captcha|hcaptcha\.com`)},
}

// DetectCaptcha returns the captcha kind found in page markup, or "".
func DetectCaptcha(page string) string {
	for _, m := range captchaMarkers {
		if m.re.MatchString(page) {
			return m.kind
		}
	}
	return ""
}

// ClassifyPage is Classify refined by the fetched page: any Turnstile or
// reCAPTCHA marker downgrades the capability to manual-captcha.
func ClassifyPage(raw, page string) (Adapter, string) {
	a := Classify(raw)
	kind := DetectCaptcha(page)
	if kind != "" {
		a.Capability = ManualCaptcha
	}
	return a, kind
}

var anchorRE = regexp.MustCompile(`(?is)<a\b[^>]*?href\s*=\s*["']([^"']+)["'][^>]*>(.*?)</a>`)
var tagRE = regexp.MustCompile(`(?s)<[^>]*>`)
var applyHrefRE = regexp.MustCompile(`(?i)apply|bewerb`)
var applyTextRE = regexp.MustCompile(`(?i)^\s*(apply( now| for this job)?|jetzt bewerben|bewerben|zur bewerbung)\s*$`)

// ExtractApplyLink finds the apply link on a listing page (SuccessFactors
// listings link out to the real form). base resolves relative links.
func ExtractApplyLink(page, base string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ""
	}
	for _, m := range anchorRE.FindAllStringSubmatch(page, -1) {
		href := html.UnescapeString(strings.TrimSpace(m[1]))
		text := html.UnescapeString(tagRE.ReplaceAllString(m[2], ""))
		if strings.HasPrefix(strings.ToLower(href), "javascript:") || strings.HasPrefix(href, "#") || strings.HasPrefix(strings.ToLower(href), "mailto:") {
			continue
		}
		if applyTextRE.MatchString(text) || applyHrefRE.MatchString(href) {
			ref, err := url.Parse(href)
			if err != nil {
				continue
			}
			return b.ResolveReference(ref).String()
		}
	}
	return ""
}

// Fetched is the outcome of checking a URL.
type Fetched struct {
	Status int
	Final  string
	Body   string
}

// Fetcher retrieves a page for --check-url. Tests substitute their own.
type Fetcher func(ctx context.Context, rawURL string) (Fetched, error)

// HTTPFetcher is the default Fetcher: GET with redirects, 15s, 2 MiB cap.
func HTTPFetcher(ctx context.Context, rawURL string) (Fetched, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Fetched{}, err
	}
	req.Header.Set("User-Agent", "applypilot/1 (+link check)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Fetched{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return Fetched{Status: resp.StatusCode, Final: resp.Request.URL.String(), Body: string(body)}, nil
}

// Plan actions.
const (
	ActionDispatch = "dispatch" // driver may run unattended
	ActionPrep     = "prep"     // driver may fill, a human submits
	ActionManual   = "manual"   // human only
	ActionSkip     = "skip"     // do nothing
)

// Entry is one line of the dispatch plan.
type Entry struct {
	URL        string `json:"url"`
	ID         string `json:"id,omitempty"`
	Company    string `json:"company,omitempty"`
	Stage      string `json:"stage,omitempty"`
	Adapter    string `json:"adapter"`
	Capability string `json:"capability"`
	Action     string `json:"action"`
	Reason     string `json:"reason,omitempty"`
	Resolves   *bool  `json:"resolves,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Captcha    string `json:"captcha,omitempty"`
	ApplyLink  string `json:"apply_link,omitempty"`
}

// Plan is the safe dispatch plan.
type Plan struct {
	Generated string  `json:"generated"`
	Mode      string  `json:"mode"`
	Entries   []Entry `json:"entries"`
}

// PlanOptions controls BuildPlan.
type PlanOptions struct {
	CheckURL bool
	Fetch    Fetcher
	Now      time.Time
}

func actionFor(capability string) string {
	switch capability {
	case Unattended:
		return ActionDispatch
	case PrepOnly:
		return ActionPrep
	}
	return ActionManual
}

// BuildPlan classifies candidate URLs. With no urls, every pre-application row
// (scouted/prep/lead) in the export is a candidate. URLs whose most-advanced
// duplicate row is already on the applied side are skipped.
func BuildPlan(ctx context.Context, rows []appflow.Row, urls []string, o PlanOptions) Plan {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Fetch == nil {
		o.Fetch = HTTPFetcher
	}
	best := appflow.ByURL(rows)
	type cand struct{ raw, key string }
	var cands []cand
	if len(urls) > 0 {
		seen := map[string]bool{}
		for _, u := range urls {
			k := appflow.NormURL(u)
			if k != "" && !seen[k] {
				seen[k] = true
				cands = append(cands, cand{strings.TrimSpace(u), k})
			}
		}
	} else {
		for k, r := range best {
			if appflow.Writable(r.Stage()) {
				cands = append(cands, cand{r.Str("applyUrl"), k})
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].key < cands[j].key })
	}
	plan := Plan{Generated: o.Now.UTC().Format(time.RFC3339), Mode: "plan", Entries: []Entry{}}
	for _, c := range cands {
		a := Classify(c.raw)
		e := Entry{URL: c.raw, Adapter: a.Name, Capability: a.Capability, Action: actionFor(a.Capability)}
		if r, ok := best[c.key]; ok {
			e.ID, e.Company, e.Stage = r.Str("id"), r.Str("company"), r.Stage()
			if appflow.AppliedSide(e.Stage) {
				e.Action = ActionSkip
				e.Reason = fmt.Sprintf("already %s (row %s); most advanced duplicate wins", e.Stage, e.ID)
				plan.Entries = append(plan.Entries, e)
				continue
			}
		}
		if o.CheckURL {
			f, err := o.Fetch(ctx, c.raw)
			ok := err == nil && f.Status >= 200 && f.Status < 400
			e.Resolves = &ok
			e.HTTPStatus = f.Status
			switch {
			case err != nil:
				e.Action, e.Reason = ActionSkip, "url check failed: "+err.Error()
			case !ok:
				e.Action, e.Reason = ActionSkip, fmt.Sprintf("url no longer resolves (HTTP %d)", f.Status)
			default:
				pa, kind := ClassifyPage(c.raw, f.Body)
				if kind != "" {
					e.Captcha, e.Capability, e.Action = kind, pa.Capability, ActionManual
					e.Reason = kind + " challenge present; never solved automatically"
				}
				if a.Name == "successfactors" {
					base := f.Final
					if base == "" {
						base = c.raw
					}
					if link := ExtractApplyLink(f.Body, base); link != "" {
						e.ApplyLink = link
						e.Reason = strings.TrimSpace(e.Reason + " listing page: apply link extracted")
					} else {
						e.Action, e.Reason = ActionManual, "listing page without a recognisable apply link"
					}
				}
			}
		}
		if e.Reason == "" {
			e.Reason = a.Note
		}
		plan.Entries = append(plan.Entries, e)
	}
	return plan
}

// DriverResult is a normalised driver result line.
type DriverResult struct {
	URL       string `json:"url"`
	Status    string `json:"status"` // prepared, filled, blocked, unverified, error
	Blocker   string `json:"blocker,omitempty"`
	Note      string `json:"note,omitempty"`
	Confirmed bool   `json:"confirmed"`
}

// NormalizeDriverOutput reads the last JSON object line of driver stdout.
// applypilot runs the driver in --dry/--prep only, so it can never confirm a
// submission: a reported "applied" or "done" is downgraded to unverified.
func NormalizeDriverOutput(url string, out []byte) DriverResult {
	res := DriverResult{URL: url, Status: "error", Note: "driver produced no JSON result"}
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var raw map[string]any
		if json.Unmarshal([]byte(l), &raw) != nil {
			continue
		}
		s := func(k string) string { v, _ := raw[k].(string); return v }
		res = DriverResult{URL: url, Blocker: s("blocker"), Note: s("note")}
		if u := s("url"); u != "" {
			res.URL = u
		}
		switch strings.ToLower(s("status")) {
		case "prepared":
			res.Status = "prepared"
		case "filled", "dry_run", "dry":
			res.Status = "filled"
		case "blocked", "captcha":
			res.Status = "blocked"
		case "applied", "done", "unverified":
			res.Status = "unverified"
			res.Note = strings.TrimSpace("driver reported " + s("status") + " but applypilot cannot confirm it; verify by hand. " + res.Note)
		default:
			res.Status = "error"
			if res.Note == "" {
				res.Note = "unrecognised driver status " + s("status")
			}
		}
		return res
	}
	return res
}

// DriverCommand builds the command line for the driver. A .js/.mjs/.cjs path
// runs under node.
func DriverCommand(driver, targetURL, mode string) (string, []string) {
	args := []string{"--url", targetURL, mode}
	if strings.HasSuffix(driver, ".js") || strings.HasSuffix(driver, ".mjs") || strings.HasSuffix(driver, ".cjs") {
		return "node", append([]string{driver}, args...)
	}
	return driver, args
}

// Exec runs the driver for every plan entry that allows it and returns the
// normalised results. prep selects --prep for unattended entries too; entries
// that are prep-only always get --prep, everything else --dry.
func Exec(ctx context.Context, p Plan, driver, cdpURL string, prep bool) ([]DriverResult, error) {
	if driver == "" {
		return nil, errors.New("no driver configured (set \"driver\" in the config file)")
	}
	var out []DriverResult
	for _, e := range p.Entries {
		if e.Action != ActionDispatch && e.Action != ActionPrep {
			continue
		}
		target := e.URL
		if e.ApplyLink != "" {
			target = e.ApplyLink
		}
		mode := "--dry"
		if prep || e.Action == ActionPrep {
			mode = "--prep"
		}
		name, args := DriverCommand(driver, target, mode)
		cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		cmd := exec.CommandContext(cctx, name, args...)
		if cdpURL != "" {
			cmd.Env = append(cmd.Environ(), "CDP_URL="+cdpURL)
		}
		var so, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &so, &se
		err := cmd.Run()
		cancel()
		r := NormalizeDriverOutput(e.URL, so.Bytes())
		if err != nil && r.Status == "error" {
			r.Note = fmt.Sprintf("driver failed: %v: %s", err, clip(strings.TrimSpace(se.String()), 200))
		}
		out = append(out, r)
	}
	return out, nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
