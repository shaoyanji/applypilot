// Package appflow is the client for delphi's application tracker API.
package appflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Transport is the subset of delphi.Client the API needs.
type Transport interface {
	Get(ctx context.Context, path string) ([]byte, error)
	Post(ctx context.Context, path string, payload any) ([]byte, error)
}

// Client wraps a Transport with typed calls.
type Client struct{ T Transport }

// New returns a Client.
func New(t Transport) *Client { return &Client{T: t} }

// Row is one application as delphi returns it. Unknown fields are preserved.
type Row map[string]any

// Str returns a string field ("" when absent). Numbers are formatted.
func (r Row) Str(k string) string {
	switch v := r[k].(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return fmt.Sprint(v)
	}
}

// Stage returns the stage, defaulting to "prep" like the old ingest script.
func (r Row) Stage() string {
	if s := strings.ToLower(strings.TrimSpace(r.Str("stage"))); s != "" {
		return s
	}
	return "prep"
}

// ParseRows accepts a bare list or an object wrapping one under a known key.
func ParseRows(data []byte) ([]Row, error) {
	var list []Row
	if err := json.Unmarshal(data, &list); err == nil {
		return list, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("unexpected response: %s", clip(string(data), 200))
	}
	for _, k := range []string{"applications", "rows", "items", "results"} {
		if raw, ok := obj[k]; ok {
			if err := json.Unmarshal(raw, &list); err == nil {
				return list, nil
			}
		}
	}
	return nil, errors.New("response holds no application list")
}

// Export fetches every application.
func (c *Client) Export(ctx context.Context) ([]Row, error) {
	b, err := c.T.Get(ctx, "/api/applications-export")
	if err != nil {
		return nil, err
	}
	return ParseRows(b)
}

// Get fetches one application. A wrapped {"application": {...}} is unwrapped.
func (c *Client) Get(ctx context.Context, id string) (Row, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("id is required")
	}
	b, err := c.T.Get(ctx, "/api/application-get?id="+url.QueryEscape(id))
	if err != nil {
		return nil, err
	}
	var r Row
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var list []Row
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("unexpected response: %s", clip(string(b), 200))
		}
		switch len(list) {
		case 0:
			return nil, fmt.Errorf("application %q not found", id)
		case 1:
			r = list[0]
		default:
			return nil, fmt.Errorf("unexpected response: %d rows for id %q", len(list), id)
		}
	} else if err := json.Unmarshal(trimmed, &r); err != nil {
		return nil, fmt.Errorf("unexpected response: %s", clip(string(b), 200))
	}
	for _, k := range []string{"application", "row", "item"} {
		if inner, ok := r[k].(map[string]any); ok {
			return Row(inner), nil
		}
	}
	return r, nil
}

// Raw returns the response of a call as generic JSON, for pass-through output.
func raw(b []byte) any {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return string(b)
	}
	return v
}

// ParseFit validates a fit value. The API column is a smallint and rejects
// other types with SQLSTATE 22P02, so only integers 1..5 are accepted.
func ParseFit(v any) (int, error) {
	var n float64
	switch x := v.(type) {
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	case float64:
		n = x
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return 0, fmt.Errorf("fit %q is not a number", x)
		}
		n = f
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, fmt.Errorf("fit %q is not an integer 1-5", x)
		}
		n = f
	default:
		return 0, fmt.Errorf("fit %v is not an integer 1-5", v)
	}
	if n != math.Trunc(n) || n < 1 || n > 5 {
		return 0, fmt.Errorf("fit %v must be an integer 1-5", v)
	}
	return int(n), nil
}

// normalize copies fields, dropping nils, and coerces fit to an int.
func normalize(fields map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(fields))
	for k, v := range fields {
		if v == nil {
			continue
		}
		out[k] = v
	}
	if v, ok := out["fit"]; ok {
		n, err := ParseFit(v)
		if err != nil {
			return nil, err
		}
		out["fit"] = n
	}
	return out, nil
}

// Upsert creates or updates an application. id is required.
func (c *Client) Upsert(ctx context.Context, fields map[string]any) (any, error) {
	body, err := normalize(fields)
	if err != nil {
		return nil, err
	}
	if s, _ := body["id"].(string); strings.TrimSpace(s) == "" {
		return nil, errors.New("id is required")
	}
	b, err := c.T.Post(ctx, "/api/application-upsert", body)
	if err != nil {
		return nil, err
	}
	return raw(b), nil
}

// UpdateRequired lists the fields delphi's update endpoint insists on.
var UpdateRequired = []string{"id", "stage", "status", "nextAction"}

// Update changes an application. delphi needs id, stage, status and nextAction.
func (c *Client) Update(ctx context.Context, fields map[string]any) (any, error) {
	body, err := normalize(fields)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, k := range UpdateRequired {
		if s, _ := body[k].(string); strings.TrimSpace(s) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("update requires %s (missing: %s)", strings.Join(UpdateRequired, ", "), strings.Join(missing, ", "))
	}
	b, err := c.T.Post(ctx, "/api/application-update", body)
	if err != nil {
		return nil, err
	}
	return raw(b), nil
}

// UpdateFill is Update after copying any of the four required fields that are
// missing from the application's current row.
func (c *Client) UpdateFill(ctx context.Context, fields map[string]any) (any, error) {
	id, _ := fields["id"].(string)
	need := false
	for _, k := range UpdateRequired {
		if s, _ := fields[k].(string); strings.TrimSpace(s) == "" {
			need = true
		}
	}
	if need && id != "" {
		cur, err := c.Get(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("load current row: %w", err)
		}
		merged := make(map[string]any, len(fields)+4)
		for k, v := range fields {
			merged[k] = v
		}
		for _, k := range UpdateRequired[1:] {
			if s, _ := merged[k].(string); strings.TrimSpace(s) == "" && cur.Str(k) != "" {
				merged[k] = cur.Str(k)
			}
		}
		fields = merged
	}
	return c.Update(ctx, fields)
}

// AddDocument stores a document against an application. sha256 is computed.
func (c *Client) AddDocument(ctx context.Context, appID, kind, body, source string) (any, error) {
	if appID == "" || kind == "" || body == "" {
		return nil, errors.New("applicationId, kind and body are required")
	}
	if source == "" {
		source = "applypilot"
	}
	sum := sha256.Sum256([]byte(body))
	b, err := c.T.Post(ctx, "/api/application-document-upsert", map[string]any{
		"applicationId": appID, "kind": kind, "body": body, "source": source,
		"sha256": hex.EncodeToString(sum[:]),
	})
	if err != nil {
		return nil, err
	}
	return raw(b), nil
}

// PipelineSQL runs a read query through delphi's pipeline-sql endpoint.
func (c *Client) PipelineSQL(ctx context.Context, sql string) (any, error) {
	b, err := c.T.Post(ctx, "/api/pipeline-sql", map[string]any{"sql": sql})
	if err != nil {
		return nil, err
	}
	return raw(b), nil
}

// Emails searches the mailbox when q is set, else lists the latest lim.
func (c *Client) Emails(ctx context.Context, q string, lim int) (any, error) {
	var b []byte
	var err error
	if strings.TrimSpace(q) != "" {
		b, err = c.T.Get(ctx, "/api/emails-fuzzy?q="+url.QueryEscape(q))
	} else {
		if lim <= 0 {
			lim = 15
		}
		b, err = c.T.Get(ctx, fmt.Sprintf("/api/list-emails?lim=%d", lim))
	}
	if err != nil {
		return nil, err
	}
	return raw(b), nil
}

// Stats summarises an export.
type Stats struct {
	Total     int            `json:"total"`
	ByStage   map[string]int `json:"by_stage"`
	TopStatus map[string]int `json:"top_status"`
}

// ComputeStats counts rows by stage and by the first 60 chars of status.
func ComputeStats(rows []Row) Stats {
	s := Stats{Total: len(rows), ByStage: map[string]int{}, TopStatus: map[string]int{}}
	byStatus := map[string]int{}
	for _, r := range rows {
		st := r.Str("stage")
		if st == "" {
			st = "-"
		}
		s.ByStage[st]++
		status := clip(r.Str("status"), 60)
		if status == "" {
			status = "-"
		}
		byStatus[status]++
	}
	type kv struct {
		k string
		v int
	}
	var all []kv
	for k, v := range byStatus {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].v != all[j].v {
			return all[i].v > all[j].v
		}
		return all[i].k < all[j].k
	})
	for i, e := range all {
		if i >= 12 {
			break
		}
		s.TopStatus[e.k] = e.v
	}
	return s
}

// FilterOpts selects rows for List.
type FilterOpts struct {
	Stage, Status, Query string
	Limit                int
}

// List filters rows, newest updatedAt first.
func List(rows []Row, o FilterOpts) (matched int, out []Row) {
	stage, status, q := strings.ToLower(o.Stage), strings.ToLower(o.Status), strings.ToLower(o.Query)
	for _, r := range rows {
		if stage != "" && strings.ToLower(r.Str("stage")) != stage {
			continue
		}
		if status != "" && !strings.Contains(strings.ToLower(r.Str("status")), status) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(r.Str("company")+" "+r.Str("role")), q) {
			continue
		}
		out = append(out, Row{
			"id": r["id"], "company": r["company"], "role": r["role"], "stage": r["stage"],
			"fit": r["fit"], "nextAction": r["nextAction"], "updatedAt": r["updatedAt"],
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Str("updatedAt") > out[j].Str("updatedAt") })
	matched = len(out)
	if o.Limit <= 0 {
		o.Limit = 25
	}
	if len(out) > o.Limit {
		out = out[:o.Limit]
	}
	return matched, out
}

// StageRank orders stages by how far along an application is. The highest
// rank across duplicate rows decides whether a URL was already pursued.
var StageRank = map[string]int{
	"offer": 100, "applied": 100, "screening": 95, "interview": 95, "contacted": 95,
	"rejected": 90, "dead": 90, "duplicate": 80, "other": 70,
	"manual": 70, "parked": 70, "prep": 30, "scouted": 20, "lead": 10,
}

// AppliedSide reports whether a stage means the application was already sent
// or is closed out, i.e. it must never be retried or overwritten.
func AppliedSide(stage string) bool { return StageRank[strings.ToLower(stage)] >= 90 }

// Writable reports whether an automated ingest may change a row in this stage.
func Writable(stage string) bool {
	switch strings.ToLower(stage) {
	case "scouted", "prep", "lead":
		return true
	}
	return false
}

// NormURL canonicalises a URL for dedupe: no scheme, fragment, "www." or
// trailing slash, lowercase host.
func NormURL(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return strings.TrimRight(strings.ToLower(u), "/")
	}
	host := strings.TrimPrefix(strings.ToLower(p.Host), "www.")
	s := host + strings.TrimRight(p.EscapedPath(), "/")
	if p.RawQuery != "" {
		s += "?" + p.RawQuery
	}
	return s
}

// ByURL maps each normalised apply URL to its most-advanced row. The export can
// hold several rows for one URL (a discovered duplicate beside the canonical
// row); keeping the furthest stage means an already applied URL is never
// treated as a fresh scouted one. Ties keep the first row seen.
func ByURL(rows []Row) map[string]Row {
	out := map[string]Row{}
	for _, r := range rows {
		u := NormURL(r.Str("applyUrl"))
		if u == "" {
			continue
		}
		if cur, ok := out[u]; ok && StageRank[cur.Stage()] >= StageRank[r.Stage()] {
			continue
		}
		out[u] = r
	}
	return out
}

var (
	companyJunk = strings.NewReplacer("gmbh", " ", " ag", " ", "se & co", " ", "&", " and ")
	nonAlnum    = regexp.MustCompile(`[^a-z0-9]+`)
	roleJunk    = strings.NewReplacer("(m/w/d)", "", "(w/m/d)", "", "(f/m/d)", "", "(m/w/x)", "", "all genders", "")
	spaces      = regexp.MustCompile(`\s+`)
	umlauts     = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
)

// NormCompany canonicalises a company name for dedupe.
func NormCompany(s string) string {
	return strings.TrimSpace(nonAlnum.ReplaceAllString(companyJunk.Replace(strings.ToLower(s)), " "))
}

// NormRole canonicalises a role title for dedupe.
func NormRole(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(roleJunk.Replace(strings.ToLower(s)), " "))
}

// Slug builds a row id from company and title.
func Slug(s string) string {
	s = umlauts.Replace(strings.ToLower(s))
	s = strings.Trim(nonAlnum.ReplaceAllString(s, "-"), "-")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	return s
}

// Index is the dedupe set built from an export: URL, row id and company+role.
type Index struct {
	URLs  map[string]bool
	IDs   map[string]bool
	Pairs map[[2]string]bool
}

// NewIndex builds an Index from rows.
func NewIndex(rows []Row) *Index {
	ix := &Index{URLs: map[string]bool{}, IDs: map[string]bool{}, Pairs: map[[2]string]bool{}}
	for _, r := range rows {
		if u := NormURL(r.Str("applyUrl")); u != "" {
			ix.URLs[u] = true
		}
		if id := r.Str("id"); id != "" {
			ix.IDs[id] = true
		}
		if c := r.Str("company"); c != "" {
			ix.Pairs[[2]string{NormCompany(c), NormRole(r.Str("role"))}] = true
		}
	}
	return ix
}

// Has reports whether any of url, id or company+role is already known.
func (ix *Index) Has(applyURL, id, company, role string) bool {
	return ix.URLs[NormURL(applyURL)] || ix.IDs[id] || ix.Pairs[[2]string{NormCompany(company), NormRole(role)}]
}

// Add records a candidate so later candidates in the same run dedupe against it.
func (ix *Index) Add(applyURL, id, company, role string) {
	ix.URLs[NormURL(applyURL)] = true
	ix.IDs[id] = true
	ix.Pairs[[2]string{NormCompany(company), NormRole(role)}] = true
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
