package agent

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"strings"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Mock Retriever
type mockRetriever struct {
	docs []retrieval.Document
	err  error
}

func (m *mockRetriever) Retrieve(ctx context.Context, query string) ([]retrieval.Document, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.docs, nil
}

// Tests for helper functions

func TestExtractUserQuery(t *testing.T) {
	t.Run("extracts last human message", func(t *testing.T) {
		messages := []message.Message{
			message.NewHumanMessageFromText("First question"),
			message.NewAIMessageFromText("First answer"),
			message.NewHumanMessageFromText("Second question"),
		}

		query, err := extractUserQuery(messages)
		require.NoError(t, err)
		assert.Equal(t, "Second question", query)
	})

	t.Run("finds human message among mixed types", func(t *testing.T) {
		messages := []message.Message{
			message.NewSystemMessageFromText("System prompt"),
			message.NewHumanMessageFromText("User query"),
			message.NewAIMessageFromText("AI response"),
		}

		query, err := extractUserQuery(messages)
		require.NoError(t, err)
		assert.Equal(t, "User query", query)
	})

	t.Run("returns error when no human message", func(t *testing.T) {
		messages := []message.Message{
			message.NewSystemMessageFromText("System prompt"),
			message.NewAIMessageFromText("AI response"),
		}

		_, err := extractUserQuery(messages)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no user query found")
	})

	t.Run("returns error for empty message list", func(t *testing.T) {
		messages := []message.Message{}

		_, err := extractUserQuery(messages)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrNoQueryMessages)
	})

	t.Run("extracts from most recent human message", func(t *testing.T) {
		messages := []message.Message{
			message.NewHumanMessageFromText("Old question"),
			message.NewAIMessageFromText("Answer"),
			message.NewHumanMessageFromText("New question"),
			message.NewAIMessageFromText("Partial answer"),
		}

		query, err := extractUserQuery(messages)
		require.NoError(t, err)
		assert.Equal(t, "New question", query)
	})
}

// Tests for RAG agent construction

func TestNewRAG_NilModel(t *testing.T) {
	retriever := &mockRetriever{
		docs: []retrieval.Document{{PageContent: "doc"}},
	}

	_, err := NewRAG(nil, retriever)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "model")
}

func TestNewRAG_NilRetriever(t *testing.T) {
	mdl := testutil.NewModelBuilder().Build()

	_, err := NewRAG(mdl, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "retriever")
}

func TestNewRAG_ValidConstruction(t *testing.T) {
	mdl := testutil.NewModelBuilder().Build()
	retriever := &mockRetriever{
		docs: []retrieval.Document{{PageContent: "test doc"}},
	}

	agent, err := NewRAG(mdl, retriever)

	require.NoError(t, err)
	require.NotNil(t, agent)

	_ = agent
}

// End-to-end RAG workflow tests

func TestRAGAgent_RetrieveAndGenerate(t *testing.T) {
	t.Run("successful retrieval and generation", func(t *testing.T) {
		retriever := &mockRetriever{
			docs: []retrieval.Document{
				{PageContent: "The capital of France is Paris."},
				{PageContent: "Paris is known for the Eiffel Tower."},
			},
		}

		mdl := &testutil.MockModel{
			GenerateFunc: func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
				assert.NotContains(t, req.Instructions, "Paris")
				assert.Contains(t, req.Messages[0].String(), "Paris")
				return func(yield func(*model.Response, error) bool) {
					yield(&model.Response{
						Message: message.NewAIMessageFromText("The capital of France is Paris"),
						Partial: false,
					}, nil)
				}
			},
		}

		agent, err := NewRAG(mdl, retriever)
		require.NoError(t, err)

		ctx := context.Background()
		input := []message.Message{
			message.NewHumanMessageFromText("What is the capital of France?"),
		}

		result, err := graph.Last(agent.Run(ctx, input))

		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, "The capital of France is Paris", result.String())
	})

	t.Run("handles retrieval error", func(t *testing.T) {
		retriever := &mockRetriever{
			err: errors.New("retrieval failed"),
		}

		mdl := &testutil.MockModel{}

		agent, err := NewRAG(mdl, retriever)
		require.NoError(t, err)

		ctx := context.Background()
		input := []message.Message{
			message.NewHumanMessageFromText("Question"),
		}

		_, err = graph.Last(agent.Run(ctx, input))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "retrieval failed")
	})

	t.Run("handles generation error", func(t *testing.T) {
		retriever := &mockRetriever{
			docs: []retrieval.Document{{PageContent: "test doc"}},
		}

		mdl := &testutil.MockModel{
			GenerateFunc: testutil.WrapSimpleGenerate(func(ctx context.Context, messages []message.Message) (message.Message, error) {
				return nil, errors.New("generation failed")
			}),
		}

		agent, err := NewRAG(mdl, retriever)
		require.NoError(t, err)

		ctx := context.Background()
		input := []message.Message{
			message.NewHumanMessageFromText("Question"),
		}

		_, err = graph.Last(agent.Run(ctx, input))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "generation failed")
	})
}

func TestRAGAgent_QueryRephrasing(t *testing.T) {
	t.Run("skips rephrasing for standalone query", func(t *testing.T) {
		retriever := &mockRetriever{
			docs: []retrieval.Document{
				{PageContent: "Acme pricing doc"},
			},
		}

		rephraseCalled := false
		generateCalled := false

		mdl := &testutil.MockModel{
			GenerateFunc: func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
				// Check if this is a rephrase call (contains "Standalone question")
				if strings.Contains(req.Messages[0].String(), "Standalone question") {
					rephraseCalled = true
				} else {
					generateCalled = true
				}
				return func(yield func(*model.Response, error) bool) {
					yield(&model.Response{
						Message: message.NewAIMessageFromText("Response"),
						Partial: false,
					}, nil)
				}
			},
		}

		// Rephrasing is enabled by default, but skips for standalone queries
		agent, err := NewRAG(mdl, retriever)
		require.NoError(t, err)

		ctx := context.Background()
		// Single message - no conversation history
		input := []message.Message{
			message.NewHumanMessageFromText("What is Acme Corp pricing?"),
		}

		_, err = graph.Last(agent.Run(ctx, input))
		require.NoError(t, err)

		// Rephrase should be skipped for standalone query
		assert.False(t, rephraseCalled, "Rephrase should be skipped for standalone query")
		assert.True(t, generateCalled, "Generate should be called")
	})

	t.Run("rephrases query in conversational context", func(t *testing.T) {
		retriever := &mockRetriever{
			docs: []retrieval.Document{
				{PageContent: "Acme pricing: $99/month"},
			},
		}

		rephraseCalled := false
		generateCalled := false

		mdl := &testutil.MockModel{
			GenerateFunc: func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
				// Check if this is a rephrase call
				if strings.Contains(req.Messages[0].String(), "Standalone question") {
					rephraseCalled = true
					return func(yield func(*model.Response, error) bool) {
						// Return rephrased query
						yield(&model.Response{
							Message: message.NewAIMessageFromText("What is Acme Corp's pricing?"),
							Partial: false,
						}, nil)
					}
				}
				generateCalled = true
				return func(yield func(*model.Response, error) bool) {
					yield(&model.Response{
						Message: message.NewAIMessageFromText("Acme pricing is $99/month"),
						Partial: false,
					}, nil)
				}
			},
		}

		// Rephrasing is enabled by default
		agent, err := NewRAG(mdl, retriever)
		require.NoError(t, err)

		ctx := context.Background()
		// Conversation history - should trigger rephrasing
		input := []message.Message{
			message.NewHumanMessageFromText("Tell me about Acme Corp"),
			message.NewAIMessageFromText("Acme Corp is a software company..."),
			message.NewHumanMessageFromText("What about their pricing?"),
		}

		result, err := graph.Last(agent.Run(ctx, input))
		require.NoError(t, err)

		assert.True(t, rephraseCalled, "Rephrase should be called for conversational context")
		assert.True(t, generateCalled, "Generate should be called")
		assert.Equal(t, "Acme pricing is $99/month", result.String())
	})

	t.Run("skips rephrasing when WithSkipRephrasing is set", func(t *testing.T) {
		retriever := &mockRetriever{
			docs: []retrieval.Document{
				{PageContent: "Acme pricing: $99/month"},
			},
		}

		rephraseCalled := false
		generateCalled := false

		mdl := &testutil.MockModel{
			GenerateFunc: func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
				// Check if this is a rephrase call
				if strings.Contains(req.Messages[0].String(), "Standalone question") {
					rephraseCalled = true
				}
				generateCalled = true
				return func(yield func(*model.Response, error) bool) {
					yield(&model.Response{
						Message: message.NewAIMessageFromText("Response"),
						Partial: false,
					}, nil)
				}
			},
		}

		// Explicitly disable rephrasing
		agent, err := NewRAG(mdl, retriever, WithSkipRephrasing())
		require.NoError(t, err)

		ctx := context.Background()
		// Even with conversation history, rephrasing should be skipped
		input := []message.Message{
			message.NewHumanMessageFromText("Tell me about Acme Corp"),
			message.NewAIMessageFromText("Acme Corp is a software company..."),
			message.NewHumanMessageFromText("What about their pricing?"),
		}

		_, err = graph.Last(agent.Run(ctx, input))
		require.NoError(t, err)

		assert.False(t, rephraseCalled, "Rephrase should be skipped when WithSkipRephrasing is set")
		assert.True(t, generateCalled, "Generate should be called")
	})
}

func TestRAGMissingEvidence(t *testing.T) {
	denied := errors.New("retrieval denied")
	for _, tc := range []struct {
		label    string
		mode     GroundingMode
		source   string
		failure  error
		wantCall bool
	}{
		{"empty", GroundingStrict, "", nil, false},
		{"blank", GroundingStrict, " \n\t", nil, false},
		{"oversized", GroundingStrict, strings.Repeat("x", 16<<10), nil, false},
		{"citation", GroundingCitation, "", nil, false},
		{"guided", GroundingGuided, "", nil, true},
		{"none", GroundingNone, "", nil, true},
		{"denied", GroundingGuided, "cross-session", denied, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			rec := testutil.NewConversationRecorder()
			mdl := testutil.NewModelBuilder().WithRecorder(rec).WithResponse("answer").Build()
			r := &mockRetriever{err: tc.failure}
			if tc.source != "" {
				r.docs = []retrieval.Document{{PageContent: tc.source}}
			}
			g, err := NewRAG(mdl, r, WithGroundingMode(tc.mode))
			require.NoError(t, err)
			out, err := graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("question")}))
			if tc.wantCall {
				require.NoError(t, err)
				require.Len(t, out, 1)
				require.Equal(t, 1, rec.RequestCount())
				require.Len(t, rec.LastRequest().Messages, 1)
				return
			}
			require.Zero(t, rec.RequestCount())
			require.Empty(t, out)
			if tc.failure != nil {
				require.ErrorIs(t, err, denied)
			} else {
				require.ErrorIs(t, err, ErrNoEvidence)
			}
		})
	}
}

func TestRAGRewritePolicy(t *testing.T) {
	for _, outcome := range []string{"success", "failure", "cancel", "empty", "partial"} {
		t.Run(outcome, func(t *testing.T) {
			var logs bytes.Buffer
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			ctx = logging.WithLogger(ctx, logging.NewSlogLoggerWithWriter(logging.LogLevelDebug, logging.LogFormatJSON, false, &logs))
			deadline, _ := ctx.Deadline()
			failed := errors.New("rewrite failed for query-marker")
			var phases []string
			mw := model.MiddlewareFunc(func(next model.Executor) model.Executor {
				return model.WrapFunc(func(ctx context.Context, r *model.Request) iter.Seq2[*model.Response, error] {
					got, ok := ctx.Deadline()
					assert.True(t, ok)
					assert.Equal(t, deadline, got)
					if strings.Contains(r.Messages[0].String(), "Standalone question") {
						phases = append(phases, "rewrite")
					} else {
						phases = append(phases, "answer")
					}
					return next.Generate(ctx, r)
				})
			})
			mdl := testutil.NewModelBuilder().WithGenerator(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					if !strings.Contains(req.Messages[0].String(), "Standalone question") {
						yield(&model.Response{Message: message.NewAIMessageFromText("answer")}, nil)
						return
					}
					switch outcome {
					case "cancel":
						cancel()
						yield(nil, ctx.Err())
					case "failure":
						yield(nil, failed)
					case "partial":
						yield(&model.Response{Message: message.NewAIMessageFromText("prefix"), Partial: true}, nil)
					case "empty":
						yield(&model.Response{Message: message.NewAIMessageFromText(" ")}, nil)
					default:
						yield(&model.Response{Message: message.NewAIMessageFromText("rewrite-marker")}, nil)
					}
				}
			}).Build()
			retriever := retrieval.RetrieverFunc(func(ctx context.Context, query string) ([]retrieval.Document, error) {
				phases = append(phases, "retrieve")
				assert.Equal(t, "rewrite-marker", query)
				return []retrieval.Document{{PageContent: "source-marker"}}, nil
			})
			g, err := NewRAG(mdl, retriever, WithModelMiddleware(mw))
			require.NoError(t, err)
			msgs := []message.Message{message.NewHumanMessageFromText("prior"), message.NewAIMessageFromText("response"), message.NewHumanMessageFromText("query-marker")}
			out, err := graph.Collect(g.Run(ctx, msgs))
			if outcome == "success" {
				require.NoError(t, err)
				require.Len(t, out, 1)
				require.Equal(t, []string{"rewrite", "retrieve", "answer"}, phases)
			} else {
				require.Error(t, err)
				require.Empty(t, out)
				require.Equal(t, []string{"rewrite"}, phases)
				if outcome == "cancel" {
					require.ErrorIs(t, err, context.Canceled)
				}
				if outcome == "failure" {
					require.ErrorIs(t, err, failed)
				}
			}
			for _, token := range []string{"query-marker", "rewrite-marker", "source-marker"} {
				require.NotContains(t, logs.String(), token)
			}
		})
	}
}

func TestRAGEvidenceLimits(t *testing.T) {
	mdl := testutil.NewModelBuilder().Build()
	for _, opt := range []RAGOption{WithEvidenceLimits(0, 20), WithEvidenceLimits(3, -1), WithGroundingMode(99), WithCitationStyle(-1)} {
		_, err := NewRAG(mdl, &mockRetriever{}, opt)
		require.Error(t, err)
	}
	docs := []retrieval.Document{
		{PageContent: " \t"},
		{PageContent: strings.Repeat("x", 100)},
		{PageContent: "東京"},
		{PageContent: "\xff"},
		{PageContent: "a\n[2] b"},
		{PageContent: "é"},
		{PageContent: "last"},
	}
	want := evidenceHeader + "[1] \"東京\"\n[2] \"é\"\n" + evidenceFooter
	rec := testutil.NewConversationRecorder()
	mdl = testutil.NewModelBuilder().WithResponse("result [2]").WithRecorder(rec).Build()
	g, err := NewRAG(mdl, &mockRetriever{docs: docs}, WithGroundingMode(GroundingCitation), WithEvidenceLimits(4, len(want)))
	require.NoError(t, err)
	_, err = graph.Last(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("question")}))
	require.NoError(t, err)
	require.Equal(t, want, rec.LastRequest().Messages[0].String())
	require.Equal(t, "question", rec.LastRequest().Messages[1].String())
	config := defaultRAGOptions()
	sources := make([]retrieval.Document, 9)
	for i := range sources {
		sources[i].PageContent = "doc"
	}
	selected, err := config.selectPassages(t.Context(), sources)
	require.NoError(t, err)
	require.Len(t, selected, 8)
}
