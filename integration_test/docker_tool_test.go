package integration_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/tool/docker"
	"github.com/stretchr/testify/require"
)

const dockerFixture = "alpine:3.24"

// Fetch a missing fixture outside the per-call timeout. Every subsequent
// execution uses the same local image and runs without a network.
func localRunner(t *testing.T) *docker.Runner {
	t.Helper()
	if testing.Short() {
		t.Skip("requires Docker")
	}
	r, err := docker.NewRunner()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, r.Close()) })
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	present, err := r.ImageExists(ctx, dockerFixture)
	require.NoError(t, err)
	if !present {
		res, err := r.Run(ctx, docker.Config{Image: dockerFixture, PullImage: true, Command: []string{"true"}})
		require.NoError(t, err)
		require.Zero(t, res.ExitCode)
	}
	return r
}

func TestDockerTool_LogRetrievalAfterContainerCompletion(t *testing.T) {
	localRunner(t)
	cases := []struct {
		name    string
		command []string
		want    string
		runs    int
	}{
		{"ShortLivedContainer", []string{"echo", "Hello from Docker"}, "Hello from Docker\n", 1},
		{"MediumLivedContainer", []string{"sleep", "2"}, "", 1},
		{"InstantExitContainer", []string{"true"}, "", 1},
		{"RapidSequentialExecutions", []string{"echo", "test"}, "test\n", 10},
		{"ContainerWithNonZeroExit", []string{"false"}, "\n[exit code]: 1", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool, err := docker.NewTool("test_docker", dockerFixture, docker.WithAllowedCommands(tc.command))
			require.NoError(t, err)
			defer tool.Close()
			args, err := json.Marshal(docker.Args{Command: tc.command})
			require.NoError(t, err)
			for range tc.runs {
				result, err := tool.Call(t.Context(), string(args))
				require.NoError(t, err)
				require.Equal(t, tc.want, result)
			}
		})
	}
}

func TestDockerRunner_DirectUse(t *testing.T) {
	r := localRunner(t)
	res, err := r.Run(t.Context(), docker.Config{Image: dockerFixture, Command: []string{"sh", "-c", "echo out; echo err >&2; exit 7"}, Timeout: 30 * time.Second})
	require.NoError(t, err)
	require.Equal(t, 7, res.ExitCode)
	require.Equal(t, "out\n", string(res.Stdout))
	require.Equal(t, "err\n", string(res.Stderr))
}
