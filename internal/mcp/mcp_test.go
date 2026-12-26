package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/shaoyanji/applypilot/internal/appflow"
)

type fakeT struct{ posts []map[string]any }

func (f *fakeT) Get(_ context.Context, path string) ([]byte, error) {
	if strings.HasPrefix(path, "/api/application-get") {
		return []byte(`{"id":"a","company":"Acme","stage":"prep","status":"s","nextAction":"n"}`), nil
	}
	return []byte(`[{"id":"a","company":"Acme","role":"Dev","stage":"prep","status":"s","nextAction":"n"},{"id":"b","stage":"applied"}]`), nil
}
func (f *fakeT) Post(_ context.Context, path string, p any) ([]byte, error) {
	m, _ := p.(map[string]any)
	m["_path"] = path
	f.posts = append(f.posts, m)
	return []byte(`{"ok":true}`), nil
}

// roundTrip feeds lines through Serve over in-memory pipes.
func roundTrip(t *testing.T, s *Server, lines ...string) []map[string]any {
	t.Helper()
	pr, pw := io.Pipe()
	var out strings.Builder
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), pr, &out) }()
	for _, l := range lines {
		if _, err := io.WriteString(pw, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("stdout line is not JSON: %q", sc.Text())
		}
		res = append(res, m)
	}
	return res
}

func TestInitializeAndToolsList(t *testing.T) {
	s := &Server{AF: appflow.New(&fakeT{}), Version: "t"}
	got := roundTrip(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"nope"}`,
	)
	if len(got) != 4 {
		t.Fatalf("want 4 replies (no reply to notification), got %d", len(got))
	}
	if got[0]["result"].(map[string]any)["serverInfo"].(map[string]any)["name"] != "applypilot" {
		t.Fatalf("initialize: %v", got[0])
	}
	tools := got[2]["result"].(map[string]any)["tools"].([]any)
	want := []string{"appflow_stats", "appflow_list", "appflow_get", "appflow_update", "appflow_upsert",
		"appflow_add_document", "appflow_emails", "ledger_post", "triage"}
	if len(tools) != len(want) {
		t.Fatalf("tools: %d", len(tools))
	}
	for i, w := range want {
		if tools[i].(map[string]any)["name"] != w {
			t.Fatalf("tool %d = %v want %s", i, tools[i], w)
		}
	}
	if got[3]["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("unknown method: %v", got[3])
	}
}

func TestToolCalls(t *testing.T) {
	ft := &fakeT{}
	var posted []string
	s := &Server{AF: appflow.New(ft), Now: func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
		Ledger: func(_ context.Context, subj, act, out string, _ []string) (any, error) {
			posted = append(posted, subj+"|"+act+"|"+out)
			return map[string]any{"sent": true}, nil
		}}
	got := roundTrip(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"appflow_stats"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"appflow_upsert","arguments":{"id":"x","fit":"4"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"appflow_upsert","arguments":{"id":"x","fit":9}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"ledger_post","arguments":{"subject":"s","action":"a"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"triage"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"bogus"}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"appflow_update","arguments":{"id":"a","stage":"applied"}}}`,
	)
	isErr := func(i int) bool { return got[i]["result"].(map[string]any)["isError"].(bool) }
	for i, wantErr := range []bool{false, false, true, false, false, true, false} {
		if isErr(i) != wantErr {
			t.Fatalf("call %d isError=%v: %v", i+1, isErr(i), got[i])
		}
	}
	if f := ft.posts[0]["fit"]; f != 4 {
		t.Fatalf("fit must be coerced to int 4, got %#v", f)
	}
	if len(posted) != 1 || posted[0] != "s|a|" {
		t.Fatalf("ledger: %v", posted)
	}
	last := ft.posts[len(ft.posts)-1]
	if last["_path"] != "/api/application-update" || last["status"] != "s" || last["nextAction"] != "n" {
		t.Fatalf("update must fill status/nextAction from current row: %v", last)
	}
}

func TestParseError(t *testing.T) {
	got := roundTrip(t, &Server{}, `{not json`)
	if len(got) != 1 || got[0]["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Fatalf("%v", got)
	}
}
