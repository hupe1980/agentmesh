// Package ollama connects an AgentMesh model to Ollama's native chat endpoint.
package ollama

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"os"
	"strings"

	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/model/internal/content"
	"github.com/hupe1980/agentmesh/model/internal/terminal"
	"github.com/hupe1980/agentmesh/tool"
)

const defaultHost = "http://127.0.0.1:11434"

// Options configures one model.
type Options struct {
	model, host            string
	client                 *http.Client
	temperature, topP      float64
	numPredict, topK, seed int
}

// Model supports streamed text and function calls.
type Model struct{ opts Options }

var _ model.Model = (*Model)(nil)

// NewModel uses OLLAMA_HOST or the local service on port 11434.
func NewModel(options ...func(*Options)) *Model {
	o := Options{model: "llama3.2", host: cmp.Or(os.Getenv("OLLAMA_HOST"), defaultHost), client: http.DefaultClient, temperature: 0.7, numPredict: -1, topK: 40, topP: 0.9, seed: -1}
	for _, option := range options {
		option(&o)
	}
	if !strings.Contains(o.host, "://") {
		o.host = "http://" + o.host
	}
	o.host = strings.TrimRight(o.host, "/")
	return &Model{opts: o}
}

// WithBaseURL sets the server origin, without the /api/chat suffix.
func WithBaseURL(url string) func(*Options) { return func(o *Options) { o.host = url } }

// WithHTTPClient supplies the host's transport and timeout policy.
func WithHTTPClient(client *http.Client) func(*Options) {
	return func(o *Options) {
		if client != nil {
			o.client = client
		}
	}
}

// WithModel sets the Ollama model to use (e.g., "llama3.2", "mistral", "codellama").
func WithModel(modelName string) func(o *Options) {
	return func(o *Options) {
		o.model = modelName
	}
}

// WithTemperature controls randomness in the output (0.0 to 2.0).
// Lower values make output more deterministic.
func WithTemperature(temperature float64) func(o *Options) {
	return func(o *Options) {
		o.temperature = temperature
	}
}

// WithNumPredict sets the maximum number of tokens to predict.
// -1 means no limit (default).
func WithNumPredict(numPredict int) func(o *Options) {
	return func(o *Options) {
		o.numPredict = numPredict
	}
}

// WithTopK limits sampling to the K most likely next tokens.
func WithTopK(topK int) func(o *Options) {
	return func(o *Options) {
		o.topK = topK
	}
}

// WithTopP uses nucleus sampling: only tokens with cumulative probability <= P are considered.
func WithTopP(topP float64) func(o *Options) {
	return func(o *Options) {
		o.topP = topP
	}
}

// WithSeed sets the random seed for deterministic output.
// -1 means random seed (default).
func WithSeed(seed int) func(o *Options) {
	return func(o *Options) {
		o.seed = seed
	}
}

// Name returns the configured model.
func (m *Model) Name() string { return m.opts.model }

// Capabilities describes the features supported by this adapter.
func (m *Model) Capabilities() model.Capabilities {
	return model.Capabilities{Streaming: true, Tools: true, SupportedModalities: []string{"text"}}
}

type call struct {
	ID       string `json:"id,omitempty"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}
type chatMessage struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCalls  []call `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
}

func messages(req *model.Request) ([]chatMessage, error) {
	var out []chatMessage
	names := map[string]string{}
	if req.Instructions != "" {
		out = append(out, chatMessage{Role: "system", Content: req.Instructions})
	}
	for _, msg := range req.Messages {
		text, err := content.Text(msg)
		if err != nil {
			return nil, err
		}
		entry := chatMessage{Content: text}
		switch m := msg.(type) {
		case *message.SystemMessage:
			entry.Role = "system"
		case *message.HumanMessage:
			entry.Role = "user"
		case *message.AIMessage:
			entry.Role = "assistant"
			for _, tc := range m.ToolCalls {
				c := call{ID: tc.ID}
				c.Function.Name = tc.Name
				c.Function.Arguments = json.RawMessage(tc.Arguments)
				if !object(c.Function.Arguments) {
					return nil, fmt.Errorf("ollama: invalid arguments for %q", tc.Name)
				}
				entry.ToolCalls = append(entry.ToolCalls, c)
				names[tc.ID] = tc.Name
			}
		case *message.ToolMessage:
			entry.Role = "tool"
			entry.ToolCallID = m.ToolCallID
			entry.ToolName = names[m.ToolCallID]
		default:
			return nil, fmt.Errorf("ollama: unsupported message %T", msg)
		}
		out = append(out, entry)
	}
	return out, nil
}

func object(data []byte) bool {
	data = bytes.TrimSpace(data)
	return len(data) > 0 && data[0] == '{' && json.Valid(data)
}

func (m *Model) request(req *model.Request) ([]byte, error) {
	if req == nil || len(req.Messages) == 0 {
		return nil, errors.New("ollama: messages required")
	}
	history, err := messages(req)
	if err != nil {
		return nil, err
	}
	o := m.opts
	options := map[string]any{"temperature": o.temperature, "num_predict": o.numPredict, "top_k": o.topK, "top_p": o.topP}
	if o.seed >= 0 {
		options["seed"] = o.seed
	}
	payload := map[string]any{"model": o.model, "messages": history, "stream": req.Stream, "options": options}
	if len(req.Tools) > 0 {
		defs := make([]*tool.Definition, len(req.Tools))
		for i, t := range req.Tools {
			if t == nil || t.Definition() == nil {
				return nil, errors.New("ollama: missing tool definition")
			}
			defs[i] = t.Definition()
		}
		payload["tools"] = defs
	}
	return json.Marshal(payload)
}

// Generate emits optional text chunks followed by one complete reply.
func (m *Model) Generate(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
	return func(yield func(*model.Response, error) bool) {
		body, err := m.request(req)
		if err != nil {
			yield(nil, err)
			return
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, m.opts.host+"/api/chat", bytes.NewReader(body))
		if err != nil {
			yield(nil, err)
			return
		}
		r.Header.Set("Content-Type", "application/json")
		resp, err := m.opts.client.Do(r)
		if err != nil {
			yield(nil, err)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			yield(nil, fmt.Errorf("ollama: %s", resp.Status))
			return
		}
		if err := decodeReply(resp.Body, yield); err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			yield(nil, err)
		}
	}
}

type chunk struct {
	Message    chatMessage `json:"message"`
	Done       bool        `json:"done"`
	Reason     string      `json:"done_reason"`
	Error      string      `json:"error"`
	Prompt     int         `json:"prompt_eval_count"`
	Completion int         `json:"eval_count"`
}

func decodeReply(r io.Reader, yield func(*model.Response, error) bool) error {
	dec := json.NewDecoder(r)
	var text strings.Builder
	var calls []message.ToolCall
	for {
		var part chunk
		if err := dec.Decode(&part); err != nil {
			return decodeError(err)
		}
		if part.Error != "" {
			return fmt.Errorf("ollama: %s", part.Error)
		}
		if !part.Done && part.Reason != "" {
			return terminal.Reject(part.Reason)
		}
		text.WriteString(part.Message.Content)
		for _, tc := range part.Message.ToolCalls {
			if tc.Function.Name == "" || !object(tc.Function.Arguments) {
				return terminal.Reject("")
			}
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("call-%d", len(calls)+1)
			}
			calls = append(calls, message.ToolCall{ID: id, Name: tc.Function.Name, Type: "function", Arguments: string(tc.Function.Arguments)})
		}
		if part.Done {
			if err := checkEnd(dec, part, text.Len(), len(calls)); err != nil {
				return err
			}
			msg := message.NewAIMessageFromText(text.String())
			msg.ToolCalls = calls
			reason := cmp.Or(part.Reason, "stop")
			if len(calls) > 0 {
				reason = "tool_calls"
			}
			yield(&model.Response{Message: msg, FinishReason: reason, Usage: &model.UsageInfo{PromptTokens: part.Prompt, CompletionTokens: part.Completion, TotalTokens: part.Prompt + part.Completion}}, nil)
			return nil
		}
		if part.Message.Content != "" && !yield(&model.Response{Message: message.NewAIMessageFromText(part.Message.Content), Partial: true}, nil) {
			return nil
		}
	}
}

func decodeError(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return terminal.Reject("")
	}
	return terminal.StreamError(err, false)
}

func checkEnd(dec *json.Decoder, part chunk, length, count int) error {
	if part.Reason != "stop" && (part.Reason != "" || count > 0) || length == 0 && count == 0 {
		return terminal.Reject(part.Reason)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return terminal.Reject("")
	}
	return nil
}
