package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// Sessions that join while broadcasts are being sent must each end up with
// every broadcast: either Send sees the session as a recipient or Register's
// backfill sees the notice. Write transactions are serialised (_txlock=immediate),
// so no notice falls between the two.
func TestJoiningSessionNeverMissesConcurrentBroadcast(t *testing.T) {
	s := newStore(t)
	sender := register(t, s, "sender", "proj-a")
	const n = 25
	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			_, err := s.Register(Session{ID: fmt.Sprintf("sess-%d", i), ClaudePID: 5000 + i, Profile: "p",
				Project: "proj-a", Cwd: "/w"})
			errs <- err
		}(i)
		go func(i int) {
			defer wg.Done()
			_, _, err := s.Send(NewNotice{From: sender, Origin: OriginAgent, Body: fmt.Sprintf("b%d", i)})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < n; i++ {
		got, err := s.Deliveries(fmt.Sprintf("sess-%d", i), 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != n {
			t.Fatalf("sess-%d has %d of %d broadcasts", i, len(got), n)
		}
	}
}

// Several upgraded processes opening an older database at once all succeed:
// each migration step re-reads the schema version under the write lock, so a
// step another process just applied is skipped instead of failing.
func TestConcurrentOpensMigrateOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE notices DROP COLUMN audience;
		PRAGMA user_version = ` + strconv.Itoa(len(migrations)-1)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Open(path)
			if err == nil {
				_ = s.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent open: %v", err)
		}
	}
}
