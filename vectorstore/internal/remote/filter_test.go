package remote

import (
	"testing"

	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/stretchr/testify/require"
)

func TestRemoteFilter(t *testing.T) {
	f := vectorstore.And(vectorstore.Eq("agentmeshScope", "other"), vectorstore.In("kind", "text", "code"))
	filter, err := Filter(f, Scope(""))
	require.NoError(t, err)
	require.ElementsMatch(t, []any{
		map[string]any{"agentmeshScope": map[string]any{"$eq": "am1"}},
		map[string]any{"m_agentmeshScope": map[string]any{"$eq": "other"}},
		map[string]any{"m_kind": map[string]any{"$in": []any{"text", "code"}}},
	}, filter["$and"])
	for _, bad := range []vectorstore.Filter{
		vectorstore.In("kind"), vectorstore.Eq("kind", map[string]any{"$ne": "x"}), vectorstore.Eq("id", int64(1<<53+1)),
	} {
		_, err = Filter(bad, Scope("a"))
		require.Error(t, err)
	}
}

func TestRemoteUserFields(t *testing.T) {
	const label = "agentmeshScope"
	doc := vectorstore.Document{Content: "A", Metadata: map[string]any{label: "other", "content": "B", "timestamp": false}}
	m, err := Metadata(doc, "am1")
	require.NoError(t, err)
	require.Equal(t, "am1", m[label])
	require.Equal(t, "A", m["content"])
	var got vectorstore.Document
	require.NoError(t, ReadMetadata(&got, m, "am1"))
	require.Equal(t, doc.Metadata, got.Metadata)
	require.Equal(t, doc.Content, got.Content)
	require.Error(t, ReadMetadata(&got, m, "am162"))
}
