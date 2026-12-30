package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	sqlcp "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

const crashExit = 75

// A process exit skips cleanup. The replacement executor gets only what the
// application and the shipping service have persisted in their separate files.
func TestProcessRecovery(t *testing.T) {
	if stop := os.Getenv("AGENTMESH_TEST_EXIT_PHASE"); stop != "" {
		g, _, _ := shippingFixture(t, ".", stop, os.Getenv("AGENTMESH_TEST_NO_KEY") == "true")
		_, err := graph.Collect(g.Run(t.Context(), nil))
		t.Fatalf("missed exit point %s, run returned %v", stop, err)
	}

	executable, err := os.Executable()
	require.NoError(t, err)
	for _, tc := range []struct {
		stop                string
		noKey               bool
		attempts, shipments int
	}{
		{"before-dispatch", false, 1, 1},
		{"after-accept", false, 2, 1},
		{"after-prepare", false, 1, 1},
		{"after-commit", false, 1, 1},
		// Control group. A lost acknowledgment really does repeat the effect
		// if the provider cannot recognize the same logical operation.
		{"after-accept", true, 2, 2},
	} {
		name := tc.stop
		if tc.noKey {
			name += "-without-key"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestProcessRecovery$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "AGENTMESH_TEST_EXIT_PHASE="+tc.stop)
			if tc.noKey {
				cmd.Env = append(cmd.Env, "AGENTMESH_TEST_NO_KEY=true")
			}
			output, err := cmd.CombinedOutput()
			var exited *exec.ExitError
			require.ErrorAs(t, err, &exited)
			require.Equal(t, crashExit, exited.ExitCode(), string(output))

			g, store, provider := shippingFixture(t, dir, "", tc.noKey)
			_, err = graph.Collect(g.Resume(t.Context(), "order"))
			require.NoError(t, err)
			saved, err := store.Load(t.Context(), "order")
			require.NoError(t, err)
			require.NotNil(t, saved)
			require.True(t, saved.Committed && saved.Finished)
			require.Equal(t, fmt.Sprint(tc.shipments), fmt.Sprint(saved.State["receipt"]))
			var attempts, shipments int
			err = provider.QueryRowContext(t.Context(),
				"SELECT (SELECT count(*) FROM attempts), (SELECT count(*) FROM receipts)").Scan(&attempts, &shipments)
			require.NoError(t, err)
			require.Equal(t, tc.attempts, attempts)
			require.Equal(t, tc.shipments, shipments)
		})
	}
}

type stoppingStore struct {
	checkpoint.Checkpointer
	stop string
}

func (s stoppingStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	if len(cp.NextNodes) == 0 && ((!cp.Committed && s.stop == "after-prepare") || (cp.Committed && s.stop == "after-commit")) {
		os.Exit(crashExit)
	}
	return nil
}

func shippingFixture(t *testing.T, dir, stop string, noKey bool) (*graph.Graph, checkpoint.Checkpointer, *sql.DB) {
	t.Helper()
	store, provider := shipmentStores(t, dir)

	order := graph.NewKey[shipment]("shipment")
	receipt := graph.NewKey[int64]("receipt")
	builder := graph.New(order, receipt)
	builder.Node("plan", func(context.Context, graph.Scope) (*graph.Command, error) {
		// Persist a business key before the first attempt.
		return graph.Set(order, shipment{Action: "order-7/shipment-1", Destination: "Berlin", Quantity: 2}).To("ship")
	}, "ship")
	builder.Node("ship", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		if stop == "before-dispatch" {
			os.Exit(crashExit)
		}
		id, err := dispatch(ctx, provider, graph.Get(scope, order), noKey)
		if err != nil {
			return graph.Fail(err)
		}
		if stop == "after-accept" {
			os.Exit(crashExit)
		}
		return graph.Set(receipt, id).End()
	}, graph.END)
	g, err := builder.Start("plan").WithWorkflow("shipments", 1).WithCheckpointer(stoppingStore{store, stop}, "order").Build()
	require.NoError(t, err)
	return g, store, provider
}

type shipment struct {
	Action      string
	Destination string
	Quantity    int
}

var errShipmentConflict = errors.New("shipment already accepted with different parameters")

// The provider owns both the effect and receipt. Its unique action key
// makes concurrent requests converge on the first accepted payload.
func dispatch(ctx context.Context, db *sql.DB, request shipment, noKey bool) (int64, error) {
	if request.Action == "" || request.Destination == "" || request.Quantity < 1 {
		return 0, errors.New("incomplete shipment")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO attempts DEFAULT VALUES"); err != nil {
		return 0, err
	}
	// NULL accepts every attempt in the control group.
	key := sql.NullString{String: request.Action, Valid: !noKey}
	var id int64
	err := db.QueryRowContext(ctx, `INSERT INTO receipts (action,destination,quantity) VALUES (?,?,?)
 ON CONFLICT(action) DO NOTHING RETURNING id`, key, request.Destination, request.Quantity).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	var destination string
	var quantity int
	err = db.QueryRowContext(ctx, "SELECT id,destination,quantity FROM receipts WHERE action=?", request.Action).Scan(&id, &destination, &quantity)
	if err != nil {
		return 0, err
	}
	if request.Destination != destination || request.Quantity != quantity {
		return 0, errShipmentConflict
	}
	return id, nil
}

func TestShipmentBindsPayloadToReceipt(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	_, _, db := shippingFixture(t, dir, "", false)
	request := shipment{Action: "s1", Destination: "Berlin", Quantity: 2}
	original, err := dispatch(ctx, db, request, false)
	require.NoError(t, err)
	_, _, reopened := shippingFixture(t, dir, "", false)
	for _, changed := range []shipment{{"s1", "Hamburg", 2}, {"s1", "Berlin", 3}} {
		_, err = dispatch(ctx, reopened, changed, false)
		require.ErrorIs(t, err, errShipmentConflict)
	}
	id, err := dispatch(ctx, reopened, request, false)
	require.NoError(t, err)
	require.Equal(t, original, id)
	request.Action = "s2"
	second, err := dispatch(ctx, reopened, request, false)
	require.NoError(t, err)
	require.NotEqual(t, original, second)
	var n int
	require.NoError(t, reopened.QueryRowContext(ctx, "SELECT count(*) FROM receipts").Scan(&n))
	require.Equal(t, 2, n)
}

func shipmentStores(t *testing.T, dir string) (checkpoint.Checkpointer, *sql.DB) {
	t.Helper()
	open := func(name string) *sql.DB {
		db, err := sql.Open("sqlite3", filepath.Join(dir, name))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Close()) })
		return db
	}
	store, err := sqlcp.NewSQLiteCheckpointer(t.Context(), open("workflow.db"))
	require.NoError(t, err)
	provider := open("shipping.db")
	_, err = provider.ExecContext(t.Context(), `CREATE TABLE IF NOT EXISTS attempts (id INTEGER PRIMARY KEY);
	CREATE TABLE IF NOT EXISTS receipts (id INTEGER PRIMARY KEY, action TEXT UNIQUE, destination TEXT NOT NULL, quantity INTEGER NOT NULL)`)
	require.NoError(t, err)

	return store, provider
}
