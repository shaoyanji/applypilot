// Package ledger posts finished-turn records to the agent-turns store on delphi
// over SSH, and queues them locally when delivery fails. Nothing is dropped.
package ledger

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Limits enforced by delphi's shim.
const (
	MaxAction  = 500
	MaxSubject = 200
)

// Outcomes accepted by the store.
var Outcomes = []string{"done", "in_progress", "blocked", "failed"}

// Record is one ledger event.
type Record struct {
	ID      string   `json:"id"`
	TS      string   `json:"ts"`
	Source  string   `json:"source"`
	Subject string   `json:"subject"`
	Kind    string   `json:"kind"`
	Action  string   `json:"action"`
	Outcome string   `json:"outcome"`
	Claims  []string `json:"claims,omitempty"`
}

// NewUUID returns a random RFC 4122 version 4 UUID.
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// clamp truncates s to at most n characters (not bytes).
func clamp(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// Build creates a record. outcome "" means done. claims may be nil.
func Build(subject, action, outcome, kind string, claims []string, now time.Time) (Record, error) {
	if strings.TrimSpace(subject) == "" {
		return Record{}, errors.New("subject is required")
	}
	if strings.TrimSpace(action) == "" {
		return Record{}, errors.New("action is required")
	}
	if outcome == "" {
		outcome = "done"
	}
	ok := false
	for _, o := range Outcomes {
		ok = ok || o == outcome
	}
	if !ok {
		return Record{}, fmt.Errorf("outcome %q must be one of %s", outcome, strings.Join(Outcomes, "|"))
	}
	if kind == "" {
		kind = "turn"
	}
	var cl []string
	for _, c := range claims {
		if c = strings.TrimSpace(c); c != "" {
			cl = append(cl, c)
		}
	}
	return Record{
		ID: NewUUID(), TS: now.UTC().Format(time.RFC3339), Source: "hermes",
		Subject: clamp(subject, MaxSubject), Kind: kind,
		// delphi's shim rejects an action over 500 characters, so clamp here
		// rather than queueing a record that can never be delivered.
		Action: clamp(action, MaxAction), Outcome: outcome, Claims: cl,
	}, nil
}

// JSON encodes the record on one line.
func (r Record) JSON() []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(r)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// Sender delivers one JSON record and returns the server's reply.
type Sender interface {
	Send(ctx context.Context, payload []byte) (string, error)
}

// SSH sends records via `ssh <Host>` and curl on the remote side.
type SSH struct {
	Host string
	// Token, when set, is passed on stdin instead of read from the remote
	// secrets file. It never appears in the command line.
	Token string
	// Command is the ssh binary; "" means "ssh".
	Command string
}

const remoteCurl = `curl -sS -H "Authorization: Bearer $T" -H 'Content-Type: application/json' --data-binary @- http://127.0.0.1:8093/v1/events`

// RemoteScript returns the command run on the ledger host.
func (s SSH) RemoteScript() string {
	if s.Token != "" {
		return `IFS= read -r T; ` + remoteCurl
	}
	return `T=$(cat /run/secrets/agent-turns-token); ` + remoteCurl
}

// Send implements Sender.
func (s SSH) Send(ctx context.Context, payload []byte) (string, error) {
	cmdName := s.Command
	if cmdName == "" {
		cmdName = "ssh"
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdName, "-o", "BatchMode=yes", "-o", "ConnectTimeout=20", s.Host, s.RemoteScript())
	var in bytes.Buffer
	if s.Token != "" {
		in.WriteString(s.Token + "\n")
	}
	in.Write(payload)
	cmd.Stdin = &in
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	reply := strings.TrimSpace(out.String())
	if err != nil {
		return reply, fmt.Errorf("ssh %s: %w: %s", s.Host, err, redact(strings.TrimSpace(errb.String()), s.Token))
	}
	if !Delivered(reply) {
		return reply, fmt.Errorf("delivery not confirmed: %s", redact(clamp(reply, 200), s.Token))
	}
	return reply, nil
}

func redact(s, secret string) string {
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "***")
	}
	return s
}

// Delivered reports whether a shim reply confirms storage.
func Delivered(reply string) bool {
	return strings.Contains(reply, `"id"`) || strings.Contains(reply, `"client_uuid"`)
}

var queueMu sync.Mutex

// Enqueue appends a record line to the queue file, creating directories.
func Enqueue(path string, line []byte) error {
	queueMu.Lock()
	defer queueMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(bytes.TrimRight(line, "\n"), '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// PostResult says what happened to a record.
type PostResult struct {
	Record  Record `json:"record"`
	Sent    bool   `json:"sent"`
	Queued  bool   `json:"queued"`
	Queue   string `json:"queue,omitempty"`
	Reply   string `json:"reply,omitempty"`
	Error   string `json:"error,omitempty"`
	Pending int    `json:"pending,omitempty"`
}

// Post delivers rec, queueing it on any failure. It returns an error only when
// the record could be neither sent nor queued.
func Post(ctx context.Context, s Sender, queue string, rec Record) (PostResult, error) {
	res := PostResult{Record: rec}
	line := rec.JSON()
	reply, err := s.Send(ctx, line)
	if err == nil {
		res.Sent, res.Reply = true, clamp(reply, 300)
		return res, nil
	}
	res.Error = err.Error()
	if qerr := Enqueue(queue, line); qerr != nil {
		return res, fmt.Errorf("send failed (%v) and queueing failed: %w", err, qerr)
	}
	res.Queued, res.Queue = true, queue
	res.Pending = countLines(queue)
	return res, nil
}

func countLines(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) != "" {
			n++
		}
	}
	return n
}

// FlushResult summarises a queue replay.
type FlushResult struct {
	Sent  int    `json:"sent"`
	Kept  int    `json:"kept"`
	Error string `json:"last_error,omitempty"`
}

// Flush replays the queue. Delivered lines are removed; failures stay queued.
// Records appended while flushing are preserved.
func Flush(ctx context.Context, s Sender, queue string) (FlushResult, error) {
	var res FlushResult
	queueMu.Lock()
	data, err := os.ReadFile(queue)
	queueMu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	total := len(data)
	var keep [][]byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if ctx.Err() != nil {
			keep = append(keep, line)
			res.Kept++
			continue
		}
		if _, err := s.Send(ctx, line); err != nil {
			keep = append(keep, line)
			res.Kept++
			res.Error = err.Error()
			continue
		}
		res.Sent++
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	// Anything appended since the read must survive the rewrite.
	cur, err := os.ReadFile(queue)
	if err != nil {
		return res, err
	}
	var tail []byte
	if len(cur) > total {
		tail = cur[total:]
	}
	var out bytes.Buffer
	for _, l := range keep {
		out.Write(l)
		out.WriteByte('\n')
	}
	out.Write(tail)
	tmp := queue + ".tmp"
	if err := os.WriteFile(tmp, out.Bytes(), 0o600); err != nil {
		return res, err
	}
	return res, os.Rename(tmp, queue)
}

// QueuePath picks the queue file: explicit flag, else <stateDir>/ledger-queue.jsonl.
func QueuePath(flag, stateDir string) string {
	if flag != "" {
		return flag
	}
	return filepath.Join(stateDir, "ledger-queue.jsonl")
}
