package integration_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"strings"
	"testing"

	an "github.com/anthropics/anthropic-sdk-go"
	ao "github.com/anthropics/anthropic-sdk-go/option"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"
	br "github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	bed "github.com/hupe1980/agentmesh/model/amazonbedrock"
	ant "github.com/hupe1980/agentmesh/model/anthropic"
	"github.com/hupe1980/agentmesh/model/gemini"
	"github.com/hupe1980/agentmesh/model/langchaingo"
	mw "github.com/hupe1980/agentmesh/model/middleware"
	"github.com/hupe1980/agentmesh/model/ollama"
	op "github.com/hupe1980/agentmesh/model/openai"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	oa "github.com/openai/openai-go/v2"
	oo "github.com/openai/openai-go/v2/option"
	"github.com/tmc/langchaingo/llms"
	"google.golang.org/genai"
)

// The HTTP fixtures run through the repository's existing SDKs. No transport
// can reach a remote host. Gemini and LangChainGo use the client interfaces.
type finishFixture struct {
	provider, reason string
	stream, action   bool
	calls            int
	ship             *testutil.MockTool
}

func (f *finishFixture) model() (model.Model, error) {
	switch f.provider {
	case "openai":
		c := oa.NewClient(oo.WithAPIKey("fixture"), oo.WithHTTPClient(f), oo.WithMaxRetries(0))
		return op.NewModelFromClient(&c)
	case "anthropic":
		c := an.NewClient(ao.WithAPIKey("fixture"), ao.WithHTTPClient(f), ao.WithMaxRetries(0))
		wrapper, err := ant.NewClientWrapper(&c)
		if err != nil {
			return nil, err
		}
		return ant.NewModelFromClient(wrapper), nil
	case "bedrock":
		c := br.New(br.Options{Region: "us-east-1", Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "fixture", SecretAccessKey: "fixture"}, nil
		}), HTTPClient: f, Retryer: aws.NopRetryer{}})
		return bed.NewModel(c), nil
	case "gemini":
		return gemini.NewModelFromClient(f)
	case "langchaingo":
		return langchaingo.NewModel(lcFinishFixture{f})
	default:
		return ollama.NewModel(ollama.WithBaseURL("http://fixture.invalid"), ollama.WithHTTPClient(&http.Client{Transport: f})), nil
	}
}

func finishReason(provider, code string, action bool) string {
	switch code {
	case "valid":
		switch provider {
		case "anthropic", "bedrock":
			if action {
				return "tool_use"
			}
			return "end_turn"
		case "gemini":
			return "STOP"
		case "ollama":
			return "stop"
		default:
			if action {
				return "tool_calls"
			}
			return "stop"
		}
	case "limit":
		switch provider {
		case "anthropic", "bedrock":
			return "max_tokens"
		case "gemini":
			return "MAX_TOKENS"
		default:
			return "length"
		}
	case "filtered":
		switch provider {
		case "anthropic":
			return "refusal"
		case "bedrock":
			return "guardrail_intervened"
		case "gemini":
			return "SAFETY"
		default:
			return "content_filter"
		}
	case "missing":
		return ""
	case "mismatch":
		return finishReason(provider, "valid", !action)
	default:
		return code
	}
}

// Only a real effect causes a new scripted answer. An automatic retry of
// the same generation receives the same original finish signal.
func (f *finishFixture) next() (string, string, bool) {
	f.calls++
	if f.ship.CallCount() > 0 {
		return finishReason(f.provider, "valid", false), "done", false
	}
	return finishReason(f.provider, f.reason, f.action), "partial", f.action
}

func (f *finishFixture) Do(req *http.Request) (*http.Response, error) { return f.RoundTrip(req) }
func (f *finishFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	reason, text, action := f.next()
	ct := "application/json"
	body := ""
	switch f.provider {
	case "openai":
		msg := fmt.Sprintf(`"content":%q`, text)
		if action {
			msg = `"tool_calls":[{"index":0,"id":"one","type":"function","function":{"name":"ship","arguments":"{}"}}]`
		}
		tag := fmt.Sprintf(`,"finish_reason":%q`, reason)
		if reason == "" {
			tag = ""
		}
		key := "message"
		if f.stream {
			key = "delta"
		}
		body = fmt.Sprintf(`{"choices":[{"index":0,%q:{"role":"assistant",%s}%s}]}`, key, msg, tag)
		if f.stream {
			ct = "text/event-stream"
			body = "data: " + body + "\n\ndata: [DONE]\n\n"
		}
	case "anthropic":
		block := fmt.Sprintf(`{"type":"text","text":%q}`, text)
		if action {
			block = `{"type":"tool_use","id":"one","name":"ship","input":{}}`
		}
		stop := fmt.Sprintf(`"stop_reason":%q`, reason)
		if reason == "" {
			stop = `"stop_reason":null`
		}
		body = fmt.Sprintf(`{"type":"message","role":"assistant","content":[%s],%s}`, block, stop)
		if f.stream {
			ct = "text/event-stream"
			body = anthropicEvents(action, block, stop, text)
		}
	case "bedrock":
		block := fmt.Sprintf(`{"text":%q}`, text)
		if action {
			block = `{"toolUse":{"toolUseId":"one","name":"ship","input":{}}}`
		}
		stop := fmt.Sprintf(`"stopReason":%q`, reason)
		if reason == "" {
			stop = `"stopReason":null`
		}
		body = fmt.Sprintf(`{"output":{"message":{"role":"assistant","content":[%s]}},%s,"usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2},"metrics":{"latencyMs":1}}`, block, stop)
		if f.stream {
			ct = "application/vnd.amazon.eventstream"
			body = bedrockEvents(action, stop, text)
		}
	case "ollama":
		msg := fmt.Sprintf(`"content":%q`, text)
		if action {
			msg = `"tool_calls":[{"id":"one","function":{"name":"ship","arguments":{}}}]`
		}
		stop := fmt.Sprintf(`,"done_reason":%q`, reason)
		if reason == "" {
			stop = ""
		}
		if f.stream {
			ct = "application/x-ndjson"
			body = fmt.Sprintf(`{"message":{"role":"assistant",%s},"done":false}`, msg) + "\n" + fmt.Sprintf(`{"message":{"role":"assistant"},"done":true%s}`, stop) + "\n"
		} else {
			body = fmt.Sprintf(`{"message":{"role":"assistant",%s},"done":true%s}`, msg, stop)
		}
	}
	return &http.Response{Request: req, StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func anthropicEvents(action bool, block, stop, text string) string {
	var buf strings.Builder
	emit := func(kind, fields string) {
		fmt.Fprintf(&buf, "event: %s\ndata: {\"type\":%q%s}\n\n", kind, kind, fields)
	}
	emit("message_start", `,"message":{"role":"assistant","content":[]}`)
	delta := fmt.Sprintf(`{"type":"text_delta","text":%q}`, text)
	if action {
		delta = `{"type":"input_json_delta","partial_json":"{}"}`
	} else {
		block = `{"type":"text","text":""}`
	}
	emit("content_block_start", `,"index":0,"content_block":`+block)
	emit("content_block_delta", `,"index":0,"delta":`+delta)
	emit("content_block_stop", `,"index":0`)
	emit("message_delta", `,"delta":{`+stop+`},"usage":{"output_tokens":4}`)
	emit("message_stop", "")
	return buf.String()
}

func bedrockEvents(action bool, stop, text string) string {
	var buf bytes.Buffer
	enc := eventstream.NewEncoder()
	emit := func(name, payload string) {
		headers := eventstream.Headers{}
		headers.Set(":message-type", eventstream.StringValue("event"))
		headers.Set(":event-type", eventstream.StringValue(name))
		headers.Set(":content-type", eventstream.StringValue("application/json"))
		if err := enc.Encode(&buf, eventstream.Message{Headers: headers, Payload: []byte(payload)}); err != nil {
			panic(err)
		}
	}
	emit("messageStart", `{"role":"assistant"}`)
	if action {
		emit("contentBlockStart", `{"contentBlockIndex":0,"start":{"toolUse":{"toolUseId":"one","name":"ship"}}}`)
		emit("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"toolUse":{"input":"{}"}}}`)
	} else {
		emit("contentBlockDelta", fmt.Sprintf(`{"contentBlockIndex":0,"delta":{"text":%q}}`, text))
	}
	emit("contentBlockStop", `{"contentBlockIndex":0}`)
	emit("messageStop", "{"+stop+"}")
	return buf.String()
}

func (f *finishFixture) GenerateContent(context.Context, string, []*genai.Content, *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	reason, text, action := f.next()
	part := &genai.Part{Text: text}
	if action {
		part = &genai.Part{FunctionCall: &genai.FunctionCall{ID: "one", Name: "ship", Args: map[string]any{}}}
	}
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{FinishReason: genai.FinishReason(reason), Content: &genai.Content{Parts: []*genai.Part{part}}}}}, nil
}

func (f *finishFixture) GenerateContentStream(ctx context.Context, n string, c []*genai.Content, o *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
	return func(yield func(*genai.GenerateContentResponse, error) bool) { yield(f.GenerateContent(ctx, n, c, o)) }
}

type lcFinishFixture struct{ *finishFixture }

func (f lcFinishFixture) Call(context.Context, string, ...llms.CallOption) (string, error) {
	panic("unexpected legacy Call")
}

func (f lcFinishFixture) GenerateContent(context.Context, []llms.MessageContent, ...llms.CallOption) (*llms.ContentResponse, error) {
	reason, text, action := f.next()
	c := &llms.ContentChoice{Content: text, StopReason: reason}
	if action {
		c.Content = ""
		c.ToolCalls = []llms.ToolCall{{ID: "one", Type: "function", FunctionCall: &llms.FunctionCall{Name: "ship", Arguments: "{}"}}}
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{c}}, nil
}

func TestProviderTerminalMatrix(t *testing.T) { terminalMatrix(t, false) }
func TestTerminalReview(t *testing.T)         { terminalMatrix(t, true) }
func terminalMatrix(t *testing.T, reviewed bool) {
	for _, provider := range []string{"openai", "anthropic", "bedrock", "gemini", "ollama", "langchaingo"} {
		for _, stream := range []bool{false, true} {
			for _, reason := range []string{"valid", "limit", "missing", "mismatch", "unknown", "filtered"} {
				if reason == "mismatch" && (provider == "gemini" || provider == "ollama") || reason == "filtered" && provider == "ollama" {
					continue
				}
				for _, action := range []bool{false, true} {
					if reviewed && !action {
						continue
					}
					f := &finishFixture{provider: provider, stream: stream, reason: reason, action: action, ship: testutil.NewToolBuilder("ship").WithResult("ok").Build()}
					mdl, err := f.model()
					if err != nil {
						t.Fatal(err)
					}
					grants := 0
					opts := []agent.ReActOption{agent.WithStreaming(stream), agent.WithTools(f.ship), agent.WithModelMiddleware(mw.NewRetryMiddleware(mw.WithInitialBackoff(0)))}
					if reviewed {
						opts = append(opts, agent.WithToolReview(agent.ToolReview{Store: checkpoint.NewInMemoryCheckpointer(), Workflow: checkpoint.Workflow{Name: "ship", Revision: 1}, Authorize: func(context.Context, tool.Call) (string, error) { grants++; return "tenant/v1", nil }}))
					}
					g, err := agent.NewReAct(mdl, opts...)
					if err != nil {
						t.Fatal(err)
					}
					out, err := graph.Collect(g.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("test")}, graph.WithRunID("order")))
					var pause *graph.InterruptError
					if reviewed && errors.As(err, &pause) {
						out, err = graph.Collect(g.Resume(t.Context(), "order", graph.WithApproval(pause.PauseID, "tool", &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "ops"})))
					}
					last := "-"
					if err == nil && len(out) > 0 {
						last = out[len(out)-1].String()
					}
					t.Logf("provider=%s stream=%t reason=%s action=%t reviewed=%t attempts=%d grants=%d receiver=%d last=%s err=%v", provider, stream, reason, action, reviewed, f.calls, grants, f.ship.CallCount(), last, err)
					accepted := reason == "valid" || reason == "missing" && !action && (provider == "langchaingo" || provider == "ollama")
					var incomplete *model.IncompleteResponseError
					if !accepted && (!errors.As(err, &incomplete) || !errors.Is(err, model.ErrNoResponse) || strings.Contains(err.Error(), "unknown")) {
						t.Errorf("%s/%s: expected safe rejection, got %v", provider, reason, err)
					}
					wantAttempts, wantShip, wantGrants, wantLast := 1, 0, 0, "-"
					if accepted {
						wantAttempts, wantLast = 1, "partial"
						if action {
							wantAttempts, wantShip, wantLast = 2, 1, "done"
							if reviewed {
								wantGrants = 2
							}
						}
					}
					if (err == nil) != accepted || f.calls != wantAttempts || f.ship.CallCount() != wantShip || grants != wantGrants || last != wantLast {
						t.Errorf("unexpected outcome for %s/%t/%s/%t/%t", provider, stream, reason, action, reviewed)
					}
				}
			}
		}
	}
}
