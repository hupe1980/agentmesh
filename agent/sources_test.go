package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestAnswerWithSources(t *testing.T) {
	input := []message.Message{message.NewHumanMessageFromText("question")}
	docs := []retrieval.Document{
		{ID: "one", PageContent: "東京"},
		{ID: "invalid\n", PageContent: " "},
		{PageContent: strings.Repeat("x", 100)},
		{PageContent: "\xff"},
		{PageContent: "<>&"}, // fits before JSON escaping only
		{ID: "six", PageContent: "é\""},
	}
	want := evidenceHeader + "[1] \"東京\"\n[2] \"é\\\"\"\n" + evidenceFooter
	for _, size := range []int{len(want), len(want) - 1} {
		rec := testutil.NewConversationRecorder()
		mdl := testutil.NewModelBuilder().WithResponse("[2] and [99]").WithRecorder(rec).Build()
		rag, err := NewRAG(mdl, &mockRetriever{docs: docs}, WithGroundingMode(GroundingCitation), WithEvidenceLimits(2, size))
		require.NoError(t, err)
		got, err := AnswerWithSources(t.Context(), rag, input)
		require.NoError(t, err)
		require.Equal(t, "[2] and [99]", got.Text)
		require.Equal(t, 1, rec.RequestCount())
		if size == len(want) {
			require.Equal(t, want, rec.LastRequest().Messages[0].String())
			require.Equal(t, []Source{{Number: 1, Rank: 1, ID: "one"}, {Number: 2, Rank: 6, ID: "six"}}, got.Sources)
		} else {
			require.Equal(t, []Source{{Number: 1, Rank: 1, ID: "one"}}, got.Sources)
		}
	}
	t.Run("limit, missing and repeated IDs", func(t *testing.T) {
		id := strings.Repeat("é", 512)
		candidates := make([]retrieval.Document, 1000)
		for i := range candidates {
			candidates[i] = retrieval.Document{ID: id, PageContent: "same"}
		}
		candidates[1].ID = ""
		candidates[3].ID = "ignored\n"
		rag, err := NewRAG(&testutil.MockModel{}, &mockRetriever{docs: candidates}, WithEvidenceLimits(3, 4096))
		require.NoError(t, err)
		got, err := AnswerWithSources(t.Context(), rag, input)
		require.NoError(t, err)
		require.Equal(t, []Source{{Number: 1, Rank: 1, ID: id}, {Number: 2, Rank: 2}, {Number: 3, Rank: 3, ID: id}}, got.Sources)
	})
	t.Run("invalid IDs apply only to selected sources", func(t *testing.T) {
		for _, bad := range []string{"private\n", "private\u0085", "private\xff", "private" + strings.Repeat("é", 509)} {
			rec := testutil.NewConversationRecorder()
			mdl := testutil.NewModelBuilder().WithRecorder(rec).Build()
			rag, err := NewRAG(mdl, &mockRetriever{docs: []retrieval.Document{{ID: bad, PageContent: "text"}}})
			require.NoError(t, err)
			got, err := AnswerWithSources(t.Context(), rag, input)
			require.ErrorContains(t, err, "source ID")
			require.NotContains(t, err.Error(), "private")
			require.Zero(t, got)
			require.Zero(t, rec.RequestCount())
			_, err = graph.Last(rag.Run(t.Context(), input))
			require.NoError(t, err)
		}
	})
	t.Run("empty retrieval", func(t *testing.T) {
		for _, mode := range []GroundingMode{GroundingGuided, GroundingNone, GroundingCitation, GroundingStrict} {
			rag, err := NewRAG(&testutil.MockModel{}, &mockRetriever{}, WithGroundingMode(mode))
			require.NoError(t, err)
			got, err := AnswerWithSources(t.Context(), rag, input)
			if mode == GroundingGuided || mode == GroundingNone {
				require.NoError(t, err)
				require.NotEmpty(t, got.Text)
				require.Equal(t, []Source{}, got.Sources)
			} else {
				require.ErrorIs(t, err, ErrNoEvidence)
				require.Zero(t, got)
			}
		}
	})
	t.Run("schema retry uses one selection", func(t *testing.T) {
		rec := testutil.NewConversationRecorder()
		mdl := testutil.NewModelBuilder().WithRecorder(rec).WithStructuredOutput(true).
			WithResponses("{}", `{"ok":true}`).Build()
		output, err := schema.NewOutputSchema("example", struct {
			OK bool `json:"ok" jsonschema:"required"`
		}{}, schema.WithValidationPolicy(schema.ValidationWithRetry(1)))
		require.NoError(t, err)
		searches := 0
		rag, err := NewRAG(mdl, retrieval.RetrieverFunc(func(context.Context, string) ([]retrieval.Document, error) {
			searches++
			return docs[:1], nil
		}), WithOutputSchema(&output))
		require.NoError(t, err)
		got, err := AnswerWithSources(t.Context(), rag, input)
		require.NoError(t, err)
		require.JSONEq(t, `{"ok":true}`, got.Text)
		require.Equal(t, []Source{{Number: 1, Rank: 1, ID: "one"}}, got.Sources)
		require.Equal(t, 1, searches)
		require.Equal(t, 2, rec.RequestCount())
		require.Equal(t, rec.Requests()[0].Messages[0].String(), rec.Requests()[1].Messages[0].String())
	})
}

func TestAnswerWithSourcesCompletion(t *testing.T) {
	input := []message.Message{message.NewHumanMessageFromText("question")}
	r := &mockRetriever{docs: []retrieval.Document{{ID: "kept", PageContent: "text"}}}
	final := message.NewAIMessageFromText("done")
	streamErr := errors.New("provider failed")
	tool := message.NewAIMessageFromText("tool request")
	tool.ToolCalls = []message.ToolCall{{ID: "call", Name: "lookup", Arguments: "{}"}}
	for _, tc := range []struct {
		name  string
		reply message.Message
		want  error
	}{
		{"success", final, nil},
		{"early error", nil, streamErr},
		{"late error", final, streamErr},
		{"cancelled", final, context.Canceled},
		{"preview only", nil, model.ErrNoResponse},
		{"human", message.NewHumanMessageFromText("wrong role"), model.ErrNoResponse},
		{"blank", message.NewAIMessageFromText(" "), model.ErrNoResponse},
		{"binary", message.NewAIMessage(message.Parts{message.FilePart{Name: "image"}}), model.ErrNoResponse},
		{"malformed", message.NewAIMessageFromText("\xff"), model.ErrNoResponse},
		{"tool", tool, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			mdl := &testutil.MockModel{GenerateFunc: func(context.Context, *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					if !yield(&model.Response{Partial: true, Message: message.NewAIMessageFromText("preview")}, nil) {
						return
					}
					if tc.reply != nil && !yield(&model.Response{Message: tc.reply}, nil) {
						return
					}
					switch tc.want {
					case streamErr:
						yield(nil, streamErr)
					case context.Canceled:
						cancel()
					}
				}
			}}
			rag, err := NewRAG(mdl, r, WithStreaming(true))
			require.NoError(t, err)
			got, err := AnswerWithSources(ctx, rag, input)
			if tc.name == "success" {
				require.NoError(t, err)
				require.Equal(t, RAGAnswer{Text: "done", Sources: []Source{{Number: 1, Rank: 1, ID: "kept"}}}, got)
				output, err := graph.Collect(rag.Run(ctx, input))
				require.NoError(t, err)
				require.Len(t, output, 2)
				require.Equal(t, message.TypeAIChunk, output[0].Type())
				return
			}
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
			require.Zero(t, got)
		})
	}
}

func TestAnswerWithSourcesRunBoundary(t *testing.T) {
	input := []message.Message{message.NewHumanMessageFromText("question")}
	failure := errors.New("run failed after reply")
	for _, name := range []string{"no selection", "multiple selections", "no answer", "extra answer", "final error"} {
		t.Run(name, func(t *testing.T) {
			mw := func(next graph.RunFunc) graph.RunFunc {
				return func(ctx context.Context, in []message.Message) iter.Seq2[message.Message, error] {
					return func(yield func(message.Message, error) bool) {
						if name == "no selection" {
							yield(message.NewAIMessageFromText("unrelated"), nil)
							return
						}
						if name == "multiple selections" {
							if _, err := graph.Last(next(ctx, in)); err != nil {
								yield(nil, err)
								return
							}
						}
						msg, err := graph.Last(next(ctx, in))
						if name == "no answer" || !yield(msg, err) {
							return
						}
						switch name {
						case "extra answer":
							yield(msg, nil)
						case "final error":
							yield(nil, failure)
						}
					}
				}
			}
			rag, err := NewRAG(&testutil.MockModel{}, &mockRetriever{docs: []retrieval.Document{{PageContent: "text"}}}, WithRunMiddleware(mw))
			require.NoError(t, err)
			got, err := AnswerWithSources(t.Context(), rag, input)
			require.Error(t, err)
			if name == "final error" {
				require.ErrorIs(t, err, failure)
			}
			require.Zero(t, got)
		})
	}
}

func BenchmarkAnswerSources(b *testing.B) {
	for _, n := range []int{1, 8, 32} {
		for _, mode := range []string{"ordinary", "sources"} {
			b.Run(fmt.Sprintf("%d/%s", n, mode), func(b *testing.B) {
				docs := make([]retrieval.Document, n)
				for i := range docs {
					docs[i] = retrieval.Document{ID: fmt.Sprintf("doc-%02d", i), PageContent: strings.Repeat("x", 1024)}
				}
				var searches, calls, requestBytes int64
				retriever := retrieval.RetrieverFunc(func(context.Context, string) ([]retrieval.Document, error) {
					searches++
					return docs, nil
				})
				mdl := testutil.NewModelBuilder().WithResponse("ok").Build()
				generate := mdl.GenerateFunc
				mdl.GenerateFunc = func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
					calls++
					if calls == 1 {
						requestBytes = int64(len(req.Instructions))
						for _, msg := range req.Messages {
							requestBytes += int64(len(msg.String()))
						}
					}
					return generate(ctx, req)
				}
				rag, err := NewRAG(mdl, retriever, WithEvidenceLimits(32, 65536))
				require.NoError(b, err)
				input := []message.Message{message.NewHumanMessageFromText("question")}
				b.ReportAllocs()
				for b.Loop() {
					if mode == "sources" {
						got, err := AnswerWithSources(b.Context(), rag, input)
						if err != nil || got.Text != "ok" || len(got.Sources) != n {
							b.Fatalf("answer failed: %v", err)
						}
					} else {
						got, err := graph.Last(rag.Run(b.Context(), input))
						if err != nil || got.String() != "ok" {
							b.Fatalf("answer failed: %v", err)
						}
					}
				}
				require.EqualValues(b, b.N, calls)
				require.EqualValues(b, b.N, searches)
				b.ReportMetric(float64(calls)/float64(b.N), "calls/op")
				b.ReportMetric(float64(searches)/float64(b.N), "searches/op")
				b.ReportMetric(float64(requestBytes), "prompt-B/op")
			})
		}
	}
}

func TestAnswerWithSourcesEscapes(t *testing.T) {
	// Compare against the original per-passage JSON representation at a
	// two-digit label boundary and with both escaped and multibyte content.
	docs := make([]retrieval.Document, 10)
	want := evidenceHeader
	for i := range docs {
		docs[i].PageContent = "東京\"\n[777]\t\x00<&>\u2028\u2029\\"
		quoted, err := json.Marshal(docs[i].PageContent)
		require.NoError(t, err)
		want += fmt.Sprintf("[%d] %s\n", i+1, quoted)
	}
	want += evidenceFooter
	for _, size := range []int{len(want), len(want) - 1} {
		rec := testutil.NewConversationRecorder()
		mdl := testutil.NewModelBuilder().WithRecorder(rec).Build()
		rag, err := NewRAG(mdl, &mockRetriever{docs: docs}, WithEvidenceLimits(10, size))
		require.NoError(t, err)
		got, err := AnswerWithSources(t.Context(), rag, []message.Message{message.NewHumanMessageFromText("question")})
		require.NoError(t, err)
		if size == len(want) {
			require.Equal(t, want, rec.LastRequest().Messages[0].String())
			require.Len(t, got.Sources, 10)
		} else {
			require.Len(t, got.Sources, 9)
		}
	}
}
