package loader_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/loader"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/memory"
	local "github.com/hupe1980/agentmesh/vectorstore/vecgo"
	"github.com/stretchr/testify/require"
)

type enumerable interface {
	vectorstore.VectorStore
	ScanNamespace(context.Context, string) ([]vectorstore.Document, error)
}

func TestIndexRevisionRanges(t *testing.T) {
	const part = "Hüte 🎩 · Mail within 14 days. Store within 30 days.\r\n"
	src := loader.Revision{ID: "rev", Text: part + strings.Repeat(" ", 64) + part + strings.Repeat("😃", 40)}
	var want []loader.Passage
	for _, batch := range []int{1, 16} {
		for _, engine := range []string{"memory", "vecgo"} {
			t.Run(engine, func(t *testing.T) {
				dir := t.TempDir()
				open := func() enumerable {
					if engine == "memory" {
						return memory.New()
					}
					s, err := local.Open(t.Context(), dir, 16)
					require.NoError(t, err)
					return s
				}
				s := open()
				result, err := loader.IndexRevision(t.Context(), vectorstore.NewEmbeddingStore(s, embedding.NewSimpleEmbedder(16)), src, loader.IndexOptions{Namespace: "next", ChunkBytes: 64, BatchSize: batch})
				require.NoError(t, err)
				if want == nil {
					want = result
				} else {
					require.Equal(t, want, result)
				}
				if engine == "vecgo" {
					require.NoError(t, s.Close())
					s = open()
				}
				defer s.Close()
				rows, err := s.ScanNamespace(t.Context(), "next")
				require.NoError(t, err)
				require.Len(t, rows, len(result))
				seen := map[string]string{}
				for _, d := range rows {
					require.Empty(t, d.Metadata)
					seen[d.ID] = d.Content
				}
				end := 0
				for _, p := range result {
					b := src.Text[p.Start:p.End]
					require.GreaterOrEqual(t, p.Start, end)
					require.Empty(t, strings.TrimSpace(src.Text[end:p.Start]))
					require.True(t, utf8.ValidString(b))
					require.LessOrEqual(t, len(b), 64)
					require.Equal(t, b, seen[p.ID])
					end = p.End
				}
				require.Equal(t, len(src.Text), end)
				require.Equal(t, part, seen[result[0].ID])
				require.Equal(t, part, seen[result[1].ID])
			})
		}
	}
}

type brokenEmbedder struct {
	embedding.Embedder
	vectors [][]float32
	calls   int
	cancel  context.CancelFunc
}

func (e *brokenEmbedder) EmbedBatch(context.Context, []string) ([][]float32, error) {
	e.calls++
	if e.cancel != nil {
		e.cancel()
	}
	return e.vectors, nil
}

func TestIndexRevisionVectors(t *testing.T) {
	e := &brokenEmbedder{Embedder: embedding.NewSimpleEmbedder(2)}
	s := memory.New()
	dst := vectorstore.NewEmbeddingStore(s, e)
	src := loader.Revision{ID: "v1", Text: "private"}
	opts := loader.IndexOptions{Namespace: "next", ChunkBytes: 64, BatchSize: 1}
	for _, o := range []loader.IndexOptions{{}, {Namespace: "next", ChunkBytes: 64}, {Namespace: "next", ChunkBytes: 1, BatchSize: 1}, {Namespace: "next", ChunkBytes: 64, BatchSize: 129}} {
		_, err := loader.IndexRevision(t.Context(), dst, src, o)
		require.Error(t, err)
	}
	for _, text := range []string{"\xff", " ", strings.Repeat("a", 4096*64+1), strings.Repeat("x", 4<<20+1)} {
		_, err := loader.IndexRevision(t.Context(), dst, loader.Revision{ID: "ok", Text: text}, opts)
		require.Error(t, err)
	}
	for _, bad := range []*vectorstore.EmbeddingStore{nil, {}, vectorstore.NewEmbeddingStore(s, (*brokenEmbedder)(nil))} {
		_, err := loader.IndexRevision(t.Context(), bad, src, opts)
		require.Error(t, err)
	}
	require.Zero(t, e.calls)
	for _, v := range [][][]float32{nil, {{1, 2}, {1, 2}}, {{0, 0}}, {{1}}, {{1, float32(math.NaN())}}, {{1, float32(math.Inf(1))}}} {
		e.vectors = v
		manifest, err := loader.IndexRevision(t.Context(), dst, src, opts)
		require.Error(t, err)
		require.Nil(t, manifest)
		require.NotContains(t, err.Error(), "private")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.cancel = cancel
	e.vectors = [][]float32{{1, 2}}
	_, err := loader.IndexRevision(ctx, dst, src, opts)
	require.ErrorIs(t, err, context.Canceled)
	got, err := s.ScanNamespace(t.Context(), "next")
	require.NoError(t, err)
	require.Empty(t, got)
}

type failWrite struct {
	vectorstore.VectorStore
	calls int
}

func (f *failWrite) Add(ctx context.Context, d []vectorstore.Document, opts ...func(*vectorstore.AddOptions)) error {
	f.calls++
	if f.calls == 2 {
		return errors.New("private")
	}
	return f.VectorStore.Add(ctx, d, opts...)
}

func TestIndexRevisionStage(t *testing.T) {
	ctx := t.Context()
	s := memory.New()
	e := embedding.NewSimpleEmbedder(8)
	stage := &failWrite{VectorStore: s}
	opts := loader.IndexOptions{Namespace: "old", ChunkBytes: 64, BatchSize: 1}
	rev := loader.Revision{ID: "r", Text: strings.Repeat("t", 192)}
	write := func(dst vectorstore.VectorStore) ([]loader.Passage, error) {
		return loader.IndexRevision(ctx, vectorstore.NewEmbeddingStore(dst, e), rev, opts)
	}
	old, err := write(s)
	require.NoError(t, err)
	opts.Namespace = "staged"
	m, err := write(stage)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private")
	require.Nil(t, m)
	require.Equal(t, 2, stage.calls)
	rows, err := s.ScanNamespace(ctx, "staged")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	rows, err = s.ScanNamespace(ctx, "old")
	require.NoError(t, err)
	require.Len(t, rows, 3)
	opts.Namespace = "fresh"
	m, err = write(s)
	require.NoError(t, err)
	require.Equal(t, old, m)
}
