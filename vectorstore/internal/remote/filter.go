package remote

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/vectorstore"
)

const (
	scopeField = "agentmeshScope"
	userPrefix = "m_"
)

// Filter translates the common subset supported by Pinecone and S3. Every
// query includes the encoded scope, including the default namespace.
func Filter(f vectorstore.Filter, scope string) (map[string]any, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	conditions := make([]any, 0, len(f)+1)
	conditions = append(conditions, map[string]any{scopeField: map[string]any{"$eq": scope}})
	for key, value := range f {
		op := "$eq"
		if list, ok := value.([]any); ok {
			op = "$in"
			for _, item := range list {
				if err := checkValue(item); err != nil {
					return nil, err
				}
			}
		} else if err := checkValue(value); err != nil {
			return nil, err
		}
		conditions = append(conditions, map[string]any{userPrefix + key: map[string]any{op: value}})
	}
	if len(conditions) == 1 {
		return conditions[0].(map[string]any), nil
	}
	return map[string]any{"$and": conditions}, nil
}

// Both providers use floating point numbers. Reject integers outside the
// safe range so an equality predicate cannot silently select a neighbor.
func checkValue(v any) error {
	const limit = 1<<53 - 1
	n := reflect.ValueOf(v)
	switch n.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n.Int() < -limit || n.Int() > limit {
			return fmt.Errorf("metadata integer outside safe range: %w", errors.ErrUnsupported)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n.Uint() > limit {
			return fmt.Errorf("metadata integer outside safe range: %w", errors.ErrUnsupported)
		}
	case reflect.String:
		if !utf8.ValidString(n.String()) {
			return fmt.Errorf("invalid UTF-8 metadata")
		}
	}
	return nil
}

// Metadata keeps user fields separate from the record envelope.
func Metadata(doc vectorstore.Document, scope string) (map[string]any, error) {
	out := map[string]any{"content": doc.Content, "timestamp": doc.Timestamp.UTC().Format(time.RFC3339Nano)}
	out[scopeField] = scope
	for key, v := range doc.Metadata {
		if !utf8.ValidString(key) {
			return nil, fmt.Errorf("invalid metadata field name")
		}
		if err := checkValue(v); err != nil {
			return nil, err
		}
		out[userPrefix+key] = v
	}
	return out, nil
}

// ReadMetadata checks the scope and reconstructs application fields.
func ReadMetadata(doc *vectorstore.Document, m map[string]any, scope string) error {
	if m[scopeField] != scope {
		return fmt.Errorf("unexpected result namespace")
	}
	doc.Content, _ = m["content"].(string)
	if ts, ok := m["timestamp"].(string); ok {
		var err error
		doc.Timestamp, err = time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return fmt.Errorf("invalid timestamp: %w", err)
		}
	}
	for k, v := range m {
		if key, ok := strings.CutPrefix(k, userPrefix); ok {
			if doc.Metadata == nil {
				doc.Metadata = make(vectorstore.Metadata)
			}
			doc.Metadata[key] = v
		}
	}
	return nil
}
