package store

import (
	"errors"
	"testing"
)

func TestDeliveriesAscendingWithCursorAndReadOnly(t *testing.T) {
	s := newStore(t)
	coord := register(t, s, "coord", "proj-a")
	w1 := register(t, s, "sess-1", "proj-a")
	w2 := register(t, s, "sess-2", "proj-a")
	var ids []int64
	for _, n := range []NewNotice{
		{From: w1, Origin: OriginAgent, Body: "one", To: []string{"coord"}},
		{From: w2, Origin: OriginAgent, Body: "two"},
		{From: w1, Origin: OriginAgent, Body: "not for coord", To: []string{"sess-2"}},
		{From: w2, Origin: OriginAgent, Body: "three", To: []string{"coord"}},
	} {
		id, _, err := s.Send(n)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	// One already delivered, one acked: both still listed.
	if _, _, err := s.TakePendingWithin(coord.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Ack(ids[1], coord.ID, "ok"); err != nil {
		t.Fatal(err)
	}

	got, err := s.Deliveries(coord.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if bodies(got) != "one,two,three" {
		t.Fatalf("deliveries = %s, want one,two,three", bodies(got))
	}
	if got[0].DeliveredAt.IsZero() || got[1].AckedAt.IsZero() || !got[2].DeliveredAt.IsZero() {
		t.Fatalf("states = %+v", got)
	}
	if got[0].FromSession != "sess-1" || got[0].FromProfile != w1.Profile || got[0].FromRole != RoleMember ||
		got[0].Origin != OriginAgent || got[0].Kind != KindInfo {
		t.Fatalf("first = %+v", got[0])
	}

	after, err := s.Deliveries(coord.ID, ids[0], 10)
	if err != nil || bodies(after) != "two,three" {
		t.Fatalf("after %d = %s, %v", ids[0], bodies(after), err)
	}
	if lim, _ := s.Deliveries(coord.ID, 0, 2); bodies(lim) != "one,two" {
		t.Fatalf("limit 2 = %s", bodies(lim))
	}

	// Reading changed nothing: the third notice is still pending.
	pending, _ := s.TakePending(coord.ID)
	if bodies(pending) != "three" {
		t.Fatalf("pending after read = %s, want three", bodies(pending))
	}
}

func TestDeliveriesUnknownSession(t *testing.T) {
	s := newStore(t)
	if _, err := s.Deliveries("nobody", 0, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func bodies(list []Notice) string {
	out := ""
	for i, n := range list {
		if i > 0 {
			out += ","
		}
		out += n.Body
	}
	return out
}
