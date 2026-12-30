package viz

import (
	"context"
	"errors"
	"iter"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/stretchr/testify/require"
)

func TestSuiteOutcomes(t *testing.T) {
	s, err := NewServer(Config{EventBufferSize: 1})
	require.NoError(t, err)
	go s.wsHub.Run()
	defer s.wsHub.Stop()
	suite := &TestSuite{ID: "suite", GraphID: "graph"}
	var ended bool
	m := &mockRunnable{executeFunc: func(ctx context.Context, in map[string]any, _ ...graph.RunOption) iter.Seq2[any, error] {
		return func(yield func(any, error) bool) {
			defer func() { ended = true }()
			if !yield(map[string]any{"result": "first"}, nil) {
				return
			}
			switch in["mode"] {
			case "error":
				yield(nil, errors.New("private reason"))
			case "wait":
				yield(nil, &graph.WaitError{Until: time.Now().Add(time.Hour)})
			case "pause":
				yield(nil, &graph.InterruptError{})
			case "timeout":
				<-ctx.Done()
				yield(nil, ctx.Err())
			default:
				yield(map[string]any{"result": "last"}, nil)
			}
		}
	}}
	require.NoError(t, s.Register("graph", m))
	for _, tc := range []struct {
		name   string
		status RunStatus
	}{
		{"error", StatusFailed}, {"wait", StatusWaiting}, {"pause", StatusPaused}, {"timeout", StatusFailed}, {"complete", StatusCompleted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ended = false
			test := TestCase{Name: tc.name, Input: map[string]any{"mode": tc.name}, Expected: map[string]any{"result": "last"}}
			if tc.name == "timeout" {
				test.Timeout = 100 * time.Millisecond
			}
			suite.Tests = []TestCase{test}
			report, err := s.testRunner.RunSuite(t.Context(), suite, TestRunRequest{Parallel: 2})
			require.NoError(t, err)
			require.True(t, ended)
			require.Len(t, report.Results, 1)
			result := report.Results[0]
			if tc.status == StatusCompleted {
				require.Equal(t, 1, report.Passed)
				require.Equal(t, test.Expected, result.Actual)
			} else {
				require.Zero(t, report.Passed)
				require.Equal(t, 1, report.Errors)
				require.NotContains(t, result.ErrorMsg, "private")
			}
			run, err := s.eventStore.GetRun(result.RunID)
			require.NoError(t, err)
			require.Equal(t, tc.status, run.Status)
			require.Empty(t, s.activeRuns)
		})
	}
}
