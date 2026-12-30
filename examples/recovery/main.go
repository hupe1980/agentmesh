// Package main demonstrates recovery of one authorized order across process exits.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	sqlcp "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	_ "github.com/mattn/go-sqlite3"
)

// Trusted order details from the host, independent of the model's call ID.
const (
	job     = "order-7"
	scope   = "shop-a/label-v1"
	key     = "label-7"
	request = `{"order":"7","key":"label-7"}`
	caseID  = "case-7"
	usage   = "usage: recovery DIR start|inspect|approve ID|lose-response ID|receipt ID|close ID"
)

type operator struct{ tenant, reviewer string }

var (
	demo         = operator{tenant: "shop-a", reviewer: "operator-1"}
	packing      = checkpoint.Workflow{Name: "packing", Revision: 1}
	errForbidden = errors.New("order outside operator scope")
	errReceipt   = errors.New("receipt missing or inconsistent, keep the case open")
)

func main() {
	if len(os.Args) < 3 {
		log.Fatal(usage)
	}
	if err := demo.run(context.Background(), os.Stdout, os.Args[1], job, os.Args[2:]); err != nil {
		log.Fatal(err)
	}
}

// The directory represents one job. This local guard spans the whole operation,
// including iterator cleanup. A stale guard requires manual investigation.
func (op operator) run(ctx context.Context, out io.Writer, dir, runID string, args []string) error {
	if op != demo || runID != job {
		return errForbidden
	}
	if len(args) == 0 {
		return errors.New(usage)
	}
	action := args[0]
	mode := "rw"
	switch action {
	case "start", "inspect":
		if len(args) != 1 {
			return errors.New(usage)
		}
		mode = "rwc"
		if action == "inspect" {
			mode = "ro"
		}
	case "approve", "lose-response", "receipt", "close":
		if len(args) != 2 || args[1] == "" {
			return errors.New(usage)
		}
		if action == "receipt" {
			mode = "ro"
		}
	default:
		return errors.New(usage)
	}
	if action != "inspect" {
		lock := filepath.Join(dir, "writer.lock")
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return fmt.Errorf("acquire exclusive writer: %w", err)
		}
		defer os.Remove(lock)
		if err := f.Close(); err != nil {
			return err
		}
	}
	db, err := database(dir, "jobs.db", mode)
	if err != nil {
		return err
	}
	defer db.Close()
	store, err := sqlcp.NewSQLiteCheckpointer(ctx, db)
	if err != nil {
		return err
	}
	g, err := workflow(store, dir, action)
	if err != nil {
		return err
	}
	switch action {
	case "start":
		return start(ctx, out, g, store)
	case "approve", "lose-response":
		decision := &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: op.reviewer}
		_, err = graph.Collect(g.Resume(ctx, job, graph.WithApproval(args[1], "tool", decision)))
		if action == "lose-response" && errors.Is(err, tool.ErrOutcomeUnknown) && errors.Is(err, graph.ErrReconciliationRequired) && !errors.Is(err, graph.ErrReviewSave) {
			// This command intentionally loses the response. Inspect the saved job.
			err = nil
		}
	case "receipt":
		if err := confirmReceipt(ctx, store, dir, args[1]); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, "Matched", scope, key, request)
		return err
	case "close":
		err = op.closeCase(ctx, g, store, dir, args[1])
	}
	if err != nil {
		return err
	}
	summary, err := g.Inspect(ctx, job)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(summary)
}

func database(dir, file, mode string) (*sql.DB, error) {
	path, err := filepath.Abs(filepath.Join(dir, file))
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=" + mode}
	return sql.Open("sqlite3", u.String())
}

func start(ctx context.Context, out io.Writer, g *graph.Graph, s checkpoint.Checkpointer) error {
	_, err := graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("Print label 7.")}, graph.WithRunID(job)))
	if err == nil {
		return errors.New("missing review")
	}
	var pause *graph.InterruptError
	if !errors.As(err, &pause) {
		return err
	}
	head, err := s.Load(ctx, job)
	if err != nil {
		return err
	}
	calls, err := agent.PendingToolCalls(head)
	if err != nil {
		return err
	}
	if head.RunID != job || head.Workflow != packing || len(calls) != 1 || !expected(calls[0]) || head.PauseID != pause.PauseID {
		return agent.ErrProposalChanged
	}
	_, err = fmt.Fprintf(out, "Review %s\n%s %s %s\n", head.PauseID, calls[0].ID, calls[0].Name, calls[0].Arguments)
	return err
}

func expected(c tool.Call) bool {
	return c.Name == "label" && c.Arguments == request
}

func workflow(s checkpoint.Checkpointer, dir, action string) (*graph.Graph, error) {
	label, err := tool.NewFuncTool("label", "Print the order label", func(ctx context.Context, order labelRequest) (string, error) {
		if err := printLabel(ctx, dir, order); err != nil {
			return "", err
		}
		if action == "lose-response" {
			return "", tool.ErrOutcomeUnknown
		}
		return key, nil
	})
	if err != nil {
		return nil, err
	}
	model := testutil.NewModelBuilder()
	if action == "start" {
		model.WithToolCalls(message.ToolCall{ID: "call-7", Name: "label", Arguments: request})
	} else {
		model.WithResponse("Done.")
	}
	return agent.NewReAct(model.Build(), agent.WithTools(label), agent.WithMaxIterations(3), agent.WithToolReview(agent.ToolReview{
		Store: s, Workflow: packing,
		ValidateBatch: func(_ context.Context, calls []tool.Call) error {
			if len(calls) != 1 {
				return errForbidden
			}
			return nil
		},
		Authorize: func(_ context.Context, c tool.Call) (string, error) {
			if !expected(c) {
				return "", errForbidden
			}
			return scope, nil
		},
	}))
}

// Only this receiver writes receipts. A matching retry can reuse a receipt.
// Attempts count every send so the example can detect accidental retries.
type labelRequest struct {
	Order string `json:"order"`
	Key   string `json:"key"`
}

func printLabel(ctx context.Context, dir string, order labelRequest) error {
	db, err := database(dir, "receipts.db", "rwc")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS receipts (
		scope TEXT NOT NULL, operation_key TEXT NOT NULL, request TEXT NOT NULL,
		attempts INTEGER NOT NULL, PRIMARY KEY(scope,operation_key))`)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(order)
	if err != nil {
		return err
	}
	var saved string
	err = db.QueryRowContext(ctx, `INSERT INTO receipts VALUES (?,?,?,1)
		ON CONFLICT(scope,operation_key) DO UPDATE SET attempts=attempts+1
		RETURNING request`, scope, order.Key, string(payload)).Scan(&saved)
	if err != nil {
		return err
	}
	if saved != string(payload) {
		return errReceipt
	}
	return nil
}

func confirmReceipt(ctx context.Context, s checkpoint.Checkpointer, dir, id string) error {
	head, err := s.Load(ctx, job)
	if err != nil {
		return err
	}
	if head == nil || head.RunID != job || head.Stop == nil || head.Stop.PauseID != id || head.Stop.Kind != checkpoint.StopReconcile {
		return graph.ErrStaleApproval
	}
	if head.Workflow != packing {
		return graph.ErrIncompatibleCheckpoint
	}
	outcomes, err := agent.UnresolvedToolCalls(head)
	if err != nil {
		return err
	}
	if len(outcomes) != 1 || !expected(outcomes[0].Call) {
		return agent.ErrProposalChanged
	}
	db, err := database(dir, "receipts.db", "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var receipt string
	err = db.QueryRowContext(ctx, "SELECT request FROM receipts WHERE scope=? AND operation_key=?", scope, key).Scan(&receipt)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && receipt != outcomes[0].Call.Arguments) {
		return errReceipt
	}
	return err
}

func (op operator) closeCase(ctx context.Context, g *graph.Graph, s checkpoint.Checkpointer, dir, id string) error {
	if err := confirmReceipt(ctx, s, dir, id); err != nil {
		return err
	}
	err := g.CloseReview(ctx, job, id, op.reviewer, caseID)
	if !errors.Is(err, graph.ErrReviewSave) {
		return err
	}

	// SQLite writes have settled when the synchronous call returns. Recheck
	// the exact case before confirming a closure whose response was lost.
	current, readErr := s.Load(ctx, job)
	if readErr != nil {
		return errors.Join(err, readErr)
	}
	if current.ValidateIdentity() == nil && current.RunID == job && current.Workflow == packing &&
		current.Stop != nil && current.Stop.Kind == checkpoint.StopClosed && current.Stop.PauseID == id {
		c := current.Stop.Closure
		if c != nil && c.CaseID == caseID && c.User == op.reviewer {
			return nil
		}
	}
	return err
}
