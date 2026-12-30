package vecgo

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/vecgo/metadata"
)

const format = "agentmesh/1"

type key struct {
	namespace string
	id        string
}

func validateVector(v []float32, dimension int) error {
	if len(v) != dimension {
		return fmt.Errorf("%w: expected %d coordinates, got %d", ErrInvalidInput, dimension, len(v))
	}
	nonzero := false
	for _, x := range v {
		if !finite(float64(x)) {
			return fmt.Errorf("%w: nonfinite coordinate", ErrInvalidInput)
		}
		nonzero = nonzero || x != 0
	}
	if !nonzero {
		return fmt.Errorf("%w: zero cosine vector", ErrInvalidInput)
	}
	return nil
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// Vecgo compares numbers across types. Encode the type in the field name
// to keep int64 and float64 equality distinct, as in the memory backend.
func scalar(x any) (metadata.Value, error) {
	switch x := x.(type) {
	case string:
		if utf8.ValidString(x) {
			return metadata.String(x), nil
		}
	case int64:
		return metadata.Int(x), nil
	case float64:
		if finite(x) {
			return metadata.Float(x), nil
		}
	case bool:
		return metadata.Bool(x), nil
	}
	return metadata.Value{}, fmt.Errorf("%w: expected UTF-8 string, bool, int64 or finite float64, got %T", ErrInvalidInput, x)
}

func field(name string, v metadata.Value) string {
	switch v.Kind {
	case metadata.KindString:
		return "s:" + name
	case metadata.KindInt:
		return "i:" + name
	case metadata.KindFloat:
		return "f:" + name
	case metadata.KindBool:
		return "b:" + name
	default:
		return ""
	}
}

func encode(k key, revision int64, stamp time.Time, attrs vectorstore.Metadata) (metadata.Document, error) {
	stamp = stamp.UTC()
	if stamp.Year() < 0 || stamp.Year() > 9999 {
		return nil, fmt.Errorf("%w: timestamp outside RFC3339 range", ErrInvalidInput)
	}
	m := make(metadata.Document, 5+len(attrs))
	m["_format"] = metadata.String(format)
	m["_ns"] = metadata.String(k.namespace)
	m["_id"] = metadata.String(k.id)
	m["_rev"] = metadata.Int(revision)
	m["_time"] = metadata.String(stamp.Format(time.RFC3339Nano))
	for name, x := range attrs {
		if !utf8.ValidString(name) {
			return nil, fmt.Errorf("%w: invalid metadata name", ErrInvalidInput)
		}
		v, err := scalar(x)
		if err != nil {
			return nil, fmt.Errorf("metadata %q: %w", name, err)
		}
		m[field(name, v)] = v
	}
	return m, nil
}

// Validate every field before recovery can delete even one stale version.
func decode(m metadata.Document) (key, int64, vectorstore.Document, error) {
	ns, ok := m["_ns"].AsString()
	id := m["_id"].StringValue()
	rev := m["_rev"].I64
	stamp, err := time.Parse(time.RFC3339Nano, m["_time"].StringValue())
	if m["_format"].StringValue() != format || !ok || !utf8.ValidString(ns) ||
		id == "" || !utf8.ValidString(id) || rev <= 0 || err != nil || stamp.IsZero() {
		return key{}, 0, vectorstore.Document{}, fmt.Errorf("%w: invalid row identity, format or timestamp", ErrInvalidIndex)
	}
	attrs, err := decodeAttrs(m)
	if err != nil {
		return key{}, 0, vectorstore.Document{}, err
	}
	return key{ns, id}, rev, vectorstore.Document{ID: id, Timestamp: stamp, Metadata: attrs}, nil
}

func decodeAttrs(m metadata.Document) (vectorstore.Metadata, error) {
	var attrs vectorstore.Metadata
	for name, v := range m {
		switch name {
		case "_format", "_ns", "_id", "_rev", "_time":
			continue
		}
		_, attr, found := strings.Cut(name, ":")
		_, duplicate := attrs[attr]
		if !found || field(attr, v) != name || duplicate || !utf8.ValidString(attr) || !utf8.ValidString(v.StringValue()) {
			return nil, fmt.Errorf("%w: invalid user metadata", ErrInvalidIndex)
		}
		if attrs == nil {
			attrs = make(vectorstore.Metadata, len(m)-5)
		}
		attrs[attr] = v.Interface()
	}
	return attrs, nil
}

func filters(ns string, predicates vectorstore.Filter) (*metadata.FilterSet, error) {
	if err := predicates.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if !utf8.ValidString(ns) {
		return nil, fmt.Errorf("%w: invalid namespace", ErrInvalidInput)
	}
	all := make([]metadata.Filter, 0, 1+len(predicates))
	all = append(all, metadata.Filter{Key: "_ns", Operator: metadata.OpEqual, Value: metadata.String(ns)})
	for name, x := range predicates {
		if !utf8.ValidString(name) {
			return nil, fmt.Errorf("%w: invalid filter key", ErrInvalidInput)
		}
		p, err := predicate(name, x)
		if err != nil {
			return nil, fmt.Errorf("filter %q: %w", name, err)
		}
		all = append(all, p)
	}
	return metadata.NewFilterSet(all...), nil
}

func predicate(name string, x any) (metadata.Filter, error) {
	set, ok := x.([]any)
	if !ok {
		v, err := scalar(x)
		if err != nil {
			return metadata.Filter{}, err
		}
		return metadata.Filter{Key: field(name, v), Operator: metadata.OpEqual, Value: v}, nil
	}
	if len(set) == 0 {
		return metadata.Filter{}, fmt.Errorf("%w: empty membership filter", ErrInvalidInput)
	}
	values := make([]metadata.Value, len(set))
	for i, item := range set {
		v, err := scalar(item)
		if err != nil {
			return metadata.Filter{}, err
		}
		if i > 0 && v.Kind != values[0].Kind {
			return metadata.Filter{}, fmt.Errorf("%w: mixed membership types", ErrInvalidInput)
		}
		values[i] = v
	}
	return metadata.Filter{Key: field(name, values[0]), Operator: metadata.OpIn, Value: metadata.Array(values)}, nil
}
