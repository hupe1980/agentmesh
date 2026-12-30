package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/internal/answer"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
)

// Source identifies a passage supplied to the answer model. The same document
// can appear more than once. Resolve IDs only within the authorized corpus.
type Source struct {
	Number int    // One-based label in the evidence block.
	Rank   int    // One-based position in the final retriever output.
	ID     string // Opaque document ID, empty if the retriever supplied none.
}

// RAGAnswer pairs the final text with all passages supplied for this request.
// Membership describes model input. It cannot verify a claim or citation.
type RAGAnswer struct {
	Text    string
	Sources []Source
}

// AnswerWithSources runs a graph from [NewRAG] to completion without emitting
// previews. It returns a caller-owned list in prompt order, including passages
// the reply never cites. A selected ID must be valid UTF-8, at most 1024 bytes
// and contain no control characters. On error the entire result is zero.
//
// Use a single trusted RAG graph whose middleware preserves the run context,
// evidence and final answer. This function runs the graph before it can detect
// a missing or ambiguous selection. Use [graph.Graph.Run] for streaming.
func AnswerWithSources(ctx context.Context, g *graph.Graph, input []message.Message, opts ...graph.RunOption) (RAGAnswer, error) {
	if g == nil {
		return RAGAnswer{}, errors.New("agent/rag: missing graph")
	}
	if err := ctx.Err(); err != nil {
		return RAGAnswer{}, err
	}
	collector := &sourceCollector{}
	ctx = context.WithValue(ctx, sourceKey{}, collector)
	opts = append(slices.Clip(opts), graph.WithCommittedOnly())
	var reply message.Message
	count := 0
	for msg, err := range g.Run(ctx, input, opts...) {
		if err != nil {
			return RAGAnswer{}, err
		}
		reply = msg
		count++
	}
	if err := ctx.Err(); err != nil {
		return RAGAnswer{}, err
	}
	if count != 1 {
		return RAGAnswer{}, fmt.Errorf("agent/rag: expected one reply, got %d: %w", count, model.ErrNoResponse)
	}
	text, ok := answer.Text(reply)
	if !ok {
		return RAGAnswer{}, model.ErrNoResponse
	}

	collector.mu.Lock()
	defer collector.mu.Unlock()
	if collector.selections != 1 {
		return RAGAnswer{}, errSelection
	}
	answer := RAGAnswer{Text: text, Sources: collector.sources}
	collector.sources = nil
	return answer, nil
}

type sourceKey struct{}

var errSelection = errors.New("agent/rag: expected a single source selection from NewRAG")

// A context can reach multiple retrieval nodes in a composed graph. Refuse
// ambiguous runs even if middleware drops the second node's error.
type sourceCollector struct {
	mu         sync.Mutex
	selections int
	sources    []Source
}

func (c *sourceCollector) record(sources []Source) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.selections++
	if c.selections != 1 {
		return errSelection
	}
	c.sources = sources
	return nil
}

func sourceEntry(number, rank int, id string) (Source, error) {
	if len(id) > 1024 || !utf8.ValidString(id) || strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return Source{}, fmt.Errorf("agent/rag: invalid source ID at rank %d (expected UTF-8 up to 1024 bytes without control characters)", rank)
	}
	return Source{Number: number, Rank: rank, ID: strings.Clone(id)}, nil
}
