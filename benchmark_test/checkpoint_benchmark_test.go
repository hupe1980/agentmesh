package benchmark_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	_ "github.com/mattn/go-sqlite3"
)

// BenchmarkApprovalQueue keeps the result size fixed while the number of
// unrelated completed runs grows. The fixture is local and excludes setup.
func BenchmarkApprovalQueue(b *testing.B) {
	for _, runs := range []int{1000, 100000} {
		for _, indexed := range []bool{false, true} {
			b.Run(fmt.Sprintf("SQLite/%d/indexed=%t", runs, indexed), func(b *testing.B) {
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
				if indexed {
					if err := s.EnsurePendingIndex(ctx); err != nil {
						b.Fatal(err)
					}
				}
				b.Run("list", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						queue, err := s.ListPendingApprovals(ctx)
						if err != nil || len(queue) != waiting {
							b.Fatalf("got %d reviews, want %d, error %v", len(queue), waiting, err)
						}
					}
				})
				b.Run("replace", func(b *testing.B) {
					b.ReportAllocs()
					pending := &checkpoint.Checkpoint{RunID: "replacement", Superstep: 1, Committed: true, PausedNodes: []string{"review"}}
					settled := &checkpoint.Checkpoint{RunID: "replacement", Superstep: 1, Committed: true, Finished: true}
					for b.Loop() {
						if err := s.Save(ctx, pending); err != nil {
							b.Fatal(err)
						}
						if err := s.Save(ctx, settled); err != nil {
							b.Fatal(err)
						}
					}
				})
			})
		}
	}
}

// batchStore samples the serialized checkpoint size only during warm-up.
// The timed operations pay for the in-memory store's normal copying costs.
type batchStore struct {
	*checkpoint.InMemoryCheckpointer
	measure                bool
	writes, bytes, largest int
}

func (s *batchStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if s.measure {
		data, err := json.Marshal(cp)
		if err != nil {
			return err
		}
		s.writes++
		s.bytes += len(data)
		s.largest = max(s.largest, len(data))
	}
	return s.InMemoryCheckpointer.Save(ctx, cp)
}

// BenchmarkReviewedBatch measures the complete two-turn interaction.
// Sparse runs skip ordinary intermediate saves but must still settle tools.
func BenchmarkReviewedBatch(b *testing.B) {
	for _, n := range []int{1, 8, 32} {
		for _, mode := range []string{"unreviewed", "default", "sparse"} {
			b.Run(fmt.Sprintf("%s/%d", mode, n), func(b *testing.B) {
				benchmarkBatch(b, n, mode)
			})
		}
	}
}

func benchmarkBatch(b *testing.B, n int, mode string) {
	ctx := b.Context()
	s := &batchStore{InMemoryCheckpointer: checkpoint.NewInMemoryCheckpointer(), measure: true}
	calls := make([]message.ToolCall, n)
	for i := range calls {
		calls[i] = message.ToolCall{ID: fmt.Sprint(i + 1), Name: "label", Arguments: "{}"}
	}
	turns := 0
	mdl := testutil.NewModelBuilder().WithGenerator(testutil.WrapSimpleGenerate(func(context.Context, []message.Message) (message.Message, error) {
		turns++
		if turns == 1 {
			ai := message.NewAIMessage(nil)
			ai.ToolCalls = calls
			return ai, nil
		}
		return message.NewAIMessageFromText("ok"), nil
	})).Build()
	label := testutil.NewToolBuilder("label").WithResult("ok").Build()
	opts := []agent.ReActOption{agent.WithTools(label)}
	if mode != "unreviewed" {
		opts = append(opts, agent.WithToolReview(agent.ToolReview{
			Store: s, Workflow: checkpoint.Workflow{Name: "pack", Revision: 1},
			Authorize: func(context.Context, tool.Call) (string, error) { return "tenant-a/v1", nil },
		}))
	}
	g, err := agent.NewReAct(mdl, opts...)
	if err != nil {
		b.Fatal(err)
	}
	interval := 1
	if mode == "sparse" {
		interval = 100
	}
	input := []message.Message{message.NewHumanMessageFromText("test")}
	var startWrites, startBytes int
	run := func() {
		turns = 0
		label.Reset()
		if mode != "unreviewed" {
			s.Clear()
		}
		_, err := graph.Collect(g.Run(ctx, input, graph.WithRunID("order"), graph.WithCheckpointInterval(interval)))
		if mode != "unreviewed" {
			var pause *graph.InterruptError
			if !errors.As(err, &pause) {
				b.Fatalf("expected a pending decision, got %v", err)
			}
			if s.measure {
				startWrites, startBytes = s.writes, s.bytes
			}
			_, err = graph.Collect(g.Resume(ctx, "order", graph.WithCheckpointInterval(interval),
				graph.WithApproval(pause.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
		}
		if err != nil || label.CallCount() != n || turns != 2 {
			b.Fatalf("got %d calls and %d turns, error %v", label.CallCount(), turns, err)
		}
	}
	run()
	s.measure = false
	if s.writes-startWrites > 5 {
		b.Fatalf("review needed %d writes after approval", s.writes-startWrites)
	}
	b.ReportAllocs()
	for b.Loop() {
		run()
	}
	b.ReportMetric(float64(startWrites), "start-writes/op")
	b.ReportMetric(float64(s.writes-startWrites), "resume-writes/op")
	b.ReportMetric(float64(s.bytes-startBytes), "resume-B/op")
	b.ReportMetric(float64(s.largest), "max-B/snapshot")
}
