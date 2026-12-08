package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orkono/cestafet/internal/core"
	"github.com/orkono/cestafet/internal/identity"
	"github.com/orkono/cestafet/internal/store"
)

func deliveriesApp(t *testing.T) (*core.App, []int64) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for i, id := range []string{"coord", "sess-1"} {
		if _, err := st.Register(store.Session{ID: id, ClaudePID: 100 + i, Profile: "prof-" + id,
			Project: "proj-a", Cwd: "/w/" + id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.MakeCoordinator("coord"); err != nil {
		t.Fatal(err)
	}
	w, _ := st.Get("sess-1")
	var ids []int64
	for _, body := range []string{"first", "second"} {
		id, _, err := st.Send(store.NewNotice{From: w, Origin: store.OriginAgent, Body: body, To: []string{"coord"}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return &core.App{Store: st, ProjectsPath: filepath.Join(dir, "projects.toml"),
		LookupRepo: func(string) identity.Repo { return identity.Repo{} }}, ids
}

func TestDeliveriesJSON(t *testing.T) {
	app, ids := deliveriesApp(t)
	for _, args := range [][]string{
		{"--session", "coord", "--json"},
		{"--coordinator", "proj-a", "--json"},
	} {
		var out bytes.Buffer
		if err := deliveries(app, args, &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var got deliveriesOut
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("%v: bad JSON %q: %v", args, out.String(), err)
		}
		if got.Session != "coord" || got.Project != "proj-a" || len(got.Deliveries) != 2 || got.NextAfter != ids[1] {
			t.Fatalf("%v: %+v", args, got)
		}
		d := got.Deliveries[0]
		if d.ID != ids[0] || d.Body != "first" || d.FromSession != "sess-1" || d.FromProfile != "prof-sess-1" ||
			d.FromRole != store.RoleMember || d.Origin != store.OriginAgent || d.Kind != store.KindInfo || d.CreatedAt == "" {
			t.Fatalf("%v: first = %+v", args, d)
		}
	}

	var out bytes.Buffer
	if err := deliveries(app, []string{"--session", "coord", "--after", itoa(ids[0]), "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var got deliveriesOut
	_ = json.Unmarshal(out.Bytes(), &got)
	if len(got.Deliveries) != 1 || got.Deliveries[0].Body != "second" || got.NextAfter != ids[1] {
		t.Fatalf("after cursor: %+v", got)
	}
	// An empty page keeps the cursor where it was.
	out.Reset()
	if err := deliveries(app, []string{"--session", "coord", "--after", itoa(ids[1]), "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	got = deliveriesOut{}
	_ = json.Unmarshal(out.Bytes(), &got)
	if got.Deliveries == nil || len(got.Deliveries) != 0 || got.NextAfter != ids[1] {
		t.Fatalf("empty page: %s", out.String())
	}
	// Nothing was marked delivered.
	if pending, _ := app.Store.TakePending("coord"); len(pending) != 2 {
		t.Fatalf("pending after reads = %d, want 2", len(pending))
	}
}

func TestDeliveriesErrors(t *testing.T) {
	app, _ := deliveriesApp(t)
	cases := map[string][]string{
		"unknown session":  {"--session", "nobody"},
		"no coordinator":   {"--coordinator", "proj-b"},
		"session or coord": {},
		"both":             {"--session", "coord", "--coordinator", "proj-a"},
		"limit":            {"--session", "coord", "--limit", "0"},
		"negative after":   {"--session", "coord", "--after", "-1"},
		"stray argument":   {"--session", "coord", "extra"},
	}
	wants := map[string]string{
		"unknown session": `unknown session "nobody"`,
		"no coordinator":  `project "proj-b" has no coordinator`,
	}
	for name, args := range cases {
		err := deliveries(app, args, &bytes.Buffer{})
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if w := wants[name]; w != "" && !strings.Contains(err.Error(), w) {
			t.Errorf("%s: err = %v, want %q", name, err, w)
		}
	}
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }
