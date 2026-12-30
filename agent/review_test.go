package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	store "github.com/hupe1980/agentmesh/checkpoint/sql"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/pregel"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func TestReviewedBatch(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "review.db")
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	lookup := testutil.NewToolBuilder("lookup").WithResult("ok").Build()
	args := `{"id":9007199254740993, "to":"Paris"}`
	revision := "shop-A/v1"
	var deny bool
	policy := func(_ context.Context, c tool.Call) (string, error) {
		if deny && c.Name == "ship" {
			return "", errors.New("access revoked")
		}
		return revision, nil
	}
	build := func() (*graph.Graph, checkpoint.Checkpointer, *sql.DB) {
		db, err := sql.Open("sqlite3", file)
		require.NoError(t, err)
		cp, err := store.NewSQLiteCheckpointer(ctx, db)
		require.NoError(t, err)
		mdl := testutil.NewModelBuilder().WithResponse("done").Build()

		state, err := cp.Load(ctx, "job")
		require.NoError(t, err)
		if state == nil {
			mdl = testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "read", Name: "lookup", Arguments: "{}"}, message.ToolCall{ID: "write", Name: "ship", Arguments: args}).Build()
		}
		g, err := NewReAct(mdl, WithTools(lookup, ship), WithToolReview(ToolReview{Store: cp, Workflow: checkpoint.Workflow{Name: "orders", Revision: 1}, Authorize: policy}))
		require.NoError(t, err)
		return g, cp, db
	}
	g, _, db := build()
	var pause *graph.InterruptError
	for msg, err := range g.Run(ctx, []message.Message{message.NewHumanMessageFromText("ship")}, graph.WithRunID("job")) {
		if err != nil {
			require.ErrorAs(t, err, &pause)
			break
		}
		if ai, ok := msg.(*message.AIMessage); ok {
			ai.ToolCalls[1].Arguments = "{}"
		}
	}
	require.NotNil(t, pause)
	require.NoError(t, db.Close())
	g, cp, db := build()
	defer db.Close()
	state, err := cp.Load(ctx, "job")
	require.NoError(t, err)
	calls, err := PendingToolCalls(state)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	require.Equal(t, args, calls[1].Arguments)
	calls[1].Arguments = "{}"
	approve := func(id string) error {
		_, err := graph.Collect(g.Resume(ctx, "job", graph.WithApproval(id, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
		return err
	}
	require.ErrorIs(t, approve("old"), graph.ErrStaleApproval)
	_, err = graph.Collect(g.Resume(ctx, "job", graph.WithResumeValue(pause.PauseID, "tool", graph.MessagesKeyName, nil)))
	require.ErrorIs(t, err, graph.ErrInvalidAnswer)
	deny = true
	require.ErrorContains(t, approve(pause.PauseID), "access revoked")
	deny = false
	revision = "shop-B/v1"
	require.ErrorIs(t, approve(pause.PauseID), ErrProposalChanged)
	revision = "shop-A/v1"
	old := ship.DescriptionValue
	ship.DescriptionValue = "changed"
	require.ErrorIs(t, approve(pause.PauseID), ErrProposalChanged)
	ship.DescriptionValue = old
	require.Zero(t, ship.CallCount())
	require.Zero(t, lookup.CallCount())
	require.NoError(t, approve(pause.PauseID))
	require.Equal(t, 1, lookup.CallCount())
	require.Equal(t, 1, ship.CallCount())
	require.Equal(t, args, ship.LastInput())
	require.ErrorIs(t, approve(pause.PauseID), graph.ErrStaleApproval)
	state, err = cp.Load(ctx, "job")
	require.NoError(t, err)
	_, err = PendingToolCalls(state)
	require.Error(t, err)
}

type unavailableReviewStore struct{ checkpoint.Checkpointer }

func (s unavailableReviewStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if cp.PauseID != "" {
		return errors.New("review store unavailable")
	}
	return s.Checkpointer.Save(ctx, cp)
}

func TestReviewSaveFailure(t *testing.T) {
	ctx := t.Context()
	action := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "first", Name: "ship", Arguments: "{}"}).Build()
	store := unavailableReviewStore{checkpoint.NewInMemoryCheckpointer()}
	g, err := NewReAct(mdl, WithTools(action), WithToolReview(ToolReview{
		Store: store, Workflow: checkpoint.Workflow{Name: "orders", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "account/v1", nil },
	}))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("ship")}, graph.WithRunID("job")))
	require.ErrorContains(t, err, "review store unavailable")
	_, err = graph.Collect(g.Resume(ctx, "job"))
	require.ErrorContains(t, err, "review store unavailable")
	require.Zero(t, action.CallCount())
}

func TestReviewedTurnBudget(t *testing.T) {
	ctx := t.Context()
	lookup := testutil.NewToolBuilder("lookup").WithResult("ok").Build()
	mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "read", Name: "lookup", Arguments: "{}"}).WithResponse("unexpected").Build()
	review := ToolReview{Store: checkpoint.NewInMemoryCheckpointer(), Workflow: checkpoint.Workflow{Name: "review", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { return "v1", nil }}
	g, err := NewReAct(mdl, WithTools(lookup), WithToolReview(review), WithMaxIterations(2))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("lookup")}, graph.WithRunID("job")))
	var pause *graph.InterruptError
	require.ErrorAs(t, err, &pause)
	out, err := graph.Collect(g.Resume(ctx, "job", graph.WithMaxIterations(30), graph.WithApproval(pause.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
	require.ErrorIs(t, err, pregel.ErrMaxIterationsExceeded)
	require.Len(t, out, 1)
	require.Equal(t, 1, lookup.CallCount())
}

type reviewStore struct {
	checkpoint.Checkpointer
	claimError, settlementError error
	ackLost                     bool
}

func (s reviewStore) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	var fail error
	if cp.Stop != nil && cp.Stop.Kind == checkpoint.StopReconcile {
		fail = s.claimError
		if cp.Stop.Statuses != nil {
			fail = s.settlementError
		}
	}
	if fail != nil && !s.ackLost {
		return fail
	}
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	return fail
}

func pauseReview(t *testing.T, review ToolReview, tools []tool.Tool, opts ...ReActOption) (*graph.Graph, string, *testutil.ConversationRecorder) {
	t.Helper()
	calls := make([]message.ToolCall, len(tools))
	for i, target := range tools {
		calls[i] = message.ToolCall{ID: target.Name() + "-1", Name: target.Name(), Arguments: "{}"}
	}
	rec := testutil.NewConversationRecorder()
	mdl := testutil.NewModelBuilder().WithRecorder(rec).WithToolCalls(calls...).WithResponse("done").Build()
	review.Workflow = checkpoint.Workflow{Name: "shipment", Revision: 1}
	if review.Authorize == nil {
		review.Authorize = func(context.Context, tool.Call) (string, error) { return "tenant/v1", nil }
	}
	g, err := NewReAct(mdl, append(opts, WithTools(tools...), WithToolReview(review))...)
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}, graph.WithRunID("order")))
	var paused *graph.InterruptError
	require.ErrorAs(t, err, &paused)
	return g, paused.PauseID, rec
}

func approveReview(ctx context.Context, g *graph.Graph, pauseID, user string) error {
	_, err := graph.Collect(g.Resume(ctx, "order", graph.WithApproval(pauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: user})))
	return err
}

func TestReviewAdmission(t *testing.T) {
	for _, mode := range []string{"direct", "middleware", "anonymous", "revoked", "drift", "preflight", "no capability", "skip node", "double forward", "changed batch", "revoked during middleware", "failed save", "lost acknowledgment"} {
		t.Run(mode, func(t *testing.T) {
			store := reviewStore{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
			fault := errors.New("admission unavailable")
			if mode == "failed save" || mode == "lost acknowledgment" {
				store.claimError = fault
				store.ackLost = mode == "lost acknowledgment"
			}
			reviewer := "operator"
			if mode == "anonymous" {
				reviewer = ""
			}
			var inReview, revoked bool
			policy := func(ctx context.Context, call tool.Call) (string, error) {
				if revoked {
					return "", fault
				}
				if inReview && call.Name == "ship" {
					switch mode {
					case "revoked":
						return "", fault
					case "drift":
						return "tenant/v2", nil
					}
				}
				return "tenant/v1", nil
			}
			first := testutil.NewToolBuilder("label").WithCall(func(ctx context.Context, _ string) (any, error) {
				head, err := store.Load(ctx, "order")
				if err != nil || head.Stop == nil || head.Stop.Kind != checkpoint.StopReconcile || head.HasPendingApprovals() {
					return nil, errors.New("tool called before confirmed admission")
				}
				return "ok", nil
			}).Build()
			last := testutil.NewToolBuilder("ship").WithResult("ok").Build()
			var opts []ReActOption
			switch mode {
			case "no capability", "skip node":
				opts = append(opts, WithNodeMiddleware(func(next graph.NodeFunc) graph.NodeFunc {
					return func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
						if scope.NodeName() == "tool" {
							if mode == "skip node" {
								return graph.To("model")
							}
							return next(context.Background(), scope)
						}
						return next(ctx, scope)
					}
				}))
			case "double forward", "middleware", "changed batch", "revoked during middleware":
				opts = append(opts, WithToolMiddleware(tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
					return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
						if mode == "changed batch" {
							calls[1].Arguments = `{"to":"elsewhere"}`
						}
						revoked = mode == "revoked during middleware"
						results, err := next.Execute(ctx, calls)
						if mode == "double forward" {
							_, _ = next.Execute(ctx, calls)
						}
						return results, err
					})
				})))
			}
			g, id, rec := pauseReview(t, ToolReview{Store: store, Authorize: policy}, []tool.Tool{first, last}, opts...)
			inReview = true
			if mode == "preflight" {
				last.SchemaValue = last.Definition()
				last.SchemaValue.Function.Parameters["required"] = []string{"input"}
			}
			err := approveReview(t.Context(), g, id, reviewer)
			head, loadErr := store.Load(t.Context(), "order")
			require.NoError(t, loadErr)
			switch mode {
			case "direct", "middleware":
				require.NoError(t, err)
				require.True(t, head.Finished)
				rec.AssertRequestCount(t, 2)
				require.Equal(t, 1, first.CallCount())
				require.Equal(t, 1, last.CallCount())
				return
			case "double forward":
				require.ErrorIs(t, err, ErrProposalChanged)
				require.Equal(t, 1, first.CallCount())
				require.Equal(t, 1, last.CallCount())
			case "lost acknowledgment":
				require.ErrorIs(t, err, fault)
				require.Zero(t, first.CallCount())
				require.Zero(t, last.CallCount())
			default:
				require.Error(t, err)
				if mode == "failed save" || mode == "revoked" || mode == "revoked during middleware" {
					require.ErrorIs(t, err, fault)
				}
				if mode == "drift" || mode == "changed batch" {
					require.ErrorIs(t, err, ErrProposalChanged)
				}
				require.Zero(t, first.CallCount())
				require.Zero(t, last.CallCount())
				require.Equal(t, id, head.PauseID)
				_, err = PendingToolCalls(head)
				require.NoError(t, err)
				rec.AssertRequestCount(t, 1)
				return
			}
			require.NotNil(t, head.Stop)
			require.Equal(t, id, head.Stop.PauseID)
			require.False(t, head.HasPendingApprovals())
			require.ErrorIs(t, approveReview(t.Context(), g, id, "operator"), graph.ErrStaleApproval)
			rec.AssertRequestCount(t, 1)
		})
	}
}

func TestReviewSettlementInvalidEvidence(t *testing.T) {
	store := checkpoint.NewInMemoryCheckpointer()
	ship := testutil.NewToolBuilder("ship").WithError(context.DeadlineExceeded).Build()
	g, id, _ := pauseReview(t, ToolReview{Store: store}, []tool.Tool{ship})
	pending, err := store.Load(t.Context(), "order")
	require.NoError(t, err)
	_, err = UnresolvedToolCalls(pending)
	require.Error(t, err)
	require.ErrorIs(t, approveReview(t.Context(), g, id, "ops"), tool.ErrOutcomeUnknown)
	for name, damage := range map[string]func(*checkpoint.Checkpoint){
		"wrong phase":    func(cp *checkpoint.Checkpoint) { cp.Stop.Phase = "after" },
		"unknown status": func(cp *checkpoint.Checkpoint) { cp.Stop.Statuses[0] = "ok" },
		"missing status": func(cp *checkpoint.Checkpoint) { cp.Stop.Statuses = []checkpoint.Outcome{} },
		"wrong count":    func(cp *checkpoint.Checkpoint) { cp.Stop.Statuses = nil; cp.Stop.Count++ },
		"changed recipient": func(cp *checkpoint.Checkpoint) {
			msgs := cp.State[graph.MessagesKeyName].([]message.Message)
			msgs[len(msgs)-1].(*message.AIMessage).ToolCalls[0].Arguments = `{"to":"elsewhere"}`
		},
	} {
		t.Run(name, func(t *testing.T) {
			cp, err := store.Load(t.Context(), "order")
			require.NoError(t, err)
			damage(cp)
			calls, err := UnresolvedToolCalls(cp)
			require.Error(t, err)
			require.Nil(t, calls)
		})
	}
}

func modelCalls(count int) []message.ToolCall {
	calls := make([]message.ToolCall, count)
	for i := range calls {
		calls[i] = message.ToolCall{ID: fmt.Sprint(i + 1), Name: "ship", Arguments: "{}"}
	}
	return calls
}

type batchSaveCounter struct {
	checkpoint.Checkpointer
	saves int
}

func (s *batchSaveCounter) Save(ctx context.Context, cp *checkpoint.Checkpoint) error {
	if err := s.Checkpointer.Save(ctx, cp); err != nil {
		return err
	}
	s.saves++
	return nil
}

func TestToolBatchLimits(t *testing.T) {
	exact := modelCalls(2)
	exact[0].Arguments = `{"to":"Zürich"}`
	bytes := len("1ship" + exact[0].Arguments + "2ship{}")
	exactBytes := modelCalls(1)
	exactBytes[0].ID = strings.Repeat("x", 65536-6)
	bigID := modelCalls(1)
	bigID[0].ID = strings.Repeat("x", 65536-5)
	for _, reviewed := range []bool{false, true} {
		for _, tc := range []struct {
			name               string
			calls              []message.ToolCall
			maxCalls, maxBytes int
			dimension          string
			limit              int
		}{
			{"exact", exact, 2, bytes, "", 0},
			{"default calls exact", modelCalls(32), 0, 0, "", 0},
			{"default bytes exact", exactBytes, 0, 0, "", 0},
			{"calls take precedence", modelCalls(33), 1, 1, "calls", 1},
			{"one extra call", exact, 1, bytes, "calls", 1},
			{"one extra byte", exact, 2, bytes - 1, "bytes", bytes - 1},
			{"default calls", modelCalls(33), 0, 0, "calls", 32},
			{"historical overload", modelCalls(129), 0, 0, "calls", 32},
			{"default bytes", bigID, 0, 0, "bytes", 65536},
			{"many names", modelCalls(9), 9, 62, "bytes", 62},
		} {
			t.Run(fmt.Sprintf("%s/reviewed=%t", tc.name, reviewed), func(t *testing.T) {
				t.Parallel()
				ctx := t.Context()
				ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
				store := &batchSaveCounter{Checkpointer: checkpoint.NewInMemoryCheckpointer()}
				grants, policies, wrappers := 0, 0, 0
				opts := []ReActOption{WithTools(ship), WithToolMiddleware(tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
					wrappers++
					return next
				}))}
				if tc.maxCalls != 0 {
					opts = append(opts, WithToolBatchLimits(tc.maxCalls, tc.maxBytes))
				}
				if reviewed {
					opts = append(opts, WithToolReview(ToolReview{Store: store, Workflow: checkpoint.Workflow{Name: "ship", Revision: 1},
						ValidateBatch: func(context.Context, []tool.Call) error { policies++; return nil },
						Authorize:     func(context.Context, tool.Call) (string, error) { grants++; return "tenant/v1", nil },
					}))
				}
				rec := testutil.NewConversationRecorder()
				model := testutil.NewModelBuilder().WithRecorder(rec).WithToolCalls(tc.calls...).WithResponse("done").Build()
				g, err := NewReAct(model, opts...)
				require.NoError(t, err)
				_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("test")}, graph.WithRunID("order")))
				if tc.dimension != "" {
					var exceeded *ToolBatchLimitError
					require.ErrorAs(t, err, &exceeded)
					require.Equal(t, tc.dimension, exceeded.Dimension)
					require.Equal(t, tc.limit, exceeded.Limit)
					require.NotContains(t, err.Error(), "Zürich")
					require.Zero(t, grants+policies+wrappers+ship.CallCount()+store.saves)
					rec.AssertRequestCount(t, 1)
					pending, err := store.ListPendingApprovals(ctx)
					require.NoError(t, err)
					require.Empty(t, pending)
					return
				}
				if reviewed {
					var paused *graph.InterruptError
					require.ErrorAs(t, err, &paused)
					err = approveReview(ctx, g, paused.PauseID, "ops")
					require.Equal(t, 2, policies)
					require.Equal(t, 2*len(tc.calls), grants)
					require.Equal(t, 8, store.saves) // Three saves before review and five on resume.
				}
				require.NoError(t, err)
				rec.AssertRequestCount(t, 2)
				require.Equal(t, 1, wrappers)
				require.Equal(t, len(tc.calls), ship.CallCount())
			})
		}
	}
}

func TestToolBatchLimitsResume(t *testing.T) {
	for _, tc := range []struct {
		count, bytes int
		dimension    string
	}{
		{1, 100, "calls"}, {3, 13, "bytes"},
	} {
		t.Run(tc.dimension, func(t *testing.T) {
			store := checkpoint.NewInMemoryCheckpointer()
			ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
			checks := 0
			build := func(count, size int) *graph.Graph {
				model := testutil.NewModelBuilder().WithToolCalls(modelCalls(2)...).WithResponse("done").Build()
				g, err := NewReAct(model, WithTools(ship), WithToolBatchLimits(count, size),
					WithToolReview(ToolReview{Store: store, Workflow: checkpoint.Workflow{Name: "ship", Revision: 1},
						ValidateBatch: func(context.Context, []tool.Call) error { checks++; return nil },
						Authorize:     func(context.Context, tool.Call) (string, error) { checks++; return "tenant/v1", nil },
					}), WithToolMiddleware(tool.MiddlewareFunc(func(next tool.Executor) tool.Executor { checks++; return next })))
				require.NoError(t, err)
				return g
			}
			g := build(2, 14)
			_, err := graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}, graph.WithRunID("order")))
			var pause *graph.InterruptError
			require.ErrorAs(t, err, &pause)
			require.Equal(t, 3, checks)
			err = approveReview(t.Context(), build(tc.count, tc.bytes), pause.PauseID, "ops")
			var exceeded *ToolBatchLimitError
			require.ErrorAs(t, err, &exceeded)
			require.Equal(t, tc.dimension, exceeded.Dimension)
			require.Equal(t, 3, checks)
			require.Zero(t, ship.CallCount())
			head, err := store.Load(t.Context(), "order")
			require.NoError(t, err)
			require.Equal(t, pause.PauseID, head.PauseID)
			require.NoError(t, approveReview(t.Context(), g, pause.PauseID, "ops"))
			require.Equal(t, 2, ship.CallCount())
		})
	}
}

func TestBatchPolicy(t *testing.T) {
	denied := errors.New("group denied")
	for _, mode := range []string{"duplicate intent", "revoked", "malformed last", "invalid identity", "detached"} {
		t.Run(mode, func(t *testing.T) {
			calls := modelCalls(2)
			calls[0].Arguments = `{"key":"a"}`
			calls[1].Arguments = `{"key":"b"}`
			switch mode {
			case "duplicate intent":
				calls[1].Arguments = `{"key":"a","destination":"elsewhere"}`
			case "malformed last":
				calls[1].Arguments = "{"
			case "invalid identity":
				calls[1].ID = "\xff"
			}
			store := checkpoint.NewInMemoryCheckpointer()
			checks, grants := 0, 0
			review := ToolReview{Store: store, Workflow: checkpoint.Workflow{Name: "ship", Revision: 1},
				ValidateBatch: func(_ context.Context, batch []tool.Call) error {
					checks++
					if batch[0].ID != "1" || batch[1].ID != "2" {
						return errors.New("wrong order")
					}
					var keys [2]struct {
						Key string `json:"key"`
					}
					for i, call := range batch {
						if err := json.Unmarshal([]byte(call.Arguments), &keys[i]); err != nil {
							return err
						}
					}
					if keys[0].Key == keys[1].Key || mode == "revoked" && checks == 2 {
						return denied
					}
					batch[0] = tool.Call{Name: "foreign"}
					return nil
				},
				Authorize: func(_ context.Context, c tool.Call) (string, error) {
					grants++
					if c.Name != "ship" {
						return "", errors.New("policy mutation leaked")
					}
					return "tenant/v1", nil
				},
			}
			ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
			rec := testutil.NewConversationRecorder()
			model := testutil.NewModelBuilder().WithRecorder(rec).WithToolCalls(calls...).WithResponse("done").Build()
			g, err := NewReAct(model, WithTools(ship), WithToolReview(review))
			require.NoError(t, err)
			_, err = graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}, graph.WithRunID("order")))
			if mode == "duplicate intent" || mode == "malformed last" || mode == "invalid identity" {
				require.Error(t, err)
				if mode == "duplicate intent" {
					require.ErrorIs(t, err, denied)
					require.Equal(t, 1, checks)
				} else {
					require.Zero(t, checks)
				}
				require.Zero(t, grants+ship.CallCount())
				rec.AssertRequestCount(t, 1)
				pending, err := store.ListPendingApprovals(t.Context())
				require.NoError(t, err)
				require.Empty(t, pending)
				return
			}
			var pause *graph.InterruptError
			require.ErrorAs(t, err, &pause)
			err = approveReview(t.Context(), g, pause.PauseID, "ops")
			require.Equal(t, 2, checks)
			if mode == "revoked" {
				require.ErrorIs(t, err, denied)
				require.Equal(t, 2, grants)
				require.Zero(t, ship.CallCount())
				rec.AssertRequestCount(t, 1)
				head, err := store.Load(t.Context(), "order")
				require.NoError(t, err)
				require.Equal(t, pause.PauseID, head.PauseID)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 4, grants)
			require.Equal(t, 2, ship.CallCount())
			require.Equal(t, calls[0].Arguments, ship.Invocations()[0].Input)
			require.Equal(t, calls[1].Arguments, ship.Invocations()[1].Input)
			rec.AssertRequestCount(t, 2)
		})
	}
}

func BenchmarkToolBatchLimits(b *testing.B) {
	limits := defaultToolBatchLimits()
	for _, n := range []int{1, 32, 33, 129} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			calls := modelCalls(n)
			b.ReportAllocs()
			for b.Loop() {
				if err := limits.check(calls); (err != nil) != (n > 32) {
					b.Fatalf("unexpected limit check for %d calls: %v", n, err)
				}
			}
		})
	}
}

type countedBody int

func (c *countedBody) MarshalJSON() ([]byte, error) { (*c)++; return []byte(`"public"`), nil }
func TestFrozenReceipt(t *testing.T) {
	for _, change := range []bool{false, true} {
		var body countedBody
		lookup := testutil.NewToolBuilder("get").WithCall(func(context.Context, string) (any, error) { return &body, nil }).Build()
		mw := tool.MiddlewareFunc(func(next tool.Executor) tool.Executor {
			return tool.WrapFunc(func(ctx context.Context, calls []tool.Call) ([]tool.ExecutionResult, error) {
				result, err := next.Execute(ctx, calls)
				require.NoError(t, err)
				require.Equal(t, `"public"`, result[0].Result)
				if change {
					result[0].Result = []int{1}
				}
				return result, nil
			})
		})
		fn, err := NewToolNodeFunc(WithToolExecutor(tool.NewSequentialExecutor(map[string]tool.Tool{"get": lookup})), WithToolNodeMiddleware(mw))
		require.NoError(t, err)
		ai := message.NewAIMessage(nil)
		ai.ToolCalls = []message.ToolCall{{ID: "a", Name: "get", Arguments: "{}"}}
		_, err = fn(t.Context(), createToolNodeTestScope(map[string]any{graph.MessagesKeyName: []message.Message{ai}}))
		require.EqualValues(t, 1, body)
		if change {
			var changed *ToolResultError
			require.ErrorAs(t, err, &changed)
			require.Equal(t, "changed", changed.Kind)
		} else {
			require.NoError(t, err)
		}
	}
}
