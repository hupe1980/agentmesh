package memory

import (
	"container/heap"
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/internal/memoryrecord"
	"github.com/hupe1980/agentmesh/vectorstore"
)

// RecentMessages returns up to k owned records without embeddings, newest first.
// Use only with a nonempty, authorized namespace written by memory.VectorMemory.
// Every record must carry that session's marker and a valid message timestamp.
// This scans the whole namespace but only retains k candidates. A positive k
// is required. For filtered recall use memory.VectorMemory.Recall.
func (s *Store) RecentMessages(ctx context.Context, session string, k int) ([]vectorstore.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if k <= 0 || session == "" || !utf8.ValidString(session) {
		return nil, fmt.Errorf("%w: expected a session and positive recent count", ErrInvalidInput)
	}
	s.mu.RLock()
	docs, err := newest(ctx, s.collections[session].docs, session, k)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	slices.SortFunc(docs, memoryrecord.NewestFirst)
	return cloneResults(ctx, docs, false)
}

func newest(ctx context.Context, docs map[string]vectorstore.Document, session string, k int) ([]vectorstore.Document, error) {
	hits := make(recentHeap, 0, min(k, len(docs)))
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := memoryrecord.Validate(&doc, session); err != nil {
			return nil, err
		}
		if len(hits) < k {
			hits = append(hits, doc)
			if len(hits) == k && k < len(docs) {
				heap.Init(&hits)
			}
		} else if memoryrecord.Compare(hits[0], doc) < 0 {
			hits[0] = doc
			heap.Fix(&hits, 0)
		}
	}
	return hits, nil
}

// The oldest candidate is the first to be replaced.
type recentHeap []vectorstore.Document

func (h recentHeap) Len() int           { return len(h) }
func (h recentHeap) Less(i, j int) bool { return memoryrecord.Compare(h[i], h[j]) < 0 }
func (h recentHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *recentHeap) Push(x any)        { *h = append(*h, x.(vectorstore.Document)) }
func (h *recentHeap) Pop() any {
	last := len(*h) - 1
	item := (*h)[last]
	(*h)[last] = vectorstore.Document{}
	*h = (*h)[:last]
	return item
}
