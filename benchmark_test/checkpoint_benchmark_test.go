package benchmark_test

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	_ "github.com/mattn/go-sqlite3"
)

// BenchmarkApprovalQueue keeps the result size fixed while the number of
// unrelated completed runs grows. The fixture is local and excludes setup.
func BenchmarkApprovalQueue(b *testing.B) {
	for _, runs := range []int{1000, 100000} {
		b.Run(fmt.Sprintf("SQLite/%d", runs), func(b *testing.B) {
			ctx := b.Context()
			db, err := sql.Open("sqlite3", ":memory:")
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = db.Close() })
			db.SetMaxOpenConns(1)
			s, err := store.NewSQLiteCheckpointer(ctx, db)
			if err != nil {
				b.Fatal(err)
			}
			const waiting = 10
			for i := range runs {
				cp := &checkpoint.Checkpoint{RunID: fmt.Sprintf("job-%d", i), Superstep: 1, Committed: true, Finished: i >= waiting}
				if i < waiting {
					cp.PausedNodes = []string{"review"}
				}
				if err := s.Save(ctx, cp); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				queue, err := s.ListPendingApprovals(ctx)
				if err != nil || len(queue) != waiting {
					b.Fatalf("got %d reviews, want %d, error %v", len(queue), waiting, err)
				}
			}
		})
	}
}
