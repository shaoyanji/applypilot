// Package mcp is a stdio MCP server: newline-delimited JSON-RPC 2.0. Stdout
// carries protocol messages only; diagnostics go to the optional log writer.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
	"github.com/shaoyanji/applypilot/internal/triage"
)

// ProtocolVersion is the MCP revision this server reports.
const ProtocolVersion = "2024-11-05"

// LedgerPoster delivers one ledger record and returns a JSON-able result.
type LedgerPoster func(ctx context.Context, subject, action, outcome string, claims []string) (any, error)

// Server holds the tool dependencies.
type Server struct {
	AF      *appflow.Client
	Ledger  LedgerPoster
	Version string
	// Log receives diagnostics (never stdout); may be nil.
	Log io.Writer
	Now func() time.Time
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError"`
}

func text(s string, isErr bool) toolResult {
	return toolResult{Content: []content{{Type: "text", Text: s}}, IsError: isErr}
}

func (s *Server) logf(format string, a ...any) {
	if s.Log != nil {
		fmt.Fprintf(s.Log, format+"\n", a...)
	}
}

// Serve reads requests from r and writes responses to w until EOF or ctx ends.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if resp := s.handleLine(ctx, bytes.TrimSpace(line)); resp != nil {
				b, merr := json.Marshal(resp)
				if merr != nil {
					return merr
				}
				if _, werr := w.Write(append(b, '\n')); werr != nil {
					return werr
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (s *Server) handleLine(ctx context.Context, line []byte) *response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return &response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}
	}
	isNote := len(req.ID) == 0
	if isNote {
		// Notifications (initialized, cancelled, ...) get no reply.
		return nil
	}
	res, rerr := s.dispatch(ctx, req)
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	if rerr != nil {
		resp.Error = rerr
	} else {
		resp.Result = res
	}
	return resp
}

func (s *Server) dispatch(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		v := s.Version
		if v == "" {
			v = "dev"
		}
		return map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "applypilot", "version": v},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": Tools()}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, &rpcError{-32602, "tools/call needs params.name"}
		}
		if p.Arguments == nil {
			p.Arguments = map[string]any{}
		}
		return s.call(ctx, p.Name, p.Arguments), nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

func (s *Server) call(ctx context.Context, name string, args map[string]any) toolResult {
	out, err := s.run(ctx, name, args)
	if err != nil {
		s.logf("tool %s: %v", name, err)
		return text(err.Error(), true)
	}
	b, merr := json.MarshalIndent(out, "", "  ")
	if merr != nil {
		return text(merr.Error(), true)
	}
	return text(string(b), false)
}

func argStr(a map[string]any, k string) string {
	switch v := a[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func argInt(a map[string]any, k string, def int) int {
	switch v := a[k].(type) {
	case float64:
		return int(v)
	case string:
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
	}
	return def
}

// passthrough copies the named string/number fields; fit is left raw so the
// appflow client coerces and validates it.
func passthrough(a map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		v, ok := a[k]
		if !ok || v == nil {
			continue
		}
		if s, isStr := v.(string); isStr && s == "" && k != "notes" {
			continue
		}
		out[k] = v
	}
	return out
}

func (s *Server) run(ctx context.Context, name string, a map[string]any) (any, error) {
	if s.AF == nil && strings.HasPrefix(name, "appflow_") || s.AF == nil && name == "triage" {
		return nil, errors.New("appflow client not configured")
	}
	switch name {
	case "appflow_stats":
		rows, err := s.AF.Export(ctx)
		if err != nil {
			return nil, err
		}
		return appflow.ComputeStats(rows), nil
	case "appflow_list":
		rows, err := s.AF.Export(ctx)
		if err != nil {
			return nil, err
		}
		matched, out := appflow.List(rows, appflow.FilterOpts{
			Stage: argStr(a, "stage"), Status: argStr(a, "status"), Query: argStr(a, "query"),
			Limit: argInt(a, "limit", 25),
		})
		return map[string]any{"matched": matched, "returned": len(out), "rows": out}, nil
	case "appflow_get":
		id := argStr(a, "id")
		if id == "" {
			return nil, errors.New("id is required")
		}
		return s.AF.Get(ctx, id)
	case "appflow_update":
		f := passthrough(a, "id", "stage", "status", "fit", "nextAction", "notes", "applyUrl", "origin")
		return s.AF.UpdateFill(ctx, f)
	case "appflow_upsert":
		f := passthrough(a, "id", "company", "role", "stage", "status", "fit", "nextAction", "notes",
			"applyUrl", "category", "language", "origin")
		return s.AF.Upsert(ctx, f)
	case "appflow_add_document":
		return s.AF.AddDocument(ctx, argStr(a, "applicationId"), argStr(a, "kind"), argStr(a, "body"), argStr(a, "source"))
	case "appflow_emails":
		return s.AF.Emails(ctx, argStr(a, "q"), argInt(a, "lim", 15))
	case "ledger_post":
		if s.Ledger == nil {
			return nil, errors.New("ledger not configured")
		}
		var claims []string
		if arr, ok := a["claims"].([]any); ok {
			for _, c := range arr {
				claims = append(claims, fmt.Sprint(c))
			}
		}
		return s.Ledger(ctx, argStr(a, "subject"), argStr(a, "action"), argStr(a, "outcome"), claims)
	case "triage":
		rows, err := s.AF.Export(ctx)
		if err != nil {
			return nil, err
		}
		o := triage.Options{DueDays: argInt(a, "due_days", 7), Stage: argStr(a, "stage")}
		if s.Now != nil {
			o.Today = s.Now()
		}
		if d := argStr(a, "due"); d != "" {
			t, ok := triage.ParseDate(d)
			if !ok {
				return nil, fmt.Errorf("due %q is not YYYY-MM-DD", d)
			}
			o.DueBy = &t
		}
		return triage.Compute(rows, o), nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

// Tool describes one tool for tools/list.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func obj(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

// Tools returns the tool catalogue.
func Tools() []Tool {
	appFields := map[string]any{
		"id": str("application id"), "stage": str("pipeline stage"), "status": str("free-text status"),
		"fit":        map[string]any{"type": "integer", "minimum": 1, "maximum": 5, "description": "fit score 1-5"},
		"nextAction": str("next action"), "notes": str("notes"), "applyUrl": str("apply URL"), "origin": str("origin"),
	}
	upsert := map[string]any{"company": str("company"), "role": str("role"), "category": str("category"), "language": str("language")}
	for k, v := range appFields {
		upsert[k] = v
	}
	return []Tool{
		{"appflow_stats", "Stage counts and top statuses from the appflow export.", obj(nil, map[string]any{})},
		{"appflow_list", "List applications, newest first, filtered by stage, status or company/role text.", obj(nil, map[string]any{
			"stage": str("stage filter"), "status": str("substring of status"), "query": str("substring of company or role"),
			"limit": integer("max rows, default 25")})},
		{"appflow_get", "Fetch one application by id.", obj([]string{"id"}, map[string]any{"id": str("application id")})},
		{"appflow_update", "Update an application. delphi needs id, stage, status and nextAction; missing ones are filled from the current row.", obj([]string{"id"}, appFields)},
		{"appflow_upsert", "Create or update an application by id.", obj([]string{"id"}, upsert)},
		{"appflow_add_document", "Attach a document (e.g. a job description) to an application.", obj([]string{"applicationId", "kind", "body"}, map[string]any{
			"applicationId": str("application id"), "kind": str("document kind, e.g. jd"), "body": str("document text"), "source": str("source label")})},
		{"appflow_emails", "Search the mailbox (q) or list the latest emails (lim).", obj(nil, map[string]any{
			"q": str("fuzzy query"), "lim": integer("rows when no query, default 15")})},
		{"ledger_post", "Post a turn record to the agent ledger; failures are queued, never dropped.", obj([]string{"subject", "action"}, map[string]any{
			"subject": str("subject"), "action": str("what was done, max 500 chars"),
			"outcome": map[string]any{"type": "string", "enum": []string{"done", "in_progress", "blocked", "failed"}},
			"claims":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}}})},
		{"triage", "Stage counts, follow-ups due, blocked rows and overdue deadlines.", obj(nil, map[string]any{
			"due_days": integer("follow-up window in days, default 7"), "due": str("YYYY-MM-DD cut-off, overrides due_days"),
			"stage": str("restrict to one stage")})},
	}
}
