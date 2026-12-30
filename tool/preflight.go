package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const functionType = "function"

// Registry indexes tools by their declared names. It rejects missing tools,
// duplicate names and mismatches between discovery and the model definition.
func Registry(tools []Tool) (map[string]Tool, error) {
	registry := make(map[string]Tool, len(tools))
	for i, t := range tools {
		if err := validate.NotNil(t, "tool"); err != nil {
			return nil, fmt.Errorf("registration %d: %w", i, err)
		}
		name := t.Name()
		if _, exists := registry[name]; exists {
			return nil, fmt.Errorf("duplicate tool %q", name)
		}
		if _, err := parameters(t, name); err != nil {
			return nil, err
		}
		registry[name] = t
	}
	return registry, nil
}

func parameters(t Tool, name string) (map[string]any, error) {
	if strings.TrimSpace(name) == "" || validate.NotNil(t, "tool") != nil {
		return nil, fmt.Errorf("tool %q not registered", name)
	}
	d := t.Definition()
	if d == nil || d.Type != functionType || t.Name() != name || d.Function.Name != name {
		return nil, fmt.Errorf("tool %q: missing or inconsistent function definition", name)
	}
	if d.Function.Parameters == nil {
		return nil, fmt.Errorf("tool %q: missing argument schema", name)
	}
	return d.Function.Parameters, nil
}

// ValidateCalls checks a complete batch without calling any tool. Each ID must
// be unique within the batch. Arguments must be a single UTF-8 JSON object
// without duplicate member names and conform to the registered schema.
// Tool definitions and typed JSON decoders must be stable and side-effect free.
func ValidateCalls(ctx context.Context, calls []Call, registry map[string]Tool) error {
	seen := make(map[string]bool, len(calls))
	schemas := make(map[string]*jsonschema.Schema)
	for i, call := range calls {
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.TrimSpace(call.ID) == "" || seen[call.ID] {
			return fmt.Errorf("call %d: blank or duplicate ID", i)
		}
		seen[call.ID] = true
		t := registry[call.Name]
		s := schemas[call.Name]
		if s == nil {
			params, err := parameters(t, call.Name)
			if err != nil {
				return err
			}
			s, err = compileSchema(t, params)
			if err != nil {
				return fmt.Errorf("tool %q: invalid or unsupported schema: %w", call.Name, err)
			}
			schemas[call.Name] = s
		}
		if err := validateArguments(s, call.Arguments); err != nil {
			return fmt.Errorf("call %d to %q: %w", i, call.Name, err)
		}
		// JSON Schema integer ranges need not match Go's concrete field widths.
		if typed, ok := t.(interface{ checkInput(string) error }); ok {
			if err := typed.checkInput(call.Arguments); err != nil {
				return fmt.Errorf("call %d to %q: %w", i, call.Name, err)
			}
		}
	}
	return ctx.Err()
}

func compileSchema(t Tool, params map[string]any) (*jsonschema.Schema, error) {
	if params == nil {
		return nil, errors.New("missing argument schema")
	}
	// Normalize typed lists (such as []string) and retain exact numeric bounds.
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	if cached, ok := t.(interface {
		validator([]byte) (*jsonschema.Schema, error)
	}); ok {
		return cached.validator(raw)
	}
	return loadSchema(raw)
}

// Keep at most one validator on each built-in tool. Comparing the complete
// schema avoids stale validation when the host reconfigures a tool between runs.
type schemaCache struct {
	mu       sync.Mutex
	raw      []byte
	compiled *jsonschema.Schema
}

func (c *schemaCache) validator(raw []byte) (*jsonschema.Schema, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if bytes.Equal(raw, c.raw) {
		return c.compiled, nil
	}
	s, err := loadSchema(raw)
	if err == nil {
		c.raw, c.compiled = raw, s
	}
	return s, err
}

func loadSchema(raw []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	// Resolve references inside this schema only, without filesystem or network I/O.
	c.UseLoader(jsonschema.SchemeURLLoader{})
	const source = "https://agentmesh.invalid/tool.json"
	if err := c.AddResource(source, doc); err != nil {
		return nil, err
	}
	return c.Compile(source)
}

func validateArguments(s *jsonschema.Schema, args string) error {
	if !utf8.ValidString(args) || !json.Valid([]byte(args)) {
		return errors.New("invalid JSON arguments")
	}
	d := json.NewDecoder(strings.NewReader(args))
	d.UseNumber()
	v, err := readValue(d)
	if err != nil {
		return err
	}
	if _, ok := v.(map[string]any); !ok {
		return errors.New("expected a JSON object")
	}
	if err := s.Validate(v); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

// readValue walks a syntactically valid document. Checking the decoded names
// before inserting them catches escaped duplicates at every nesting level.
func readValue(d *json.Decoder) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		obj := map[string]any{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name := key.(string)
			if _, ok := obj[name]; ok {
				return nil, errors.New("duplicate JSON object member")
			}
			obj[name], err = readValue(d)
			if err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return obj, err
	case json.Delim('['):
		arr := []any{}
		for d.More() {
			item, err := readValue(d)
			if err != nil {
				return nil, err
			}
			arr = append(arr, item)
		}
		_, err = d.Token()
		return arr, err
	default:
		return token, nil
	}
}
