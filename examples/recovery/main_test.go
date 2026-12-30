package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	sqlcp "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

const (
	waiting    = `{"phase":"before_review","superstep":1,"remaining_steps":2}`
	unresolved = `{"phase":"reconciliation_required","superstep":1,"remaining_steps":2}`
	closed     = `{"phase":"closed","superstep":1,"remaining_steps":2}`
	finished   = `{"phase":"finished","superstep":3,"remaining_steps":0}`
)

func TestRecovery(t *testing.T) {
	// Each action runs in a new process. Only the displayed ID and files survive.
	if cmd := os.Getenv("AGENTMESH_RECOVERY_COMMAND"); cmd != "" {
		require.NoError(t, demo.run(t.Context(), os.Stdout, ".", job, strings.Fields(cmd)))
		return
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	dir := t.TempDir()
	invoke := func(cmd string) string {
		t.Helper()
		child := exec.CommandContext(t.Context(), exe, "-test.run=^TestRecovery$")
		child.Dir = dir
		child.Env = append(os.Environ(), "AGENTMESH_RECOVERY_COMMAND="+cmd)
		out, err := child.CombinedOutput()
		require.NoError(t, err, string(out))
		result, _, _ := strings.Cut(string(out), "\nPASS")
		return result
	}
	id := displayedID(t, invoke("start"))
	require.Equal(t, waiting, invoke("inspect"))
	require.NoFileExists(t, filepath.Join(dir, "receipts.db"))
	require.Equal(t, unresolved, invoke("lose-response "+id))
	require.Equal(t, unresolved, invoke("inspect"))
	require.Equal(t, "Matched shop-a/label-v1 label-7 "+request, invoke("receipt "+id))
	require.Equal(t, unresolved, invoke("inspect"))
	require.Equal(t, closed, invoke("close "+id))
	require.Equal(t, closed, invoke("inspect"))
	checkAttempts(t, dir)
}

func exercise(t *testing.T, dir, action string, args ...string) (string, error) {
	t.Helper()
	var output bytes.Buffer
	err := demo.run(t.Context(), &output, dir, job, append([]string{action}, args...))
	return strings.TrimSpace(output.String()), err
}

func displayedID(t *testing.T, output string) string {
	t.Helper()
	line, body, ok := strings.Cut(output, "\n")
	require.True(t, ok)
	require.Equal(t, "call-7 label "+request, body)
	id, ok := strings.CutPrefix(line, "Review ")
	require.True(t, ok)
	require.NotEmpty(t, id)
	return id
}

func begin(t *testing.T, dir string) string {
	t.Helper()
	output, err := exercise(t, dir, "start")
	require.NoError(t, err)
	return displayedID(t, output)
}

func checkAttempts(t *testing.T, dir string) {
	t.Helper()
	db, err := database(dir, "receipts.db", "ro")
	require.NoError(t, err)
	defer db.Close()
	var attempts int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT SUM(attempts) FROM receipts").Scan(&attempts))
	require.Equal(t, 1, attempts)
}

func TestRecoveryFinished(t *testing.T) {
	dir := t.TempDir()
	id := begin(t, dir)
	out, err := exercise(t, dir, "approve", id)
	require.NoError(t, err)
	require.Equal(t, finished, out)
	// The prior claim still looks unresolved in history.
	db, err := database(dir, "jobs.db", "ro")
	require.NoError(t, err)
	defer db.Close()
	store, err := sqlcp.NewSQLiteCheckpointer(t.Context(), db)
	require.NoError(t, err)
	old, err := store.LoadAtSuperstep(t.Context(), job, 1)
	require.NoError(t, err)
	require.NotNil(t, old.Stop)
	require.Equal(t, checkpoint.StopReconcile, old.Stop.Kind)
	for range 2 {
		out, err := exercise(t, dir, "inspect")
		require.NoError(t, err)
		require.Equal(t, finished, out)
	}
	_, err = exercise(t, dir, "close", id)
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	checkAttempts(t, dir)
}

func TestRecoveryScope(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		who operator
		id  string
	}{
		{operator{tenant: "foreign", reviewer: demo.reviewer}, job},
		{operator{tenant: demo.tenant, reviewer: "foreign"}, job},
		{demo, "foreign"},
	} {
		for _, action := range [][]string{{"inspect"}, {"receipt", "foreign"}, {"close", "foreign"}} {
			var output bytes.Buffer
			err := tc.who.run(t.Context(), &output, dir, tc.id, action)
			require.ErrorIs(t, err, errForbidden)
			require.Empty(t, output.String())
		}
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
	id := begin(t, dir)
	lock := filepath.Join(dir, "writer.lock")
	require.NoError(t, os.WriteFile(lock, nil, 0600))
	_, err = exercise(t, dir, "approve", id)
	require.ErrorIs(t, err, os.ErrExist)
	summary, err := exercise(t, dir, "inspect")
	require.NoError(t, err)
	require.Equal(t, waiting, summary)
	require.NoError(t, os.Remove(lock))
	_, err = exercise(t, dir, "approve", "old")
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	require.NoFileExists(t, filepath.Join(dir, "receipts.db"))
	out, err := exercise(t, dir, "lose-response", id)
	require.NoError(t, err)
	require.Equal(t, unresolved, out)
	_, err = exercise(t, dir, "close", "old")
	require.ErrorIs(t, err, graph.ErrStaleApproval)
	checkAttempts(t, dir)
}

func TestRecoveryReceiptMismatch(t *testing.T) {
	for name, damage := range map[string]string{
		"missing":      "DELETE FROM receipts",
		"scope":        "UPDATE receipts SET scope='foreign'",
		"business-key": "UPDATE receipts SET operation_key='other'",
		"request":      "UPDATE receipts SET request='different'",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			id := begin(t, dir)
			_, err := exercise(t, dir, "lose-response", id)
			require.NoError(t, err)
			db, err := database(dir, "receipts.db", "rw")
			require.NoError(t, err)
			_, err = db.ExecContext(t.Context(), damage)
			require.NoError(t, err)
			require.NoError(t, db.Close())
			for _, action := range []string{"receipt", "close"} {
				_, err = exercise(t, dir, action, id)
				require.ErrorIs(t, err, errReceipt)
			}
			out, err := exercise(t, dir, "inspect")
			require.NoError(t, err)
			require.Equal(t, unresolved, out)
			if name != "missing" {
				checkAttempts(t, dir)
			}
		})
	}
}

type interruptedClosure struct {
	checkpoint.Checkpointer
	savedCase string
}

func (s interruptedClosure) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if s.savedCase != "" {
		cp.Stop.Closure.CaseID = s.savedCase
		if err := s.Checkpointer.Save(ctx, cp); err != nil {
			return err
		}
	}
	return context.DeadlineExceeded
}

func TestRecoveryWriteFailure(t *testing.T) {
	for name, savedCase := range map[string]string{
		"dropped": "", "lost-ack": caseID, "different-case": "another-case",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			id := begin(t, dir)
			_, err := exercise(t, dir, "lose-response", id)
			require.NoError(t, err)
			db, err := database(dir, "jobs.db", "rw")
			require.NoError(t, err)
			store, err := sqlcp.NewSQLiteCheckpointer(t.Context(), db)
			require.NoError(t, err)
			fault := interruptedClosure{store, savedCase}
			g, err := workflow(fault, dir, "close")
			require.NoError(t, err)
			err = demo.closeCase(t.Context(), g, fault, dir, id)
			if savedCase == caseID {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, graph.ErrReviewSave)
				require.ErrorIs(t, err, context.DeadlineExceeded)
			}
			require.NoError(t, db.Close())
			out, err := exercise(t, dir, "inspect")
			require.NoError(t, err)
			want := unresolved
			if savedCase != "" {
				want = closed
			}
			require.Equal(t, want, out)
			checkAttempts(t, dir)
		})
	}
}
