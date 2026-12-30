// Package main parks a workflow on SQLite, reopens it and advances a test clock.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	_ "github.com/mattn/go-sqlite3"
)

const job = "order-7"

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "agentmesh-followup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "jobs.db")
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	db, g, err := open(ctx, path, clock)
	if err != nil {
		return err
	}
	_, err = graph.Collect(g.Run(ctx, nil))
	if closeErr := db.Close(); closeErr != nil {
		return closeErr
	}
	var waiting *graph.WaitError
	if !errors.As(err, &waiting) {
		return fmt.Errorf("expected a scheduled job, got %w", err)
	}
	fmt.Println("Follow up at", waiting.Until.Format(time.RFC3339))
	db, g, err = open(ctx, path, clock)
	if err != nil {
		return err
	}
	defer db.Close()
	// The host knows which jobs this worker owns, even if a notification is lost.
	head, err := g.Inspect(ctx, job)
	if err != nil {
		return err
	}
	if head.Phase != graph.PhaseWaiting {
		return errors.New("expected a wait")
	}
	now = head.WaitUntil
	return wake(ctx, g, job)
}

func wake(ctx context.Context, g *graph.Graph, id string) error {
	if id != job {
		return errors.New("job outside worker scope")
	}
	reply, err := graph.Last(g.Resume(ctx, id))
	if err != nil {
		return err
	}
	fmt.Println(reply.String())
	return nil
}

func open(ctx context.Context, path string, clock func() time.Time) (*sql.DB, *graph.Graph, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, nil, err
	}
	cp, err := store.NewSQLiteCheckpointer(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	plan := func(context.Context, graph.Scope) (*graph.Command, error) {
		return graph.Cmd().WaitUntil(clock().Add(24 * time.Hour)).To("followup")
	}
	followup := func(context.Context, graph.Scope) (*graph.Command, error) {
		return graph.Reply(message.NewAIMessageFromText("Check the delivery status.")).End()
	}
	g, err := graph.New().Node("plan", plan, "followup").Node("followup", followup, graph.END).
		Start("plan").WithClock(clock).WithWorkflow("delivery", 1).WithCheckpointer(cp, job).Build()
	if err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return db, g, nil
}
