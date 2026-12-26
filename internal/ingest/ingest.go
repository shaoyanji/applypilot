// Package ingest folds ATS driver result JSONL files into appflow rows. It only
// ever writes to rows still in a pre-application stage.
package ingest

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

// Result is one JSONL line from an ATS driver.
type Result map[string]any

func (r Result) str(k string) string {
	if v, ok := r[k].(string); ok {
		return v
	}
	return ""
}

func (r Result) truthy(k string) bool {
	switch v := r[k].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	}
	return false
}

// URL is the normalised apply URL of the result.
func (r Result) URL() string { return appflow.NormURL(r.str("url")) }

// ParseFiles reads result files. When several files report the same URL the
// one with the newest modification time wins; within a file, later lines win.
func ParseFiles(paths []string) (map[string]Result, error) {
	type pf struct {
		path string
		mod  time.Time
	}
	var files []pf
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		files = append(files, pf{p, fi.ModTime()})
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	out := map[string]Result{}
	for _, f := range files {
		fh, err := os.Open(f.path)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var r Result
			if json.Unmarshal([]byte(line), &r) != nil {
				continue
			}
			if u := r.URL(); u != "" {
				out[u] = r
			}
		}
		err = sc.Err()
		fh.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Verdict kinds.
const (
	Applied    = "applied"
	Blocked    = "blocked"
	Unverified = "unverified"
	None       = "none" // nothing to record (dry run, prepared, unknown status)
)

// Verdict is the decision for one result.
type Verdict struct {
	Kind       string
	Stage      string
	Status     string
	NextAction string
}

var thanksRE = regexp.MustCompile(`(?i)thank you for (applying|your application|submitting)|thanks for applying|application (has been |was )?(received|submitted|sent)|vielen dank f(ü|ue)r ihre bewerbung|bewerbung (ist )?(eingegangen|erfolgreich)|confirmation`)

// ThankYou reports whether text carries a confirmation phrase.
func ThankYou(s string) bool { return thanksRE.MatchString(s) }

func host(u string) string {
	if i := strings.IndexAny(u, "/?"); i >= 0 {
		return u[:i]
	}
	return u
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// Decide turns a driver result into a verdict for a row currently in stage.
// applied requires explicit confirmation: a done status with submitClicked, a
// status of applied, or a thank-you phrase in the note. A bare "done" is only
// unverified.
func Decide(res Result, stage, rawURL string, now time.Time) Verdict {
	day := now.UTC().Format("2006-01-02")
	followUp := now.UTC().AddDate(0, 0, 7).Format("2006-01-02")
	ch := host(appflow.NormURL(rawURL))
	st := strings.ToLower(res.str("status"))
	note := res.str("note")
	blocker := res.str("blocker")
	human := func(why string) string { return "Human session: open " + rawURL + ", " + why }

	switch {
	case (st == "done" && res.truthy("submitClicked")) || st == "applied" || (st == "done" && ThankYou(note)):
		via := res.str("ats")
		if via == "" {
			via = res.str("engine")
		}
		if via == "" {
			via = ch
		}
		return Verdict{Kind: Applied, Stage: "applied",
			Status:     fmt.Sprintf("Applied %s via ATS driver (%s); submit confirmed", day, via),
			NextAction: "Follow up " + followUp + " if no reply"}
	case st == "unverified" || st == "done":
		return Verdict{Kind: Unverified, Stage: stage,
			Status:     fmt.Sprintf("ATS form filled %s (%s), no confirmation signal; not counted as applied", day, ch),
			NextAction: human("confirm whether the application registered")}
	case st == "blocked" || st == "captcha" || st == "failed":
		kind := blocker
		if kind == "" {
			kind = st
		}
		if kind == "no-form" {
			return Verdict{Kind: Blocked, Stage: stage,
				Status:     fmt.Sprintf("Blocked %s: no application form reachable on %s (listing page only)", day, ch),
				NextAction: human("find the real apply path")}
		}
		return Verdict{Kind: Blocked, Stage: stage,
			Status:     fmt.Sprintf("Blocked %s: %s on %s (%s)", day, kind, ch, clip(note, 80)),
			NextAction: human("clear the " + kind + " check and submit the prepared packet")}
	}
	return Verdict{Kind: None}
}

// Summary counts outcomes.
type Summary struct {
	Applied    int `json:"applied"`
	Blocked    int `json:"blocked"`
	Unverified int `json:"unverified"`
	Skipped    int `json:"skipped"`
	Unchanged  int `json:"unchanged"`
	Errors     int `json:"errors"`
	// SkipReasons breaks Skipped down: unknown_url, stage_guard.
	SkipReasons map[string]int `json:"skip_reasons,omitempty"`
}

// String is the one-line delta summary.
func (s Summary) String() string {
	out := fmt.Sprintf("applied=%d blocked=%d unverified=%d skipped=%d unchanged=%d", s.Applied, s.Blocked, s.Unverified, s.Skipped, s.Unchanged)
	if s.Errors > 0 {
		out += fmt.Sprintf(" errors=%d", s.Errors)
	}
	return out
}

// Updater writes one row update.
type Updater interface {
	Update(ctx context.Context, fields map[string]any) (any, error)
}

// Seen is the persisted map of url -> hash of the last ingested result.
type Seen map[string]string

// Hash fingerprints a result.
func Hash(r Result) string {
	b, _ := json.Marshal(r) // map keys marshal sorted
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// Options controls Run.
type Options struct {
	DryRun bool
	Now    time.Time
	// Log receives one line per decision; may be nil.
	Log func(format string, args ...any)
}

// Run applies results to rows. rows is the live export. seen is read and
// updated in place (callers persist it unless DryRun).
func Run(ctx context.Context, rows []appflow.Row, results map[string]Result, seen Seen, up Updater, o Options) Summary {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	sum := Summary{SkipReasons: map[string]int{}}
	skip := func(why string) { sum.Skipped++; sum.SkipReasons[why]++ }
	byURL := appflow.ByURL(rows)

	urls := make([]string, 0, len(results))
	for u := range results {
		urls = append(urls, u)
	}
	sort.Strings(urls)
	for _, u := range urls {
		res := results[u]
		row, ok := byURL[u]
		if !ok {
			skip("unknown_url")
			continue
		}
		stage := row.Stage()
		if !appflow.Writable(stage) {
			skip("stage_guard")
			logf("skip %s: stage %q is not writable", row.Str("id"), stage)
			continue
		}
		h := Hash(res)
		if seen != nil && seen[u] == h {
			sum.Unchanged++
			continue
		}
		v := Decide(res, stage, res.str("url"), o.Now)
		if v.Kind == None {
			sum.Unchanged++
			continue
		}
		if row.Str("status") == v.Status && stage == v.Stage {
			sum.Unchanged++
			continue
		}
		logf("%s %s -> stage=%s", v.Kind, row.Str("id"), v.Stage)
		if !o.DryRun {
			_, err := up.Update(ctx, map[string]any{
				"id": row.Str("id"), "stage": v.Stage, "status": v.Status, "nextAction": v.NextAction,
			})
			if err != nil {
				sum.Errors++
				logf("update %s failed: %v", row.Str("id"), err)
				continue
			}
			if seen != nil {
				seen[u] = h
			}
		}
		switch v.Kind {
		case Applied:
			sum.Applied++
		case Blocked:
			sum.Blocked++
		case Unverified:
			sum.Unverified++
		}
	}
	return sum
}
