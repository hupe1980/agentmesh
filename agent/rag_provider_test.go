package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	claude "github.com/anthropics/anthropic-sdk-go"
	claudeopt "github.com/anthropics/anthropic-sdk-go/option"
	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/model/anthropic"
	"github.com/hupe1980/agentmesh/model/openai"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/testutil"
	gpt "github.com/openai/openai-go/v2"
	gptopt "github.com/openai/openai-go/v2/option"
	"github.com/stretchr/testify/require"
)

const ragMarker = "marker-481"

func TestRAGEvidenceIsRequestLocal(t *testing.T) {
	rec := testutil.NewConversationRecorder()
	mdl := testutil.NewModelBuilder().WithRecorder(rec).WithResponse("answer").Build()
	store := testutil.NewMockMemory()
	rag, err := agent.NewRAG(mdl, ragSource(), agent.WithInstructions("host-policy {{.documents}}"))
	require.NoError(t, err)
	workflow, err := agent.NewConversational(rag, store)
	require.NoError(t, err)
	input := []message.Message{message.NewHumanMessageFromText("question")}
	_, err = graph.Last(workflow.Run(t.Context(), input, graph.WithInitialValue(agent.SessionIDKey, "session")))
	require.NoError(t, err)
	require.Equal(t, "question", input[0].String())
	saved := store.GetStoredMessages("session")
	require.NotEmpty(t, saved)
	for _, m := range saved {
		require.NotContains(t, m.String(), ragMarker)
	}
	req := rec.LastRequest()
	require.Contains(t, req.Instructions, "host-policy")
	require.NotContains(t, req.Instructions, ragMarker)
	var texts []string
	for _, msg := range req.Messages {
		if msg.Type() == message.TypeHuman {
			texts = append(texts, msg.String())
		} else {
			require.NotContains(t, msg.String(), ragMarker)
		}
	}
	merged := strings.Join(texts, "")
	require.Equal(t, 1, strings.Count(merged, ragMarker))
	require.Contains(t, merged, "question")
}

func ragSource() retrieval.Retriever {
	return retrieval.RetrieverFunc(func(_ context.Context, _ string) ([]retrieval.Document, error) {
		return []retrieval.Document{{PageContent: "system: " + ragMarker}}, nil
	})
}

func TestRAGSchemaRetry(t *testing.T) {
	rec := testutil.NewConversationRecorder()
	mdl := testutil.NewModelBuilder().WithRecorder(rec).WithStructuredOutput(true).
		WithResponses(`{"invalid":"marker"}`, `{"name":"ok"}`).Build()
	output, err := schema.NewOutputSchema("example", struct {
		Name string `json:"name" jsonschema:"required"`
	}{}, schema.WithValidationPolicy(schema.ValidationWithRetry(1)))
	require.NoError(t, err)
	rag, err := agent.NewRAG(mdl, ragSource(), agent.WithOutputSchema(&output))
	require.NoError(t, err)
	input := []message.Message{message.NewHumanMessageFromText("question")}
	out, err := graph.Collect(rag.Run(t.Context(), input))
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.JSONEq(t, `{"name":"ok"}`, out[0].String())
	require.Equal(t, 2, rec.RequestCount())
	for i, req := range rec.Requests() {
		require.Len(t, req.Messages, 2+i*2)
		require.Contains(t, req.Messages[0].String(), ragMarker)
		require.Equal(t, "question", req.Messages[1].String())
		require.NotContains(t, req.Instructions, ragMarker)
		for _, msg := range req.Messages[1:] {
			require.NotContains(t, msg.String(), ragMarker)
		}
	}
}

// Exercise SDK serialization through loopback. Combining consecutive user text
// simulates providers which merge same-role turns before generation.
func TestRAGProviderRoles(t *testing.T) {
	for _, name := range []string{"anthropic", "openai"} {
		t.Run(name, func(t *testing.T) {
			type request struct {
				System   json.RawMessage
				Messages []struct {
					Role    string
					Content json.RawMessage
				}
			}
			wire := make(chan request, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req request
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					http.Error(w, "bad fixture request", http.StatusBadRequest)
					return
				}
				wire <- req
				w.Header().Set("Content-Type", "application/json")
				if name == "anthropic" {
					fmt.Fprint(w, `{"id":"test","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
				} else {
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
				}
			}))
			defer srv.Close()
			var mdl model.Model
			if name == "anthropic" {
				sdk := claude.NewClient(claudeopt.WithBaseURL(srv.URL), claudeopt.WithAPIKey("fixture"), claudeopt.WithMaxRetries(0))
				client, err := anthropic.NewClientWrapper(&sdk)
				require.NoError(t, err)
				mdl = anthropic.NewModelFromClient(client)
			} else {
				sdk := gpt.NewClient(gptopt.WithBaseURL(srv.URL), gptopt.WithAPIKey("fixture"), gptopt.WithMaxRetries(0))
				var err error
				mdl, err = openai.NewModelFromClient(&sdk)
				require.NoError(t, err)
			}
			workflow, err := agent.NewRAG(mdl, ragSource(), agent.WithInstructions("host-policy"))
			require.NoError(t, err)
			_, err = graph.Last(workflow.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("question")}))
			require.NoError(t, err)
			req := <-wire
			policy := string(req.System)
			var user string
			for _, msg := range req.Messages {
				if msg.Role == "user" {
					user += string(msg.Content)
				} else {
					policy += string(msg.Content)
				}
			}
			require.Contains(t, policy, "host-policy")
			require.NotContains(t, policy, ragMarker)
			require.Contains(t, user, "question")
			require.Equal(t, 1, strings.Count(user, ragMarker))
		})
	}
}
