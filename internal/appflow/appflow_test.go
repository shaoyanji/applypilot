package appflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type fake struct {
	gets  map[string]string
	posts []string
	body  []string
}

func (f *fake) Get(_ context.Context, p string) ([]byte, error) {
	if s, ok := f.gets[p]; ok {
		return []byte(s), nil
	}
	return nil, &testErr{p}
}
func (f *fake) Post(_ context.Context, p string, v any) ([]byte, error) {
	b, _ := json.Marshal(v)
	f.posts = append(f.posts, p)
	f.body = append(f.body, string(b))
	return []byte(`{"ok":true}`), nil
}

type testErr struct{ p string }

func (e *testErr) Error() string { return "no route " + e.p }

func TestParseFit(t *testing.T) {
	for _, ok := range []any{1, 5, 3.0, "4", json.Number("2")} {
		if _, err := ParseFit(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range []any{0, 6, 2.5, "high", "", nil, true, -1} {
		if _, err := ParseFit(bad); err == nil {
			t.Errorf("%v should be rejected", bad)
		}
	}
}

func TestUpsertCoercesFitToInt(t *testing.T) {
	f := &fake{}
	c := New(f)
	if _, err := c.Upsert(context.Background(), map[string]any{"id": "x", "fit": "4", "origin": "loopcv", "skip": nil}); err != nil {
		t.Fatal(err)
	}
	if f.posts[0] != "/api/application-upsert" || !strings.Contains(f.body[0], `"fit":4`) || strings.Contains(f.body[0], "skip") {
		t.Fatalf("%v %v", f.posts, f.body)
	}
	if _, err := c.Upsert(context.Background(), map[string]any{"id": "x", "fit": "abc"}); err == nil {
		t.Fatal("bad fit must fail before any request")
	}
	if len(f.posts) != 1 {
		t.Fatal("bad fit reached the API")
	}
}

func TestUpdateRequiresFour(t *testing.T) {
	f := &fake{}
	c := New(f)
	_, err := c.Update(context.Background(), map[string]any{"id": "a", "stage": "applied"})
	if err == nil || !strings.Contains(err.Error(), "status") || !strings.Contains(err.Error(), "nextAction") {
		t.Fatalf("got %v", err)
	}
	if len(f.posts) != 0 {
		t.Fatal("should not post")
	}
	if _, err := c.Update(context.Background(), map[string]any{"id": "a", "stage": "applied", "status": "s", "nextAction": "n"}); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateFill(t *testing.T) {
	f := &fake{gets: map[string]string{
		"/api/application-get?id=a": `{"application":{"id":"a","stage":"prep","status":"old","nextAction":"na"}}`,
	}}
	c := New(f)
	if _, err := c.UpdateFill(context.Background(), map[string]any{"id": "a", "status": "new"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.body[0], `"stage":"prep"`) || !strings.Contains(f.body[0], `"status":"new"`) || !strings.Contains(f.body[0], `"nextAction":"na"`) {
		t.Fatal(f.body[0])
	}
}

func TestExportShapesAndStats(t *testing.T) {
	for _, in := range []string{
		`[{"id":"a","stage":"applied"}]`,
		`{"applications":[{"id":"a","stage":"applied"}]}`,
		`{"rows":[{"id":"a","stage":"applied"}]}`,
	} {
		rows, err := ParseRows([]byte(in))
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: %v", in, err)
		}
	}
	if _, err := ParseRows([]byte(`{"x":1}`)); err == nil {
		t.Fatal("expected error")
	}
	st := ComputeStats([]Row{{"stage": "applied", "status": "x"}, {"stage": "applied", "status": "x"}, {"stage": "scouted"}})
	if st.Total != 3 || st.ByStage["applied"] != 2 || st.TopStatus["x"] != 2 {
		t.Fatalf("%+v", st)
	}
}

func TestDocumentAndEmails(t *testing.T) {
	f := &fake{gets: map[string]string{
		"/api/emails-fuzzy?q=a+b": `[]`, "/api/list-emails?lim=15": `[]`,
	}}
	c := New(f)
	if _, err := c.AddDocument(context.Background(), "a", "jd", "hello", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.body[0], "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824") {
		t.Fatal(f.body[0])
	}
	if _, err := c.Emails(context.Background(), "a b", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Emails(context.Background(), "", 0); err != nil {
		t.Fatal(err)
	}
}

// Duplicate rows for one URL: the most advanced stage must win, regardless of order.
func TestByURLDedupeAcrossDuplicateRows(t *testing.T) {
	rows := []Row{
		{"id": "dup", "stage": "scouted", "applyUrl": "https://www.Example.com/jobs/1/"},
		{"id": "canon", "stage": "applied", "applyUrl": "https://example.com/jobs/1"},
		{"id": "late", "stage": "lead", "applyUrl": "http://example.com/jobs/1#frag"},
		{"id": "other", "stage": "prep", "applyUrl": "https://example.com/jobs/2"},
		{"id": "nourl", "stage": "applied"},
	}
	m := ByURL(rows)
	if len(m) != 2 {
		t.Fatalf("%d urls", len(m))
	}
	if m[NormURL("https://example.com/jobs/1")].Str("id") != "canon" {
		t.Fatal("most advanced row must win")
	}
	if !AppliedSide(m[NormURL("https://example.com/jobs/1")].Stage()) {
		t.Fatal("applied side")
	}
	if AppliedSide("scouted") || !Writable("lead") || Writable("interview") || Writable("applied") {
		t.Fatal("stage helpers")
	}
	// reversed order gives the same winner
	rev := []Row{rows[2], rows[1], rows[0]}
	if ByURL(rev)[NormURL("https://example.com/jobs/1")].Str("id") != "canon" {
		t.Fatal("order dependent")
	}
}

func TestIndexDedupe(t *testing.T) {
	ix := NewIndex([]Row{{"id": "r1", "company": "ACME GmbH", "role": "SRE (m/w/d)", "applyUrl": "https://acme.com/j/1"}})
	if !ix.Has("https://www.acme.com/j/1/", "zzz", "x", "y") {
		t.Error("url")
	}
	if !ix.Has("", "r1", "", "") {
		t.Error("id")
	}
	if !ix.Has("https://other", "n", "Acme", "sre") {
		t.Error("company+role")
	}
	if ix.Has("https://other", "n", "Acme", "dev") {
		t.Error("false positive")
	}
	ix.Add("https://n/1", "nid", "N", "R")
	if !ix.Has("https://n/1", "", "", "") {
		t.Error("add")
	}
}

func TestListFilterAndSlug(t *testing.T) {
	rows := []Row{
		{"id": "1", "stage": "applied", "company": "A", "role": "x", "updatedAt": "2026-01-01"},
		{"id": "2", "stage": "applied", "company": "B", "role": "y", "updatedAt": "2026-02-01"},
		{"id": "3", "stage": "prep", "company": "C", "role": "z"},
	}
	m, out := List(rows, FilterOpts{Stage: "applied", Limit: 1})
	if m != 2 || len(out) != 1 || out[0].Str("id") != "2" {
		t.Fatalf("%d %v", m, out)
	}
	if Slug("Müller & Söhne – Ingenieur") != "mueller-soehne-ingenieur" {
		t.Fatal(Slug("Müller & Söhne – Ingenieur"))
	}
}

func TestGetShapes(t *testing.T) {
	path := "/api/application-get?id=a"
	cases := []struct {
		name, body, wantErr, wantRole string
	}{
		{"array", `[{"id":"a","role":"SRE"}]`, "", "SRE"},
		{"empty array", `[]`, "not found", ""},
		{"object", `{"id":"a","role":"SRE"}`, "", "SRE"},
		{"wrapped object", `{"application":{"id":"a","role":"SRE"}}`, "", "SRE"},
		{"wrapped array element", `[{"row":{"id":"a","role":"SRE"}}]`, "", "SRE"},
		{"garbage", `nope`, "unexpected response", ""},
	}
	for _, c := range cases {
		row, err := New(&fake{gets: map[string]string{path: c.body}}).Get(context.Background(), "a")
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: err = %v, want %q", c.name, err, c.wantErr)
			}
			continue
		}
		if err != nil || row.Str("role") != c.wantRole {
			t.Errorf("%s: row=%v err=%v", c.name, row, err)
		}
	}
}
