package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/orkono/cestafet/internal/core"
	"github.com/orkono/cestafet/internal/store"
)

// deliveriesDefaultLimit is how many deliveries one read returns by default.
const deliveriesDefaultLimit = 100

// deliveryItem is one notice delivered (or pending, or acknowledged) to the session.
type deliveryItem struct {
	ID          int64  `json:"id"`
	CreatedAt   string `json:"created_at"`
	FromSession string `json:"from_session"`
	FromProfile string `json:"from_profile"`
	FromRole    string `json:"from_role"`
	Origin      string `json:"origin"`
	Kind        string `json:"kind"`
	Body        string `json:"body"`
	UserRequest string `json:"user_request,omitempty"`
	Lifts       int64  `json:"lifts,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	DeliveredAt string `json:"delivered_at,omitempty"`
	AckedAt     string `json:"acked_at,omitempty"`
}

// deliveriesOut is the JSON document `cestafet deliveries --json` prints.
type deliveriesOut struct {
	Session    string         `json:"session"`
	Project    string         `json:"project"`
	Deliveries []deliveryItem `json:"deliveries"`
	// NextAfter is the --after value for the next read: the last listed id, or
	// the given --after when nothing is listed.
	NextAfter int64 `json:"next_after"`
}

// runDeliveries lists one session's deliveries for scripts, oldest first. It is
// read-only: nothing is marked delivered or acknowledged.
func runDeliveries(args []string) error {
	app, err := core.Open()
	if err != nil {
		return err
	}
	defer app.Close()
	return deliveries(app, args, os.Stdout)
}

func deliveries(app *core.App, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("deliveries", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	session := fs.String("session", "", "session id whose deliveries to list")
	coordinator := fs.String("coordinator", "", "list the deliveries of this project's current coordinator")
	after := fs.Int64("after", 0, "list only notices with an id above this one (a cursor)")
	limit := fs.Int("limit", deliveriesDefaultLimit, fmt.Sprintf("at most this many (1-%d)", store.MaxDeliveriesLimit))
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w\n%s", err, deliveriesUsage)
	}
	if fs.NArg() > 0 || (*session == "") == (*coordinator == "") {
		return errors.New(deliveriesUsage)
	}
	sess, err := deliveriesSession(app, *session, *coordinator)
	if err != nil {
		return err
	}
	list, err := app.Store.Deliveries(sess.ID, *after, *limit)
	if err != nil {
		return err
	}
	doc := deliveriesOut{Session: sess.ID, Project: sess.Project, Deliveries: []deliveryItem{}, NextAfter: *after}
	for _, n := range list {
		doc.Deliveries = append(doc.Deliveries, item(n))
		doc.NextAfter = n.ID
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(doc)
	}
	printDeliveries(out, doc)
	return nil
}

const deliveriesUsage = "usage: cestafet deliveries (--session <id> | --coordinator <project>) " +
	"[--after <notice-id>] [--limit <n>] [--json]"

func deliveriesSession(app *core.App, id, project string) (store.Session, error) {
	if project != "" {
		c, err := app.Store.Coordinator(project)
		if errors.Is(err, store.ErrNotFound) {
			return store.Session{}, fmt.Errorf("project %q has no coordinator", project)
		}
		return c, err
	}
	sess, err := app.Store.Get(id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, fmt.Errorf("unknown session %q", id)
	}
	return sess, err
}

func item(n store.Notice) deliveryItem {
	return deliveryItem{ID: n.ID, CreatedAt: stamp(n.CreatedAt), FromSession: n.FromSession,
		FromProfile: n.FromProfile, FromRole: n.FromRole, Origin: n.Origin, Kind: n.Kind, Body: n.Body,
		UserRequest: n.PromptText, Lifts: n.Lifts, ExpiresAt: stamp(n.ExpiresAt),
		DeliveredAt: stamp(n.DeliveredAt), AckedAt: stamp(n.AckedAt)}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func printDeliveries(out io.Writer, doc deliveriesOut) {
	fmt.Fprintf(out, "Session %s (%s): %d delivery(ies), next --after %d\n",
		doc.Session, doc.Project, len(doc.Deliveries), doc.NextAfter)
	for _, d := range doc.Deliveries {
		state := "pending"
		switch {
		case d.AckedAt != "":
			state = "acked"
		case d.DeliveredAt != "":
			state = "delivered"
		}
		fmt.Fprintf(out, "  #%d %s  %s (%s, %s, origin=%s) %s\n     %s\n", d.ID, d.CreatedAt, d.FromProfile,
			d.FromRole, d.Kind, d.Origin, state, strings.ReplaceAll(d.Body, "\n", "\n     "))
	}
}
