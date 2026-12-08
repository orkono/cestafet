package store

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// backfilled registers a late session, backfills it and returns the bodies it received.
func backfilled(t *testing.T, s *Store, id, project string) []string {
	t.Helper()
	register(t, s, id, project)
	if err := s.Backfill(id, project); err != nil {
		t.Fatal(err)
	}
	got, err := s.TakePending(id)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, n := range got {
		bodies = append(bodies, n.Body)
	}
	return bodies
}

func TestBackfillSkipsAddressedInfoNotice(t *testing.T) {
	s := newStore(t)
	coord := register(t, s, "coord", "proj-a")
	register(t, s, "sess-1", "proj-a")
	if _, to, err := s.Send(NewNotice{From: coord, Origin: OriginAgent, Body: "only for sess-1",
		To: []string{"sess-1"}}); err != nil || len(to) != 1 {
		t.Fatalf("send: %v, %v", to, err)
	}
	if _, _, err := s.Send(NewNotice{From: coord, Origin: OriginAgent, Body: "for everyone"}); err != nil {
		t.Fatal(err)
	}
	got := backfilled(t, s, "late", "proj-a")
	if len(got) != 1 || got[0] != "for everyone" {
		t.Fatalf("late session backfilled %q, want only the broadcast", got)
	}
}

func TestBackfillBroadcastInfoRespectsWindow(t *testing.T) {
	s := newStore(t)
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	coord := register(t, s, "coord", "proj-a")
	if _, _, err := s.Send(NewNotice{From: coord, Origin: OriginAgent, Body: "outside"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(BackfillWindow + time.Minute)
	if _, _, err := s.Send(NewNotice{From: coord, Origin: OriginAgent, Body: "inside"}); err != nil {
		t.Fatal(err)
	}
	if got := backfilled(t, s, "late", "proj-a"); len(got) != 1 || got[0] != "inside" {
		t.Fatalf("backfilled %q, want [inside]", got)
	}
}

func TestBackfillBroadcastRuleOfAnyAge(t *testing.T) {
	s := newStore(t)
	now := time.Unix(1_800_000_000, 0)
	s.SetClock(func() time.Time { return now })
	coord := register(t, s, "coord", "proj-a")
	sendRule(t, s, coord, "no deploys", 0)
	now = now.Add(10 * BackfillWindow)
	if got := backfilled(t, s, "late", "proj-a"); len(got) != 1 || got[0] != "no deploys" {
		t.Fatalf("backfilled %q, want the old broadcast rule", got)
	}
}

func TestSendRejectsAddressedRule(t *testing.T) {
	s := newStore(t)
	coord := register(t, s, "coord", "proj-a")
	register(t, s, "sess-1", "proj-a")
	cases := []NewNotice{
		{From: coord, Origin: OriginUser, Body: "r", Kind: KindRule, To: []string{"sess-1"}},
		{From: coord, Origin: OriginUser, Body: "r", Kind: KindRule, To: []string{"sess-1"}, ExpiresIn: time.Hour},
		{From: coord, Origin: OriginUser, Body: "r", Kind: KindRule, To: []string{"sess-1"}, Guards: []string{"*deploy*"}},
	}
	for i, n := range cases {
		_, _, err := s.Send(n)
		if err == nil || !strings.Contains(err.Error(), "whole project") {
			t.Fatalf("case %d: err = %v, want a refusal of an addressed rule", i, err)
		}
	}
	if rules, _ := s.ActiveRules("proj-a"); len(rules) != 0 {
		t.Fatalf("a refused rule was stored: %+v", rules)
	}
}

// TestLegacyNoticesAfterMigration opens a database from before audiences were
// stored: its info notices have an unknown audience and are not backfilled; its
// rules were always project-wide (orientation, guards, lifts) and still are.
func TestLegacyNoticesAfterMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	coord := register(t, s, "coord", "proj-a")
	if _, _, err := s.Send(NewNotice{From: coord, Origin: OriginAgent, Body: "legacy info"}); err != nil {
		t.Fatal(err)
	}
	sendRule(t, s, coord, "legacy rule", 0)
	_ = s.Close()

	// Roll the file back to the previous schema version, as a 0.3.x binary left it.
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE notices DROP COLUMN audience;
		PRAGMA user_version = ` + strconv.Itoa(len(migrations)-1)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetClock(func() time.Time { return now })
	if got := backfilled(t, s, "late", "proj-a"); len(got) != 1 || got[0] != "legacy rule" {
		t.Fatalf("backfilled %q, want only the legacy rule", got)
	}
}

// Register backfills a new session in the same transaction, so a reader can
// never see the session without its backfilled deliveries.
func TestRegisterBackfillsNewSession(t *testing.T) {
	s := newStore(t)
	coord := register(t, s, "coord", "proj-a")
	if _, _, err := s.Send(NewNotice{From: coord, Origin: OriginAgent, Body: "earlier"}); err != nil {
		t.Fatal(err)
	}
	register(t, s, "late", "proj-a") // no explicit Backfill call
	got, err := s.Deliveries("late", 0, 10)
	if err != nil || bodies(got) != "earlier" {
		t.Fatalf("deliveries right after Register = %s, %v", bodies(got), err)
	}
}

// A rule written by an older binary still running after the upgrade (its MCP
// server lives as long as its session) has no audience; rules are project-wide
// whatever the column says, so it is still backfilled.
func TestBackfillRuleWithoutAudience(t *testing.T) {
	s := newStore(t)
	coord := register(t, s, "coord", "proj-a")
	id := sendRule(t, s, coord, "old writer rule", 0)
	if _, err := s.db.Exec(`UPDATE notices SET audience = NULL WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if got := backfilled(t, s, "late", "proj-a"); len(got) != 1 || got[0] != "old writer rule" {
		t.Fatalf("backfilled %q, want the rule", got)
	}
}
