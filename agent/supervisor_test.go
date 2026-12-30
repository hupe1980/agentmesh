package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

func TestNewSupervisor_Basic(t *testing.T) {
	// Create mock workers
	worker1, _ := createMockWorker("math expert")
	worker2, _ := createMockWorker("code expert")

	mockModel := testutil.NewModelBuilder().
		WithResponse("supervisor response").
		Build()

	supervisor, err := NewSupervisor(
		mockModel,
		WithWorker("math", "Math expert", worker1),
		WithWorker("code", "Code expert", worker2),
		WithMaxIterations(5),
	)

	if err != nil {
		t.Fatalf("Failed to create supervisor: %v", err)
	}

	if supervisor == nil {
		t.Fatal("Expected supervisor to be created")
	}
}

func TestNewSupervisor_NoWorkers(t *testing.T) {
	mockModel := testutil.NewModelBuilder().
		WithResponse("response").
		Build()

	_, err := NewSupervisor(mockModel)

	if err == nil {
		t.Error("Expected error when creating supervisor with no workers")
	}
}

func TestNewSupervisor_NilWorkerAgent(t *testing.T) {
	mockModel := testutil.NewModelBuilder().
		WithResponse("response").
		Build()

	_, err := NewSupervisor(
		mockModel,
		WithWorker("math", "Math expert", nil),
	)

	if err == nil {
		t.Error("Expected error when worker has nil agent")
	}
}

func TestNewSupervisor(t *testing.T) {
	worker1, _ := createMockWorker("math expert")
	worker2, _ := createMockWorker("code expert")

	mockModel := testutil.NewModelBuilder().
		WithResponse("supervisor response").
		Build()

	supervisor, err := NewSupervisor(
		mockModel,
		WithWorker("math", "Math expert", worker1),
		WithWorker("code", "Code expert", worker2),
		WithInstructions("Custom supervisor prompt"),
		WithMaxIterations(15),
	)

	if err != nil {
		t.Fatalf("Failed to create supervisor with options: %v", err)
	}

	if supervisor == nil {
		t.Fatal("Expected supervisor to be created with custom prompt")
	}
}

func TestGenerateDefaultSupervisorInstructions(t *testing.T) {
	workers := []WorkerAgent{
		{Name: "math", Description: "Expert in mathematics"},
		{Name: "history", Description: "Expert in history"},
	}

	instructions := generateDefaultSupervisorInstructions(workers)

	if instructions == "" {
		t.Error("Generated instructions are empty")
	}

	// Check that instructions mention both workers
	if len(instructions) < 50 {
		t.Error("Generated instructions seem too short")
	}
}

// createMockWorker creates a simple mock worker agent for testing
func createMockWorker(expertise string) (*graph.Graph, error) {
	mockModel := testutil.NewModelBuilder().
		WithResponse("worker response: " + expertise).
		Build()

	return NewReAct(mockModel, WithMaxIterations(1))
}

func TestSupervisorHandoff(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fault error
	}{
		{"uncertain", tool.ErrOutcomeUnknown},
		{"denied", graph.ErrApprovalRejected},
		{"reconcile", graph.ErrReconciliationRequired},
		{"closed", graph.ErrReviewClosed},
		{"pause", &graph.InterruptError{PauseID: "child"}},
		{"deadline", context.DeadlineExceeded},
		{"ordinary", errors.New("worker failed")},
		{"preview", tool.ErrInvalidAgentResult},
		{"literal", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			starts := 0
			worker, err := graph.New().Node("ship", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
				starts++
				s.Stream(message.NewAIMessageChunk("draft"))
				if tc.name == "preview" {
					return graph.To(graph.END)
				}
				if tc.fault != nil {
					return graph.Fail(tc.fault)
				}
				return graph.Reply(message.NewAIMessageFromText("failed")).End()
			}, graph.END).Start("ship").Build()
			require.NoError(t, err)
			rec := testutil.NewConversationRecorder()
			model := testutil.NewModelBuilder().WithRecorder(rec).WithToolCalls(message.ToolCall{ID: "one", Name: "handoff_to_ship", Arguments: `{"task":"send"}`}).WithResponse("verify receipt").Build()
			supervisor, err := NewSupervisor(model, WithWorker("ship", "ship order", worker))
			require.NoError(t, err)
			replies, err := graph.Collect(supervisor.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}))
			require.Equal(t, 1, starts)
			if tc.fault != nil {
				require.ErrorIs(t, err, tc.fault)
				rec.AssertRequestCount(t, 1)
				return
			}
			require.NoError(t, err)
			rec.AssertRequestCount(t, 2)
			require.Equal(t, "failed", replies[1].String())
		})
	}
}

func TestSupervisorBatchLimits(t *testing.T) {
	starts := 0
	worker, err := graph.New().Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
		starts++
		return graph.Reply(message.NewAIMessageFromText("ok")).End()
	}, graph.END).Start("ship").Build()
	require.NoError(t, err)
	model := testutil.NewModelBuilder().WithToolCalls(
		message.ToolCall{ID: "one", Name: "handoff_to_ship", Arguments: `{"task":"send"}`},
		message.ToolCall{ID: "two", Name: "handoff_to_ship", Arguments: `{"task":"send"}`},
	).Build()
	g, err := NewSupervisor(model, WithWorker("ship", "ship order", worker), WithToolBatchLimits(1, 1024))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}))
	var exceeded *ToolBatchLimitError
	require.ErrorAs(t, err, &exceeded)
	require.Equal(t, "calls", exceeded.Dimension)
	require.Zero(t, starts)
}
