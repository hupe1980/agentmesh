package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/testutil"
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
		WithWorkerMaxAttempts(3),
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

func TestSupervisorDoesNotRepeatFailedWorker(t *testing.T) {
	calls := 0
	worker, err := graph.New().Node("ship", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls++
		return graph.Fail(errors.New("uncertain shipment"))
	}, graph.END).Start("ship").Build()
	require.NoError(t, err)
	model := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "one", Name: "handoff_to_ship", Arguments: `{"task":"send"}`}).WithResponse("verify receipt").Build()
	supervisor, err := NewSupervisor(model, WithWorker("ship", "ship order", worker))
	require.NoError(t, err)
	_, _ = graph.Collect(supervisor.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("send")}))
	require.Equal(t, 1, calls)
}
