package hooks

import (
	"errors"
	"testing"

	"github.com/orkono/cestafet/internal/core"

	"github.com/orkono/cestafet/internal/store"
)

// A helper session started with CESTAFET_DISABLED=1 stays out of cestafet: no
// registration, no backfill, no injected text.
func TestDisabledSessionIsNotRegisteredAndGetsNothing(t *testing.T) {
	app := newApp(t)
	fire(t, app, "session-start", `{"session_id":"coord","cwd":"/w/app"}`, 1)
	coord, _ := app.Store.Get("coord")
	if _, _, err := app.Store.Send(store.NewNotice{From: coord, Origin: store.OriginUser, Body: "testing started"}); err != nil {
		t.Fatal(err)
	}
	sendGuardedRule(t, app, coord)

	t.Setenv("CESTAFET_DISABLED", "1")
	for _, ev := range []struct{ event, payload string }{
		{"session-start", `{"session_id":"helper","cwd":"/w/app","source":"startup"}`},
		{"prompt", `{"session_id":"helper","cwd":"/w/app","prompt":"review this"}`},
		{"post-tool", `{"session_id":"helper","cwd":"/w/app"}`},
		{"session-end", `{"session_id":"helper","cwd":"/w/app","reason":"other"}`},
	} {
		if ctx := fire(t, app, ev.event, ev.payload, 7); ctx != "" {
			t.Fatalf("%s injected %q into a disabled session", ev.event, ctx)
		}
	}
	if _, err := app.Store.Get("helper"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("disabled session was registered: %v", err)
	}
	if got, _ := app.Store.Received("helper", false, 50); len(got) != 0 {
		t.Fatalf("disabled session has deliveries: %+v", got)
	}
}

// Guards protect rather than inject, so they still apply to a disabled session,
// resolved from its working directory.
func TestDisabledSessionKeepsGuards(t *testing.T) {
	app := newApp(t)
	fire(t, app, "session-start", `{"session_id":"coord","cwd":"/w/app"}`, 1)
	coord, _ := app.Store.Get("coord")
	sendGuardedRule(t, app, coord)

	t.Setenv("CESTAFET_DISABLED", "true")
	o := preTool(t, app, `{"session_id":"helper","cwd":"/w/app","tool_name":"Bash","tool_input":{"command":"deploy staging"}}`)
	if o.HookSpecificOutput.PermissionDecision != "ask" {
		t.Fatalf("disabled session not guarded: %+v", o)
	}
	if _, err := app.Store.Get("helper"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the guard registered a disabled session: %v", err)
	}
}

func TestOtherValuesLeaveCestafetEnabled(t *testing.T) {
	for _, v := range []string{"", "0", "false", "no", "yes", "2"} {
		app := newApp(t)
		t.Setenv("CESTAFET_DISABLED", v)
		if ctx := fire(t, app, "session-start", `{"session_id":"s1","cwd":"/w/app"}`, 3); ctx == "" {
			t.Fatalf("CESTAFET_DISABLED=%q: no orientation", v)
		}
		if _, err := app.Store.Get("s1"); err != nil {
			t.Fatalf("CESTAFET_DISABLED=%q: not registered: %v", v, err)
		}
	}
}

func sendGuardedRule(t *testing.T, app *core.App, coord store.Session) {
	t.Helper()
	if _, _, err := app.Store.Send(store.NewNotice{From: coord, Origin: store.OriginUser, Kind: store.KindRule,
		Body: "no deploys to staging", Guards: []string{"*deploy* staging*"}}); err != nil {
		t.Fatal(err)
	}
}
