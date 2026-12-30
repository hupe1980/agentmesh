package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/internal/memoryrecord"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/vectorstore"
	memorystore "github.com/hupe1980/agentmesh/vectorstore/memory"
)

// Metadata keys for VectorStore documents.
const (
	metaKeySession     = memoryrecord.Session
	metaKeyMessageType = "_msg_type"
	metaKeyMessageData = "_msg_data"
	metaKeyTimestamp   = memoryrecord.Timestamp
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
	lastTime    time.Time
	sessionsSet map[string]struct{} // track known sessions
}

// NewVectorMemory creates a new vector-based memory store.
// The embedder is required for generating embeddings.
// A store supplied with [WithStore] remains caller-owned. Recent reads
// require ScanNamespace and session clearing requires ClearNamespace.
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
	if err := checkSession(ctx, sessionID); err != nil {
		return err
	}
	if len(messages) == 0 {
		return nil
	}

	// Extract text from messages for embedding
	texts := make([]string, len(messages))
	for i, msg := range messages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := validate.NotNil(msg, "message"); err != nil {
			return fmt.Errorf("message %d: %w", i, err)
		}
		texts[i] = extractText(msg)
	}

	// Generate embeddings
	if err := vm.validateBackend(); err != nil {
		return err
	}
	embeddings, err := vm.embedder.EmbedBatch(ctx, texts)
	if err != nil {
		return fmt.Errorf("failed to generate embeddings: %w", err)
	}

	if len(embeddings) != len(messages) {
		return fmt.Errorf("embedder returned %d vectors for %d messages", len(embeddings), len(messages))
	}
	docs, err := vm.encodeMessages(ctx, sessionID, messages, texts, embeddings)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := vm.store.Add(ctx, docs, func(o *vectorstore.AddOptions) { o.Namespace = sessionID }); err != nil {
		return err
	}
	vm.sessionsMu.Lock()
	vm.sessionsSet[sessionID] = struct{}{}
	vm.sessionsMu.Unlock()
	return nil
}

func (vm *VectorMemory) encodeMessages(ctx context.Context, sessionID string, messages []message.Message, texts []string, embeddings []embedding.Vector) ([]vectorstore.Document, error) {
	// Create documents for vector store
	vm.sessionsMu.Lock()
	baseTime := time.Now().UTC()
	if !baseTime.After(vm.lastTime) {
		baseTime = vm.lastTime.Add(time.Nanosecond)
	}
	vm.lastTime = baseTime.Add(time.Duration(len(messages) - 1))
	vm.sessionsMu.Unlock()
	docs := make([]vectorstore.Document, len(messages))

	for i, msg := range messages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Serialize message for storage
		wire := message.ToSerializable(msg)
		msgData, err := json.Marshal(wire)
		if err != nil {
			return nil, fmt.Errorf("failed to serialize message: %w", err)
		}

		ts := baseTime.Add(time.Duration(i) * time.Nanosecond)
		docs[i] = vectorstore.Document{
			ID:        uuid.New().String(),
			Content:   texts[i],
			Embedding: embeddings[i],
			Timestamp: ts,
			Metadata: vectorstore.Metadata{
				metaKeySession:     sessionID,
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
	return docs, nil
}

// ErrUnsupportedNamespace means a backend lacks exhaustive listing or deletion.
var ErrUnsupportedNamespace = errors.New("memory: vector store lacks requested namespace operation")

// ErrSessionMismatch indicates an absent or foreign session marker in a result.
var ErrSessionMismatch = memoryrecord.ErrSessionMismatch

func (vm *VectorMemory) validateBackend() error {
	return validate.All(validate.NotNil(vm.embedder, "embedder"), validate.NotNil(vm.store, "vector store"))
}

// Recall returns the closest matches for a query, or the newest messages otherwise.
// For unfiltered recent reads the built-in in-memory store checks all session
// markers while retaining at most the requested number of candidates.
func (vm *VectorMemory) Recall(ctx context.Context, sessionID string, filter RecallFilter) ([]message.Message, error) {
	docs, err := vm.selectDocuments(ctx, sessionID, filter)
	if err != nil {
		return nil, err
	}
	return decodeMessages(ctx, docs)
}

// History combines recent messages with semantic matches by document ID.
// Select each set independently before putting the union in conversation order.
func (vm *VectorMemory) History(ctx context.Context, sessionID string, recent int, relevant RecallFilter) ([]message.Message, error) {
	if recent < 0 || relevant.Query == "" {
		return nil, errors.New("memory: history requires a query and a nonnegative recent count")
	}
	var docs []vectorstore.Document
	if recent > 0 {
		var err error
		docs, err = vm.selectDocuments(ctx, sessionID, RecallFilter{K: recent})
		if err != nil {
			return nil, err
		}
	}
	matches, err := vm.selectDocuments(ctx, sessionID, relevant)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(docs))
	for i := range docs {
		seen[docs[i].ID] = true
	}
	for i := range matches {
		if !seen[matches[i].ID] {
			docs = append(docs, matches[i])
			seen[matches[i].ID] = true
		}
	}
	slices.SortFunc(docs, memoryrecord.Compare)
	return decodeMessages(ctx, docs)
}

func (vm *VectorMemory) selectDocuments(ctx context.Context, sessionID string, filter RecallFilter) ([]vectorstore.Document, error) {
	if err := checkSession(ctx, sessionID); err != nil {
		return nil, err
	}
	if err := vm.validateBackend(); err != nil {
		return nil, err
	}
	if math.IsNaN(filter.MinScore) || math.IsInf(filter.MinScore, 0) {
		return nil, errors.New("memory: nonfinite score threshold")
	}
	filter.Normalize()
	if filter.Query != "" {
		return vm.search(ctx, sessionID, filter)
	}
	// A wrapper may enforce its own ScanNamespace policy. Only use the
	// direct local path when no predicate could change the winning set.
	if store, ok := vm.store.(*memorystore.Store); ok && filter.After == nil && filter.Before == nil && len(filter.Types) == 0 && len(filter.Metadata) == 0 {
		docs, err := store.RecentMessages(ctx, sessionID, filter.K)
		if err != nil {
			return nil, err
		}
		return matchingDocuments(ctx, docs, filter)
	}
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
	if err := validateResults(ctx, sessionID, docs); err != nil {
		return nil, err
	}
	slices.SortFunc(docs, memoryrecord.NewestFirst)
	return matchingDocuments(ctx, docs, filter)
}

func (vm *VectorMemory) search(ctx context.Context, sessionID string, filter RecallFilter) ([]vectorstore.Document, error) {
	query, err := vm.embedder.Embed(ctx, filter.Query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	opts := vectorstore.SearchOptions{K: filter.K, Namespace: sessionID, MinScore: filter.MinScore, Filter: vectorstore.Filter{metaKeySession: sessionID}}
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
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		docs, err := vm.store.Search(ctx, query, opts)
		if err != nil {
			return nil, fmt.Errorf("search vector store: %w", err)
		}
		if err := validateResults(ctx, sessionID, docs); err != nil {
			return nil, err
		}
		out, err := matchingDocuments(ctx, docs, filter)
		if err != nil || len(out) >= filter.K || len(docs) < opts.K {
			return out, err
		}
		if opts.K > math.MaxInt/2 {
			return nil, errors.New("memory: search size overflow")
		}
		opts.K *= 2
	}
}

// Backends can ignore a filter or round timestamps. Verify the session and
// restore the original timestamp before sorting or deserializing any message.
func validateResults(ctx context.Context, sessionID string, docs []vectorstore.Document) error {
	for i := range docs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := memoryrecord.Validate(&docs[i], sessionID); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func matchingDocuments(ctx context.Context, docs []vectorstore.Document, filter RecallFilter) ([]vectorstore.Document, error) {
	out := docs[:0]
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if filter.After != nil && doc.Timestamp.Before(*filter.After) || filter.Before != nil && doc.Timestamp.After(*filter.Before) {
			continue
		}
		typ, _ := doc.Metadata[metaKeyMessageType].(string)
		if typ == "" {
			return nil, ErrMissingMessageType
		}
		if len(filter.Types) > 0 && !slices.Contains(filter.Types, message.Type(typ)) {
			continue
		}
		if !matchesDocumentMetadata(doc.Metadata, filter.Metadata) {
			continue
		}
		if filter.Query != "" && !(doc.Score >= filter.MinScore) {
			continue
		}
		out = append(out, doc)
		if len(out) == filter.K {
			break
		}
	}
	return out, nil
}

func decodeMessages(ctx context.Context, docs []vectorstore.Document) ([]message.Message, error) {
	out := make([]message.Message, 0, len(docs))
	for i := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, _ := docs[i].Metadata[metaKeyMessageData].(string)
		if raw == "" {
			return nil, ErrMissingMessageData
		}
		msg, err := message.UnmarshalMessage([]byte(raw))
		if err != nil {
			return nil, fmt.Errorf("read memory: %w", err)
		}
		if string(msg.Type()) != docs[i].Metadata[metaKeyMessageType] {
			return nil, errors.New("memory: message type mismatch")
		}
		out = append(out, msg)
	}
	return out, nil
}

// Clear removes a session only if its backend supports exhaustive deletion.
func (vm *VectorMemory) Clear(ctx context.Context, sessionID string) error {
	if err := checkSession(ctx, sessionID); err != nil {
		return err
	}
	if err := vm.validateBackend(); err != nil {
		return err
	}
	clearer, ok := vm.store.(interface {
		ClearNamespace(context.Context, string) error
	})
	if !ok {
		return fmt.Errorf("%w: ClearNamespace", ErrUnsupportedNamespace)
	}
	if err := clearer.ClearNamespace(ctx, sessionID); err != nil {
		return err
	}
	vm.sessionsMu.Lock()
	delete(vm.sessionsSet, sessionID)
	vm.sessionsMu.Unlock()
	return nil
}

// Sessions lists sessions written successfully through this instance.
func (vm *VectorMemory) Sessions(ctx context.Context) ([]string, error) {
	vm.sessionsMu.RLock()
	defer vm.sessionsMu.RUnlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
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

func extractText(msg message.Message) string {
	var parts []string
	for _, p := range msg.Parts() {
		switch x := p.(type) {
		case message.TextPart:
			parts = append(parts, x.Text)
		case *message.TextPart:
			if x != nil {
				parts = append(parts, x.Text)
			}
		}
	}
	return strings.Join(parts, " ")
}

func matchesDocumentMetadata(meta vectorstore.Metadata, filter map[string]string) bool {
	for key, value := range filter {
		if meta["user."+key] != value {
			return false
		}
	}
	return true
}
