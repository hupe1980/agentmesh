package main

import (
	"testing"

	"github.com/hupe1980/agentmesh/loader"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/stretchr/testify/require"
)

func TestVerifyPublication(t *testing.T) {
	parts := []loader.Passage{{ID: "R2.0.4", Start: 0, End: 4}}
	for _, bad := range [][]vectorstore.Document{nil, {{ID: "old", Content: "text"}}, {{ID: "R2.0.4", Content: "edit"}}, {{ID: "R2.0.4", Content: "text"}, {ID: "R2.0.4", Content: "text"}}} {
		_, err := verify("text", parts, bad)
		require.Error(t, err)
	}
	require.NoError(t, run(t.Context(), t.TempDir()))
}
