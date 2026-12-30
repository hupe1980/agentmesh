package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/hupe1980/agentmesh/model/internal/content"
	"iter"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
	"github.com/anthropics/anthropic-sdk-go/packages/ssestream"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/model/internal/terminal"
	"github.com/hupe1980/agentmesh/tool"
)

// Client defines the interface for interacting with the Anthropic API.
type Client interface {
	Messages() *anthropic.MessageService
}

// ClientWrapper wraps the Anthropic SDK client.
type ClientWrapper struct {
	inner *anthropic.Client
}

// NewClientWrapper creates a new ClientWrapper.
// Returns an error if the client parameter is nil.
func NewClientWrapper(client *anthropic.Client) (*ClientWrapper, error) {
	if err := validate.NotNil(client, "anthropic: client"); err != nil {
		return nil, err
	}

	return &ClientWrapper{inner: client}, nil
}

// Messages returns the messages service.
func (c *ClientWrapper) Messages() *anthropic.MessageService {
	return &c.inner.Messages
}

// Options configures the Anthropic model.
type Options struct {
	model       string
	maxTokens   int64
	temperature float64
	apiKey      string
}

// Model implements the model.Model interface for Anthropic Claude.
type Model struct {
	client Client
	opts   Options
}

// NewModel creates a new Anthropic model with the given options.
func NewModel(optFns ...func(o *Options)) *Model {
	opts := Options{
		model:       string(anthropic.ModelClaudeSonnet4_0),
		maxTokens:   4096,
		temperature: 0.7,
	}

	for _, fn := range optFns {
		fn(&opts)
	}

	clientOpts := []option.RequestOption{}
	if opts.apiKey != "" {
		clientOpts = append(clientOpts, option.WithAPIKey(opts.apiKey))
	}

	client := anthropic.NewClient(clientOpts...)

	return &Model{
		client: &ClientWrapper{inner: &client},
		opts:   opts,
	}
}

// NewModelFromClient creates a model from a custom client (for testing).
func NewModelFromClient(client Client, optFns ...func(o *Options)) *Model {
	opts := Options{
		model:       string(anthropic.ModelClaudeSonnet4_0),
		maxTokens:   4096,
		temperature: 0.7,
	}

	for _, fn := range optFns {
		fn(&opts)
	}

	return &Model{
		client: client,
		opts:   opts,
	}
}

// WithModel returns an option function to set the model name.
func WithModel(modelName string) func(o *Options) {
	return func(o *Options) {
		o.model = modelName
	}
}

// WithTemperature returns an option function to set the temperature.
// Temperature controls randomness in the output (0.0 to 1.0).
func WithTemperature(temperature float64) func(o *Options) {
	return func(o *Options) {
		o.temperature = temperature
	}
}

// WithMaxTokens returns an option function to set the maximum output tokens.
func WithMaxTokens(maxTokens int64) func(o *Options) {
	return func(o *Options) {
		o.maxTokens = maxTokens
	}
}

// WithAPIKey returns an option function to set the API key.
func WithAPIKey(apiKey string) func(o *Options) {
	return func(o *Options) {
		o.apiKey = apiKey
	}
}

// Capabilities returns the features and limitations of this Anthropic model.
func (m *Model) Capabilities() model.Capabilities {
	modelName := strings.ToLower(m.opts.model)

	// Claude 3.5+ supports extended thinking mode
	hasExtendedThinking := strings.Contains(modelName, "claude-3-5") ||
		strings.Contains(modelName, "claude-3.5") ||
		strings.Contains(modelName, "sonnet-4")

	// Context window varies by model
	contextWindow := m.getContextWindow(modelName)

	caps := model.Capabilities{
		Streaming:           true,
		Tools:               true,  // All Claude models support function calling
		StructuredOutput:    false, // Anthropic doesn't have built-in JSON schema validation
		NativeReasoning:     hasExtendedThinking,
		Logprobs:            false, // Anthropic doesn't provide logprobs
		Vision:              false,
		Audio:               false, // Audio support not yet available
		MaxContextTokens:    contextWindow,
		MaxOutputTokens:     int(m.opts.maxTokens),
		SupportedModalities: []string{"text"},
	}

	return caps
}

// getContextWindow returns the context window size for a given Claude model.
func (m *Model) getContextWindow(modelName string) int {
	switch {
	case strings.Contains(modelName, "sonnet-4"):
		return 200000 // Claude Sonnet 4
	case strings.Contains(modelName, "claude-3-5"):
		return 200000 // Claude 3.5 Sonnet/Haiku
	case strings.Contains(modelName, "claude-3"):
		return 200000 // Claude 3 Opus/Sonnet/Haiku
	case strings.Contains(modelName, "claude-2.1"):
		return 200000
	case strings.Contains(modelName, "claude-2"):
		return 100000
	default:
		return 100000 // Conservative default
	}
}

// Generate executes a content generation request against the Anthropic API.
// Returns an iterator that yields ModelResponse as they are received.
// For streaming, multiple intermediate responses are yielded followed by the final complete response.
// For non-streaming (blocking), only the final response is yielded.
func (m *Model) Generate(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
	return func(yield func(*model.Response, error) bool) {
		if req == nil || len(req.Messages) == 0 {
			yield(nil, ErrNoMessages)
			return
		}

		converted, systemText, err := convertMessagesToAnthropic(req.Messages)
		if err != nil {
			yield(nil, err)
			return
		}

		params := anthropic.MessageNewParams{
			Model:     anthropic.Model(m.opts.model),
			Messages:  converted,
			MaxTokens: m.opts.maxTokens,
		}

		// Build system instruction (combine request instructions + extracted system text)
		var systemParts []string
		if req.Instructions != "" {
			systemParts = append(systemParts, req.Instructions)
		}
		if systemText != "" {
			systemParts = append(systemParts, systemText)
		}

		if len(systemParts) > 0 {
			params.System = []anthropic.TextBlockParam{
				{Text: strings.Join(systemParts, "\n\n")},
			}
		}

		if m.opts.temperature > 0 {
			params.Temperature = param.NewOpt(m.opts.temperature)
		}

		// Apply tools from request if specified
		if req != nil && len(req.Tools) > 0 {
			params.Tools = convertToolsToAnthropic(normalizeTools(req.Tools))
		}

		// Choose streaming or non-streaming based on request
		if req.Stream {
			stream := m.client.Messages().NewStreaming(ctx, params)
			if err := stream.Err(); err != nil {
				yield(nil, err)
				return
			}
			m.streamingGenerate(stream, yield)
			return
		}

		// Non-streaming mode
		response, err := m.client.Messages().New(ctx, params)
		if err != nil {
			yield(nil, err)
			return
		}

		yield(completeResponse(response))
	}
}

func completeResponse(response *anthropic.Message) (*model.Response, error) {
	if response == nil {
		return nil, terminal.Reject("")
	}
	msg, err := convertAnthropicResponseToMessage(response)
	if stopErr := terminal.Converse(string(response.StopReason), message.HasToolCalls(msg)); stopErr != nil {
		return nil, stopErr
	}
	if err != nil {
		return nil, err
	}
	in, out := int(response.Usage.InputTokens), int(response.Usage.OutputTokens)
	return &model.Response{Message: msg, FinishReason: string(response.StopReason), Usage: &model.UsageInfo{PromptTokens: in, CompletionTokens: out, TotalTokens: in + out}}, nil
}

func validBlock(event anthropic.MessageStreamEventUnion, open bool) bool {
	switch event.Type {
	case "content_block_start":
		return !open
	case "content_block_delta", "content_block_stop":
		return open
	default:
		return !open
	}
}

func (m *Model) streamingGenerate(stream *ssestream.Stream[anthropic.MessageStreamEventUnion], yield func(*model.Response, error) bool) {
	defer func() { _ = stream.Close() }()
	var reply anthropic.Message
	var stopped, block bool
	for stream.Next() {
		event := stream.Current()
		if stopped || !validBlock(event, block) || reply.Accumulate(event) != nil {
			yield(nil, terminal.Reject(""))
			return
		}
		switch e := event.AsAny().(type) {
		case anthropic.ContentBlockStartEvent:
			block = true
		case anthropic.ContentBlockStopEvent:
			block = false
		case anthropic.ContentBlockDeltaEvent:
			if delta, ok := e.Delta.AsAny().(anthropic.TextDelta); ok {
				if !yield(&model.Response{Message: message.NewAIMessageFromText(delta.Text), Partial: true}, nil) {
					return
				}
			}
		case anthropic.MessageStopEvent:
			stopped = true
		}
	}
	if err := stream.Err(); err != nil {
		yield(nil, terminal.StreamError(err, stopped || reply.StopReason != ""))
		return
	}
	if !stopped || block {
		yield(nil, terminal.Reject(""))
		return
	}
	yield(completeResponse(&reply))
}

// Helper functions

func normalizeTools(tools []tool.Tool) []tool.Tool {
	if tools == nil {
		return nil
	}
	result := make([]tool.Tool, 0, len(tools))
	for _, t := range tools {
		if t != nil {
			result = append(result, t)
		}
	}
	return result
}

func convertMessagesToAnthropic(msgs []message.Message) ([]anthropic.MessageParam, string, error) {
	var out []anthropic.MessageParam
	var system []string
	for _, msg := range msgs {
		text, err := content.Text(msg)
		if err != nil {
			return nil, "", err
		}
		switch m := msg.(type) {
		case *message.SystemMessage:
			system = append(system, text)
		case *message.HumanMessage:
			out = append(out, anthropic.NewUserMessage(anthropic.NewTextBlock(text)))
		case *message.AIMessage:
			var blocks []anthropic.ContentBlockParamUnion
			if text != "" {
				blocks = append(blocks, anthropic.NewTextBlock(text))
			}
			for _, tc := range m.ToolCalls {
				input := strings.TrimSpace(tc.Arguments)
				if !strings.HasPrefix(input, "{") || !json.Valid([]byte(input)) {
					return nil, "", fmt.Errorf("anthropic: expected object arguments for %q", tc.Name)
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, json.RawMessage(input), tc.Name))
			}
			if len(blocks) > 0 {
				out = append(out, anthropic.NewAssistantMessage(blocks...))
			}
		case *message.ToolMessage:
			out = append(out, anthropic.NewUserMessage(anthropic.NewToolResultBlock(m.ToolCallID, text, false)))
		default:
			return nil, "", fmt.Errorf("anthropic: unsupported message %T", msg)
		}
	}
	return out, strings.Join(system, "\n\n"), nil
}

func convertToolsToAnthropic(tools []tool.Tool) []anthropic.ToolUnionParam {
	result := make([]anthropic.ToolUnionParam, 0, len(tools))

	for _, t := range tools {
		def := t.Definition()

		schemaJSON, err := json.Marshal(def.Function.Parameters)
		if err != nil {
			continue
		}

		var schemaMap map[string]any
		if err := json.Unmarshal(schemaJSON, &schemaMap); err != nil {
			continue
		}

		toolParam := anthropic.ToolParam{
			Name:        def.Function.Name,
			Description: param.NewOpt(def.Function.Description),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: schemaMap,
			},
		}
		result = append(result, anthropic.ToolUnionParam{OfTool: &toolParam})
	}

	return result
}

func convertAnthropicResponseToMessage(resp *anthropic.Message) (message.Message, error) {
	var textParts []message.Part
	var toolCalls []message.ToolCall

	for i := range resp.Content {
		b := resp.Content[i]
		switch b.Type {
		case "text":
			textParts = append(textParts, message.TextPart{Text: b.Text})

		case "tool_use":
			if b.ID == "" || b.Name == "" || !json.Valid(b.Input) || !strings.HasPrefix(strings.TrimSpace(string(b.Input)), "{") {
				return nil, terminal.Reject("")
			}
			toolCalls = append(toolCalls, message.ToolCall{
				ID:        b.ID,
				Name:      b.Name,
				Type:      "function",
				Arguments: string(b.Input),
			})
		}
	}

	aiMsg := message.NewAIMessage(textParts)
	if len(toolCalls) > 0 {
		aiMsg.ToolCalls = toolCalls
	}

	if len(textParts) == 0 && len(toolCalls) == 0 {
		return nil, terminal.Reject("")
	}

	return aiMsg, nil
}

// Compile-time interface checks
var _ model.Model = (*Model)(nil)
