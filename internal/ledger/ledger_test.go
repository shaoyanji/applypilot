package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fakeSender struct {
	fail  bool
	calls [][]byte
}

func (f *fakeSender) Send(_ context.Context, p []byte) (string, error) {
	f.calls = append(f.calls, p)
	if f.fail {
		return "", errors.New("ssh down")
	}
	return `{"id":"1"}`, nil
}

func TestBuild(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("x", 3600))
	r, err := Build("subj", strings.Repeat("é", 800), "", "", []string{" a ", "", "b"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(r.ID) {
		t.Errorf("uuid %s", r.ID)
	}
	if r.TS != "2026-03-04T04:06:07Z" || r.Source != "hermes" || r.Kind != "turn" || r.Outcome != "done" {
		t.Errorf("%+v", r)
	}
	if n := len([]rune(r.Action)); n != 500 {
		t.Errorf("action %d chars", n)
	}
	if len(r.Claims) != 2 || r.Claims[0] != "a" {
		t.Errorf("claims %v", r.Claims)
	}
	var back map[string]any
	if err := json.Unmarshal(r.JSON(), &back); err != nil {
		t.Fatal(err)
	}
	r2, _ := Build("s", "a", "blocked", "", nil, now)
	if strings.Contains(string(r2.JSON()), "claims") {
		t.Error("empty claims should be omitted")
	}
	if _, err := Build("s", "a", "weird", "", nil, now); err == nil {
		t.Error("bad outcome accepted")
	}
	if _, err := Build("", "a", "", "", nil, now); err == nil {
		t.Error("empty subject accepted")
	}
	if NewUUID() == NewUUID() {
		t.Error("uuid not random")
	}
}

func TestPostQueuesOnFailureAndFlushReplays(t *testing.T) {
	q := filepath.Join(t.TempDir(), "sub", "q.jsonl")
	rec, _ := Build("s", "a", "done", "", nil, time.Now())
	fs := &fakeSender{fail: true}
	res, err := Post(context.Background(), fs, q, rec)
	if err != nil || !res.Queued || res.Sent || res.Pending != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	rec2, _ := Build("s2", "a2", "done", "", nil, time.Now())
	if _, err := Post(context.Background(), fs, q, rec2); err != nil {
		t.Fatal(err)
	}

	// still failing: nothing lost
	fr, err := Flush(context.Background(), fs, q)
	if err != nil || fr.Sent != 0 || fr.Kept != 2 {
		t.Fatalf("%+v %v", fr, err)
	}
	// recovered
	fs.fail = false
	fr, err = Flush(context.Background(), fs, q)
	if err != nil || fr.Sent != 2 || fr.Kept != 0 {
		t.Fatalf("%+v %v", fr, err)
	}
	b, _ := os.ReadFile(q)
	if len(b) != 0 {
		t.Fatalf("queue not drained: %q", b)
	}
	// ok delivery does not queue
	res, _ = Post(context.Background(), fs, q, rec)
	if !res.Sent || res.Queued {
		t.Fatalf("%+v", res)
	}
	if fr, err := Flush(context.Background(), fs, filepath.Join(t.TempDir(), "none")); err != nil || fr.Sent != 0 {
		t.Fatal("missing queue should be a no-op")
	}
}

func TestPartialFlushKeepsFailures(t *testing.T) {
	q := filepath.Join(t.TempDir(), "q.jsonl")
	_ = Enqueue(q, []byte(`{"id":"a","n":1}`))
	_ = Enqueue(q, []byte(`{"id":"b","n":2}`))
	s := senderFunc(func(p []byte) (string, error) {
		if strings.Contains(string(p), `"n":1`) {
			return "", errors.New("no")
		}
		return `{"id":"x"}`, nil
	})
	fr, err := Flush(context.Background(), s, q)
	if err != nil || fr.Sent != 1 || fr.Kept != 1 {
		t.Fatalf("%+v %v", fr, err)
	}
	b, _ := os.ReadFile(q)
	if strings.TrimSpace(string(b)) != `{"id":"a","n":1}` {
		t.Fatalf("%q", b)
	}
}

type senderFunc func([]byte) (string, error)

func (f senderFunc) Send(_ context.Context, p []byte) (string, error) { return f(p) }

func TestRemoteScriptKeepsTokenOffCommandLine(t *testing.T) {
	a := SSH{Host: "root@delphi"}.RemoteScript()
	if !strings.Contains(a, "/run/secrets/agent-turns-token") || !strings.Contains(a, "127.0.0.1:8093/v1/events") || !strings.Contains(a, "--data-binary @-") {
		t.Fatal(a)
	}
	b := SSH{Host: "h", Token: "SECRET123"}.RemoteScript()
	if strings.Contains(b, "SECRET123") || !strings.Contains(b, "read -r T") {
		t.Fatal(b)
	}
}

func TestSSHSendWithFakeBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakessh")
	script := "#!/bin/sh\ncat > \"$FAKE_OUT\"\necho '{\"id\":\"ok\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "stdin")
	t.Setenv("FAKE_OUT", out)
	s := SSH{Host: "root@delphi", Command: bin}
	if _, err := s.Send(context.Background(), []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	if string(got) != `{"a":1}` {
		t.Fatalf("stdin %q", got)
	}
	s.Token = "tok"
	if _, err := s.Send(context.Background(), []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(out)
	if string(got) != "tok\n{\"a\":1}" {
		t.Fatalf("stdin %q", got)
	}
	// unconfirmed reply is an error
	bad := filepath.Join(dir, "badssh")
	_ = os.WriteFile(bad, []byte("#!/bin/sh\ncat >/dev/null\necho '{\"error\":\"nope\"}'\n"), 0o755)
	if _, err := (SSH{Host: "h", Command: bad}).Send(context.Background(), []byte("{}")); err == nil {
		t.Fatal("unconfirmed delivery must fail")
	}
}
