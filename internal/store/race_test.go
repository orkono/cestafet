package store

import (
	"fmt"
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
