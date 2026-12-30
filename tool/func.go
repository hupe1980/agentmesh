package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hupe1980/agentmesh/internal/jsonschema"
	"github.com/hupe1980/agentmesh/internal/validate"
)

// Func is the signature for tool implementation functions with typed arguments and results.
type Func[T any, R any] func(ctx context.Context, args T) (R, error)

// FuncToolOptions configures a FuncTool.
type FuncToolOptions struct{}

// FuncToolOption configures FuncTool options.
type FuncToolOption func(*FuncToolOptions)

// FuncTool wraps a Go function as a callable tool with JSON Schema validation.
// It provides type-safe tool implementations with automatic argument parsing.
type FuncTool[T any, R any] struct {
	schemaCache
	// name is the tool identifier (snake_case recommended).
	name string
	// description is the human-readable description shown to models.
	description string
	// parameters is the JSON schema describing accepted arguments.
	parameters map[string]any
	// fn is the user-supplied implementation.
	fn Func[T, R]
}

// NewFuncTool creates a FuncTool with automatic JSON Schema generation from the argument type.
// The schema is inferred from the type parameter T using struct tags and field types.
//
// Example:
//
//	type SearchArgs struct {
//	    Query string `json:"query" jsonschema:"description=Search query"`
//	    Limit int    `json:"limit" jsonschema:"description=Max results"`
//	}
//
//	tool, err := tool.NewFuncTool("search", "Search for documents",
//	    func(ctx context.Context, args SearchArgs) (string, error) {
//	        return performSearch(args.Query, args.Limit)
//	    },
//	)
func NewFuncTool[T any, R any](
	name, description string,
	fn Func[T, R],
	opts ...FuncToolOption,
) (*FuncTool[T, R], error) {
	if err := validate.All(
		validate.NotEmpty(name, "tool name"),
		validate.NotNil(fn, "tool function"),
	); err != nil {
		return nil, err
	}

	schema, err := jsonschema.MapFromStruct(*new(T))
	if err != nil {
		return nil, fmt.Errorf("tool/func: create from type: %w", err)
	}

	options := &FuncToolOptions{}
	for _, opt := range opts {
		opt(options)
	}

	return &FuncTool[T, R]{
		name:        name,
		description: description,
		fn:          fn,
		parameters:  schema,
	}, nil
}

// NewFuncToolFromMap creates a FuncTool with an explicit JSON Schema provided as a map.
// Use this when you need fine-grained control over the schema or when the automatic
// schema generation from NewFuncTool doesn't meet your needs.
//
// Example:
//
//	schema := map[string]any{
//	    "type": "object",
//	    "properties": map[string]any{
//	        "query": map[string]any{
//	            "type": "string",
//	            "description": "Search query",
//	        },
//	    },
//	    "required": []string{"query"},
//	}
//	tool := tool.NewFuncToolFromMap("search", "Search documents", schema, searchFunc)
func NewFuncToolFromMap[T any, R any](name, description string, parameters map[string]any, fn Func[T, R], opts ...FuncToolOption) *FuncTool[T, R] {
	options := &FuncToolOptions{}
	for _, opt := range opts {
		opt(options)
	}

	return &FuncTool[T, R]{
		name:        name,
		description: description,
		parameters:  parameters,
		fn:          fn,
	}
}

// Name returns the unique tool name used in function call declarations and routing.
func (t *FuncTool[T, R]) Name() string { return t.name }

// Description returns the short natural language description exposed to models.
func (t *FuncTool[T, R]) Description() string { return t.description }

// Definition returns the tool definition with schema.
func (t *FuncTool[T, R]) Definition() *Definition {
	return &Definition{
		Type: functionType,
		Function: FunctionDefinition{
			Name:        t.name,
			Description: t.description,
			Parameters:  t.parameters,
		},
	}
}

// decodeInput keeps integers exact even when the argument struct contains any.
func decodeInput[T any](args string) (T, error) {
	d := json.NewDecoder(strings.NewReader(args))
	d.UseNumber()
	var input T
	err := d.Decode(&input)
	return input, err
}

func (t *FuncTool[T, R]) checkInput(args string) error {
	if t.fn == nil {
		return fmt.Errorf("missing tool function")
	}
	_, err := decodeInput[T](args)
	return err
}

// Call checks the schema and decodes the JSON object before calling the Go function.
func (t *FuncTool[T, R]) Call(ctx context.Context, args string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if t.fn == nil {
		return nil, fmt.Errorf("tool/func %q: missing tool function", t.name)
	}
	s, err := compileSchema(t, t.parameters)
	if err != nil {
		return nil, fmt.Errorf("tool/func %q: invalid schema: %w", t.name, err)
	}
	if err := validateArguments(s, args); err != nil {
		return nil, fmt.Errorf("tool/func %q: %w", t.name, err)
	}
	input, err := decodeInput[T](args)
	if err != nil {
		return nil, fmt.Errorf("tool/func %q: invalid JSON arguments: %w", t.name, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return t.fn(ctx, input)
}
