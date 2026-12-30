package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"runtime"
	"strings"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/model/internal/content"
	"github.com/hupe1980/agentmesh/model/internal/terminal"
	"github.com/hupe1980/agentmesh/tool"
	"google.golang.org/genai"
)

const roleUser = "user"

// Client defines the interface for interacting with the Gemini API.
type Client interface {
	GenerateContent(ctx context.Context, modelName string, contents []*genai.Content, cfg *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error)
	GenerateContentStream(ctx context.Context, modelName string, contents []*genai.Content, cfg *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error]
}

// ClientWrapper wraps the Gemini SDK client to implement the Client interface.
type ClientWrapper struct {
	inner *genai.Client
}

// NewClientWrapper creates a new ClientWrapper.
// Returns an error if the client parameter is nil.
func NewClientWrapper(client *genai.Client) (*ClientWrapper, error) {
	if err := validate.NotNil(client, "gemini: client"); err != nil {
		return nil, err
	}

	return &ClientWrapper{inner: client}, nil
}

// GenerateContent implements the GenerateContent method of the Client interface.
func (c *ClientWrapper) GenerateContent(
	ctx context.Context,
	modelName string,
	contents []*genai.Content,
	cfg *genai.GenerateContentConfig,
) (*genai.GenerateContentResponse, error) {
	return c.inner.Models.GenerateContent(ctx, modelName, contents, cfg)
}

// GenerateContentStream implements the GenerateContentStream method of the Client interface.
func (c *ClientWrapper) GenerateContentStream(
	ctx context.Context,
	modelName string,
	contents []*genai.Content,
	cfg *genai.GenerateContentConfig,
) iter.Seq2[*genai.GenerateContentResponse, error] {
	return c.inner.Models.GenerateContentStream(ctx, modelName, contents, cfg)
}

// Options configures the Gemini model.
type Options struct {
	model              string
	temperature        float32
	maxOutputTokens    int32
	topP               float32
	topK               float32
	apiKey             string
	versionHeaderValue string
}

// Model implements the model.Model interface for Google Gemini.
type Model struct {
	client Client
	opts   Options
}

// NewModel creates a new Gemini model with the given options.
func NewModel(ctx context.Context, optFns ...func(o *Options)) (*Model, error) {
	opts := Options{
		model:           "gemini-2.0-flash-exp",
		temperature:     0.7,
		maxOutputTokens: 4096,
		topP:            0.95,
		topK:            40,
	}

	for _, fn := range optFns {
		fn(&opts)
	}

	clientCfg := &genai.ClientConfig{}
	if opts.apiKey != "" {
		clientCfg.APIKey = opts.apiKey
	}

	client, err := genai.NewClient(ctx, clientCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create gemini client: %w", err)
	}

	wrapper, err := NewClientWrapper(client)
	if err != nil {
		return nil, err
	}

	return &Model{
		client: wrapper,
		opts:   opts,
	}, nil
}

// NewModelFromClient creates a model from a custom client (for testing).
// Returns an error if the client is nil.
func NewModelFromClient(client Client, optFns ...func(o *Options)) (*Model, error) {
	if err := validate.NotNil(client, "gemini: client"); err != nil {
		return nil, err
	}

	opts := Options{
		model:           "gemini-2.0-flash-exp",
		temperature:     0.7,
		maxOutputTokens: 4096,
		topP:            0.95,
		topK:            40,
	}

	for _, fn := range optFns {
		fn(&opts)
	}

	// Create version header value
	opts.versionHeaderValue = fmt.Sprintf("agentmesh gl-go/%s",
		strings.TrimPrefix(runtime.Version(), "go"))

	return &Model{
		client: client,
		opts:   opts,
	}, nil
}

// WithModel returns an option function to set the model name.
func WithModel(modelName string) func(o *Options) {
	return func(o *Options) {
		o.model = modelName
	}
}

// WithTemperature returns an option function to set the temperature.
// Temperature controls randomness in the output.
func WithTemperature(temperature float32) func(o *Options) {
	return func(o *Options) {
		o.temperature = temperature
	}
}

// WithMaxOutputTokens returns an option function to set the maximum output tokens.
func WithMaxOutputTokens(maxTokens int32) func(o *Options) {
	return func(o *Options) {
		o.maxOutputTokens = maxTokens
	}
}

// WithTopP returns an option function to set the top-p sampling parameter.
func WithTopP(topP float32) func(o *Options) {
	return func(o *Options) {
		o.topP = topP
	}
}

// WithTopK returns an option function to set the top-k sampling parameter.
func WithTopK(topK float32) func(o *Options) {
	return func(o *Options) {
		o.topK = topK
	}
}

// WithAPIKey returns an option function to set the API key.
func WithAPIKey(apiKey string) func(o *Options) {
	return func(o *Options) {
		o.apiKey = apiKey
	}
}

// Name returns the configured Gemini model identifier.
func (m *Model) Name() string {
	return m.opts.model
}

// Capabilities returns the features and limitations of this Gemini model.
func (m *Model) Capabilities() model.Capabilities {
	modelName := strings.ToLower(m.opts.model)

	// Gemini 2.0 Flash supports thinking mode (native reasoning)
	hasThinkingMode := strings.Contains(modelName, "gemini-2.0") || strings.Contains(modelName, "gemini-exp-1206")

	// Context window varies by model
	contextWindow := m.getContextWindow(modelName)

	caps := model.Capabilities{
		Streaming:           true,
		Tools:               true,  // All Gemini models support function calling
		StructuredOutput:    false, // Gemini doesn't have built-in JSON schema validation
		NativeReasoning:     hasThinkingMode,
		Logprobs:            false, // Gemini doesn't provide logprobs
		Vision:              false,
		Audio:               false, // Audio support not yet implemented
		MaxContextTokens:    contextWindow,
		MaxOutputTokens:     int(m.opts.maxOutputTokens),
		SupportedModalities: []string{"text"},
	}

	return caps
}

// getContextWindow returns the context window size for a given Gemini model.
func (m *Model) getContextWindow(modelName string) int {
	switch {
	case strings.Contains(modelName, "gemini-2.0"):
		return 1000000 // 1M token context for Gemini 2.0
	case strings.Contains(modelName, "gemini-1.5-pro"), strings.Contains(modelName, "gemini-1.5-flash"):
		return 1000000 // 1M token context for Gemini 1.5
	case strings.Contains(modelName, "gemini-pro"):
		return 32768
	default:
		return 32768 // Conservative default
	}
}

// Generate executes a content generation request against the Gemini API.
// Returns an iterator that yields ModelResponse as they are received.
// For streaming, multiple intermediate responses are yielded followed by the final complete response.
// For non-streaming (blocking), only the final response is yielded.
func (m *Model) Generate(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
	return func(yield func(*model.Response, error) bool) {
		if req == nil || len(req.Messages) == 0 {
			yield(nil, ErrNoMessages)
			return
		}

		contents, systemInstruction, err := convertMessagesToGemini(req.Messages)
		if err != nil {
			yield(nil, err)
			return
		}

		// Use request instructions if provided, otherwise use extracted system instruction
		finalInstructions := systemInstruction
		if req.Instructions != "" {
			// Combine: request instructions + extracted system instruction
			if systemInstruction != "" {
				finalInstructions = req.Instructions + "\n\n" + systemInstruction
			} else {
				finalInstructions = req.Instructions
			}
		}

		cfg := m.buildConfig(finalInstructions, req)

		// Choose streaming or non-streaming based on request
		if req.Stream {
			m.streamGenerate(ctx, &contents, cfg, yield)
		} else {
			m.blockingGenerate(ctx, &contents, cfg, yield)
		}
	}
}

// streamGenerate handles streaming responses from Gemini API
func (m *Model) streamGenerate(
	ctx context.Context,
	contents *[]*genai.Content,
	cfg *genai.GenerateContentConfig,
	yield func(*model.Response, error) bool,
) {
	// Ensure user content as last message (Gemini requirement)
	m.maybeAppendUserContent(contents)

	textBuilder := &strings.Builder{}
	var toolCalls []message.ToolCall
	var finishReason string

	for resp, err := range m.client.GenerateContentStream(ctx, m.opts.model, *contents, cfg) {
		if err != nil {
			yield(nil, terminal.StreamError(err, finishReason != ""))
			return
		}

		candidate, err := selectedCandidate(resp)
		if err != nil {
			yield(nil, err)
			return
		}
		if candidate == nil {
			continue
		}
		if finishReason != "" {
			yield(nil, terminal.Reject(""))
			return
		}
		if candidate.FinishReason != genai.FinishReasonUnspecified {
			finishReason = string(candidate.FinishReason)
		}

		if candidate.Content == nil {
			continue
		}

		for _, part := range candidate.Content.Parts {
			if part.Text != "" {
				text := part.Text
				textBuilder.WriteString(text)
				aiMsg := message.NewAIMessageFromText(text)
				response := &model.Response{
					Message: aiMsg,
					Partial: true, // Streaming chunk
				}
				if !yield(response, nil) {
					return
				}
			}

			if fn := part.FunctionCall; fn != nil {
				call, err := toolCall(fn)
				if err != nil {
					yield(nil, err)
					return
				}
				toolCalls = append(toolCalls, call)
			}
		}
	}

	if err := ctx.Err(); err != nil {
		yield(nil, err)
		return
	}
	yield(finalResponse(textBuilder.String(), toolCalls, finishReason))
}

// blockingGenerate handles non-streaming responses from Gemini API
func (m *Model) blockingGenerate(
	ctx context.Context,
	contents *[]*genai.Content,
	cfg *genai.GenerateContentConfig,
	yield func(*model.Response, error) bool,
) {
	// Ensure user content as last message (Gemini requirement)
	m.maybeAppendUserContent(contents)

	resp, err := m.client.GenerateContent(ctx, m.opts.model, *contents, cfg)
	if err != nil {
		yield(nil, err)
		return
	}

	candidate, err := selectedCandidate(resp)
	if err != nil {
		yield(nil, err)
		return
	}
	if candidate == nil {
		yield(nil, terminal.Reject(""))
		return
	}
	// Extract finish reason
	finishReason := ""
	if candidate.FinishReason != genai.FinishReasonUnspecified {
		finishReason = string(candidate.FinishReason)
	}

	if finishReason != "STOP" {
		yield(nil, terminal.Reject(finishReason))
		return
	}
	if candidate.Content == nil {
		yield(nil, terminal.Reject(""))
		return
	}

	var textParts []string
	var toolCalls []message.ToolCall

	for _, part := range candidate.Content.Parts {
		if part.Text != "" {
			textParts = append(textParts, part.Text)
		}

		if fn := part.FunctionCall; fn != nil {
			call, err := toolCall(fn)
			if err != nil {
				yield(nil, err)
				return
			}
			toolCalls = append(toolCalls, call)
		}
	}

	yield(finalResponse(strings.Join(textParts, ""), toolCalls, finishReason))
}

func finalResponse(text string, calls []message.ToolCall, reason string) (*model.Response, error) {
	var parts message.Parts
	if text = strings.TrimSpace(text); text != "" {
		parts = message.Parts{message.NewTextPart(text)}
	}
	if reason != "STOP" || len(parts) == 0 && len(calls) == 0 {
		return nil, terminal.Reject(reason)
	}
	return &model.Response{Message: assistantMessage(parts, calls), FinishReason: reason}, nil
}

func toolCall(fn *genai.FunctionCall) (message.ToolCall, error) {
	args := "{}"
	if fn.Name == "" {
		return message.ToolCall{}, terminal.Reject("")
	}
	if fn.Args != nil {
		data, err := json.Marshal(fn.Args)
		if err != nil {
			return message.ToolCall{}, fmt.Errorf("gemini: encode arguments for %q: %w", fn.Name, err)
		}
		args = string(data)
	}
	return message.ToolCall{ID: fn.ID, Name: fn.Name, Type: "function", Arguments: args}, nil
}

// A provider may omit IDs for repeated calls to the same function. Remember
// which IDs are local across checkpoints so replay preserves the wire form.
const localCallPrefix = "gemini.localCall."

func assistantMessage(parts message.Parts, calls []message.ToolCall) *message.AIMessage {
	var local map[string]any
	for i := range calls {
		if calls[i].ID == "" {
			if local == nil {
				local = make(map[string]any)
			}
			calls[i].ID = uuid.NewString()
			local[localCallPrefix+calls[i].ID] = true
		}
	}
	msg := message.NewAIMessage(parts, message.WithMetadata(local))
	msg.ToolCalls = calls
	return msg
}

// buildConfig creates the Gemini generation config with tools and settings
func (m *Model) buildConfig(systemInstruction string, req *model.Request) *genai.GenerateContentConfig {
	cfg := &genai.GenerateContentConfig{
		Temperature:     &m.opts.temperature,
		MaxOutputTokens: m.opts.maxOutputTokens,
		TopP:            &m.opts.topP,
		TopK:            &m.opts.topK,
	}

	if systemInstruction != "" {
		cfg.SystemInstruction = &genai.Content{
			Parts: []*genai.Part{{Text: systemInstruction}},
		}
	}

	// Apply tools from request if specified
	if req != nil && len(req.Tools) > 0 {
		cfg.Tools = []*genai.Tool{convertToolsToGemini(normalizeTools(req.Tools))}
	}

	return cfg
}

// maybeAppendUserContent ensures the last content is from user (Gemini requirement)
func (m *Model) maybeAppendUserContent(contents *[]*genai.Content) {
	if len(*contents) == 0 {
		return
	}

	if last := (*contents)[len(*contents)-1]; last != nil && last.Role != roleUser {
		*contents = append(*contents, &genai.Content{
			Role:  roleUser,
			Parts: []*genai.Part{{Text: "Continue processing previous requests as instructed."}},
		})
	}
}

// Helper functions

func normalizeTools(tools []tool.Tool) []tool.Tool {
	if len(tools) == 0 {
		return nil
	}

	dedup := make([]tool.Tool, 0, len(tools))
	seen := make(map[string]struct{}, len(tools))

	for _, t := range tools {
		if t == nil {
			continue
		}

		name := t.Name()
		if name != "" {
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
		}

		dedup = append(dedup, t)
	}

	if len(dedup) == 0 {
		return nil
	}

	return append([]tool.Tool(nil), dedup...)
}

func modelParts(m *message.AIMessage, text string, calls map[string]*genai.FunctionCall) ([]*genai.Part, error) {
	parts := make([]*genai.Part, 0, len(m.ToolCalls)+1)
	if text != "" {
		parts = append(parts, &genai.Part{Text: text})
	}
	if len(m.ToolCalls) == 0 {
		return parts, nil
	}
	local := message.ToSerializable(m).Metadata
	for _, tc := range m.ToolCalls {
		var args map[string]any
		d := json.NewDecoder(strings.NewReader(tc.Arguments))
		d.UseNumber()
		if !json.Valid([]byte(tc.Arguments)) || d.Decode(&args) != nil || args == nil {
			return nil, fmt.Errorf("gemini: expected object arguments for %q", tc.Name)
		}
		fn := &genai.FunctionCall{Name: tc.Name, Args: args}
		if local[localCallPrefix+tc.ID] != true {
			fn.ID = tc.ID
		}
		calls[tc.ID] = fn
		parts = append(parts, &genai.Part{FunctionCall: fn})
	}

	return parts, nil
}

func convertMessagesToGemini(msgs []message.Message) ([]*genai.Content, string, error) {
	var contents []*genai.Content
	var system []string
	calls := make(map[string]*genai.FunctionCall)
	for _, msg := range msgs {
		text, err := content.Text(msg)
		if err != nil {
			return nil, "", err
		}
		switch m := msg.(type) {
		case *message.SystemMessage:
			system = append(system, text)
		case *message.HumanMessage:
			contents = append(contents, &genai.Content{Role: roleUser, Parts: []*genai.Part{{Text: text}}})
		case *message.AIMessage:
			parts, err := modelParts(m, text, calls)
			if err != nil {
				return nil, "", err
			}
			if len(parts) > 0 {
				contents = append(contents, &genai.Content{Role: "model", Parts: parts})
			}
		case *message.ToolMessage:
			fn := calls[m.ToolCallID]
			if fn == nil {
				return nil, "", fmt.Errorf("gemini: unknown tool call %q", m.ToolCallID)
			}
			response := &genai.FunctionResponse{ID: fn.ID, Name: fn.Name, Response: map[string]any{"result": text}}
			// Keep parallel function results together in the same user turn.
			if len(contents) == 0 || contents[len(contents)-1].Parts[0].FunctionResponse == nil {
				contents = append(contents, &genai.Content{Role: roleUser})
			}
			last := contents[len(contents)-1]
			last.Parts = append(last.Parts, &genai.Part{FunctionResponse: response})
			delete(calls, m.ToolCallID)
		default:
			return nil, "", fmt.Errorf("gemini: unsupported message %T", msg)
		}
	}
	return contents, strings.Join(system, "\n\n"), nil
}

// convertParametersToGeminiSchema converts tool parameters to Gemini schema format.
func convertParametersToGeminiSchema(parameters map[string]any) *genai.Schema {
	if len(parameters) == 0 {
		return nil
	}

	schemaJSON, err := json.Marshal(parameters)
	if err != nil {
		return nil
	}

	var schemaMap map[string]any
	if err := json.Unmarshal(schemaJSON, &schemaMap); err != nil {
		return nil
	}

	schema := &genai.Schema{
		Type:       genai.TypeObject,
		Properties: convertPropertiesToGemini(schemaMap),
	}

	// Extract required fields
	if required, ok := schemaMap["required"].([]any); ok {
		requiredFields := make([]string, 0, len(required))
		for _, r := range required {
			if str, ok := r.(string); ok {
				requiredFields = append(requiredFields, str)
			}
		}
		schema.Required = requiredFields
	}

	return schema
}

func convertToolsToGemini(tools []tool.Tool) *genai.Tool {
	declarations := make([]*genai.FunctionDeclaration, 0, len(tools))

	for _, t := range tools {
		if t == nil {
			continue
		}

		def := t.Definition()
		if def == nil {
			continue
		}

		fn := def.Function

		// Convert parameters to Gemini schema format
		schema := convertParametersToGeminiSchema(fn.Parameters)

		declarations = append(declarations, &genai.FunctionDeclaration{
			Name:        fn.Name,
			Description: fn.Description,
			Parameters:  schema,
		})
	}

	return &genai.Tool{
		FunctionDeclarations: declarations,
	}
}

func convertPropertiesToGemini(schemaMap map[string]any) map[string]*genai.Schema {
	properties := make(map[string]*genai.Schema)

	propsMap, ok := schemaMap["properties"].(map[string]any)
	if !ok {
		return properties
	}

	for name, propDef := range propsMap {
		propMap, ok := propDef.(map[string]any)
		if !ok {
			continue
		}

		schema := &genai.Schema{}

		// Convert type
		if typeStr, ok := propMap["type"].(string); ok {
			schema.Type = convertTypeToGemini(typeStr)
		}

		// Add description
		if desc, ok := propMap["description"].(string); ok {
			schema.Description = desc
		}

		properties[name] = schema
	}

	return properties
}

func convertTypeToGemini(typeStr string) genai.Type {
	switch typeStr {
	case "string":
		return genai.TypeString
	case "integer", "number":
		return genai.TypeNumber
	case "boolean":
		return genai.TypeBoolean
	case "array":
		return genai.TypeArray
	case "object":
		return genai.TypeObject
	default:
		return genai.TypeString
	}
}

// Compile-time interface checks
var _ model.Model = (*Model)(nil)

// A usage-only frame may follow the selected candidate.
func selectedCandidate(resp *genai.GenerateContentResponse) (*genai.Candidate, error) {
	if resp == nil {
		return nil, terminal.Reject("")
	}
	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" && resp.PromptFeedback.BlockReason != "BLOCK_REASON_UNSPECIFIED" {
		return nil, terminal.Reject("SAFETY")
	}
	if len(resp.Candidates) == 0 {
		return nil, nil
	}
	c := resp.Candidates[0]
	if c == nil || c.Index != 0 {
		return nil, terminal.Reject("")
	}
	if c.Content != nil {
		for _, part := range c.Content.Parts {
			if part == nil {
				return nil, terminal.Reject("")
			}
		}
	}
	return c, nil
}
