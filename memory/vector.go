package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/vectorstore"
	memorystore "github.com/hupe1980/agentmesh/vectorstore/memory"
)

// Metadata keys for VectorStore documents.
const (
	metaKeyMessageType = "_msg_type"
	metaKeyMessageData = "_msg_data"
	metaKeyTimestamp   = "_timestamp"
)

// VectorMemoryOptions configures VectorMemory behavior.
type VectorMemoryOptions struct {
	// Store is an optional VectorStore backend.
	// If nil, an in-memory store will be created automatically.
	Store vectorstore.VectorStore
}

// VectorMemory implements semantic search over stored messages using vector embeddings.
// It uses a VectorStore backend for persistent/scalable storage.
type VectorMemory struct {
	embedder    embedding.Embedder
	store       vectorstore.VectorStore
	ownsStore   bool // true if we created the store (need to close it)
	sessionsMu  sync.RWMutex
	sessionsSet map[string]struct{} // track known sessions
}

// NewVectorMemory creates a new vector-based memory store.
// The embedder is required for generating embeddings.
// Optional VectorMemoryOptions can provide a custom VectorStore backend.
func NewVectorMemory(embedder embedding.Embedder, opts ...func(*VectorMemoryOptions)) *VectorMemory {
	options := &VectorMemoryOptions{}
	for _, opt := range opts {
		opt(options)
	}

	vm := &VectorMemory{
		embedder:    embedder,
		sessionsSet: make(map[string]struct{}),
	}

	if options.Store != nil {
		vm.store = options.Store
		vm.ownsStore = false
	} else {
		// Create default in-memory store
		vm.store = memorystore.New()
		vm.ownsStore = true
	}

	return vm
}

// WithStore sets a custom VectorStore backend.
func WithStore(store vectorstore.VectorStore) func(*VectorMemoryOptions) {
	return func(o *VectorMemoryOptions) {
		o.Store = store
	}
}

// Store persists messages with their vector embeddings.
func (vm *VectorMemory) Store(ctx context.Context, sessionID string, messages []message.Message) error {
	if len(messages) == 0 {
		return nil
	}

	// Extract text from messages for embedding
	texts := make([]string, len(messages))
	for i, msg := range messages {
		if msg == nil {
			return fmt.Errorf("nil message at index %d", i)
		}
		texts[i] = extractText(msg)
	}

	// Generate embeddings
	embeddings, err := vm.embedder.EmbedBatch(ctx, texts)
	if err != nil {
		return fmt.Errorf("failed to generate embeddings: %w", err)
	}

	if len(embeddings) != len(messages) {
		return fmt.Errorf("embedder returned %d vectors for %d messages", len(embeddings), len(messages))
	}
	// Create documents for vector store
	baseTime := time.Now()
	docs := make([]vectorstore.Document, len(messages))

	for i, msg := range messages {
		// Serialize message for storage
		wire := message.ToSerializable(msg)
		msgData, err := json.Marshal(wire)
		if err != nil {
			return fmt.Errorf("failed to serialize message: %w", err)
		}

		ts := baseTime.Add(time.Duration(i) * time.Nanosecond)
		docs[i] = vectorstore.Document{
			ID:        uuid.New().String(),
			Content:   texts[i],
			Embedding: embeddings[i],
			Timestamp: ts,
			Metadata: vectorstore.Metadata{
				metaKeyMessageType: string(msg.Type()),
				metaKeyMessageData: string(msgData),
				metaKeyTimestamp:   ts.Format(time.RFC3339Nano),
			},
		}
		for k, v := range wire.Metadata {
			if str, ok := v.(string); ok {
				docs[i].Metadata["user."+k] = str
			}
		}
	}
	vm.sessionsMu.Lock()
	defer vm.sessionsMu.Unlock()
	if err := vm.store.Add(ctx, docs, func(o *vectorstore.AddOptions) { o.Namespace = sessionID }); err != nil {
		return err
	}
	vm.sessionsSet[sessionID] = struct{}{}
	return nil
}

// ErrUnsupportedNamespace means a backend lacks exhaustive listing or deletion.
var ErrUnsupportedNamespace = errors.New("memory: vector store lacks requested namespace operation")

// Recall returns the closest matches for a query, or the newest messages otherwise.
func (vm *VectorMemory) Recall(ctx context.Context, sessionID string, filter RecallFilter) ([]message.Message, error) {
	filter.Normalize()
	if filter.Query == "" {
		scanner, ok := vm.store.(interface {
			ScanNamespace(context.Context, string) ([]vectorstore.Document, error)
		})
		if !ok {
			return nil, fmt.Errorf("%w: ScanNamespace", ErrUnsupportedNamespace)
		}
		docs, err := scanner.ScanNamespace(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		sort.Slice(docs, func(i, j int) bool {
			a, b := docs[i], docs[j]
			if a.Timestamp.Equal(b.Timestamp) {
				return a.ID < b.ID
			}
			return a.Timestamp.After(b.Timestamp)
		})
		return matchingMessages(docs, filter)
	}
	query, err := vm.embedder.Embed(ctx, filter.Query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	opts := vectorstore.SearchOptions{K: filter.K, Namespace: sessionID, MinScore: filter.MinScore, Filter: vectorstore.Filter{}}
	if len(filter.Types) > 0 {
		types := make([]any, len(filter.Types))
		for i, t := range filter.Types {
			types[i] = string(t)
		}
		opts.Filter[metaKeyMessageType] = types
	}
	for k, v := range filter.Metadata {
		opts.Filter["user."+k] = v
	}
	// Grow the candidate set only when post-filtering discarded matches.
	for {
		docs, err := vm.store.Search(ctx, query, opts)
		if err != nil {
			return nil, fmt.Errorf("search vector store: %w", err)
		}
		out, err := matchingMessages(docs, filter)
		if err != nil || len(out) >= filter.K || len(docs) < opts.K {
			return out, err
		}
		if opts.K > math.MaxInt/2 {
			return nil, errors.New("memory: search size overflow")
		}
		opts.K *= 2
	}
}

func matchingMessages(docs []vectorstore.Document, filter RecallFilter) ([]message.Message, error) {
	out := make([]message.Message, 0, min(len(docs), filter.K))
	for _, doc := range docs {
		if filter.After != nil && doc.Timestamp.Before(*filter.After) || filter.Before != nil && doc.Timestamp.After(*filter.Before) {
			continue
		}
		if len(filter.Types) > 0 {
			typ, _ := doc.Metadata[metaKeyMessageType].(string)
			if !containsType(filter.Types, message.Type(typ)) {
				continue
			}
		}
		if !matchesDocumentMetadata(doc.Metadata, filter.Metadata) {
			continue
		}
		raw, _ := doc.Metadata[metaKeyMessageData].(string)
		msg, err := message.UnmarshalMessage([]byte(raw))
		if err != nil {
			return nil, fmt.Errorf("read memory %q: %w", doc.ID, err)
		}
		out = append(out, msg)
		if len(out) == filter.K {
			break
		}
	}
	return out, nil
}

// Clear removes a session only if its backend supports exhaustive deletion.
func (vm *VectorMemory) Clear(ctx context.Context, sessionID string) error {
	clearer, ok := vm.store.(interface {
		ClearNamespace(context.Context, string) error
	})
	if !ok {
		return fmt.Errorf("%w: ClearNamespace", ErrUnsupportedNamespace)
	}
	vm.sessionsMu.Lock()
	defer vm.sessionsMu.Unlock()
	if err := clearer.ClearNamespace(ctx, sessionID); err != nil {
		return err
	}
	delete(vm.sessionsSet, sessionID)
	return nil
}

// Sessions lists sessions written successfully through this instance.
func (vm *VectorMemory) Sessions(ctx context.Context) ([]string, error) {
	vm.sessionsMu.RLock()
	defer vm.sessionsMu.RUnlock()

	sessions := make([]string, 0, len(vm.sessionsSet))
	for sessionID := range vm.sessionsSet {
		sessions = append(sessions, sessionID)
	}
	sort.Strings(sessions)
	return sessions, nil
}

// Close releases resources if the store was created internally.
func (vm *VectorMemory) Close() error {
	if vm.ownsStore && vm.store != nil {
		return vm.store.Close()
	}
	return nil
}

// Helper functions

func extractText(msg message.Message) string {
	parts := msg.Parts()
	if len(parts) == 0 {
		return ""
	}

	var text string
	for _, part := range parts {
		if textPart, ok := part.(message.TextPart); ok {
			if text != "" {
				text += " "
			}
			text += textPart.Text
		}
	}
	return text
}

func containsType(types []message.Type, t message.Type) bool {
	for _, typ := range types {
		if typ == t {
			return true
		}
	}
	return false
}

func matchesDocumentMetadata(meta vectorstore.Metadata, filter map[string]string) bool {
	for key, value := range filter {
		if meta["user."+key] != value {
			return false
		}
	}
	return true
}
