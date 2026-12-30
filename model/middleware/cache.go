package middleware

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"iter"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
)

const maxAnswerBytes = 64 << 10

// CacheMiddleware reuses exact, complete text answers within one trusted
// partition and wrapped executor. It is safe to share across callers.
type CacheMiddleware struct {
	capacity int
	scope    func(context.Context) string

	mu         sync.Mutex
	entries    map[cacheKey]*list.Element
	recent     list.List
	executors  uint64
	generation uint64
}

type cacheKey struct {
	executor uint64
	digest   [sha256.Size]byte
}

type cacheEntry struct {
	key          cacheKey
	text, finish string
}

// NewCacheMiddleware limits the entire cache to capacity entries, each with
// up to 64 KiB of answer text. The least recently used entry is evicted first.
// Nonpositive capacity, a nil resolver or a blank scope disables reuse.
//
// Resolve scope from trusted context on every call. Include the authorized
// audience and a revision for any changing model, routing or policy inputs.
// Place authorization and request transformations outside this middleware.
// Use it only when the same input can safely receive a previous answer.
func NewCacheMiddleware(capacity int, scope func(context.Context) string) *CacheMiddleware {
	return &CacheMiddleware{capacity: capacity, scope: scope, entries: make(map[cacheKey]*list.Element)}
}

// Wrap creates a distinct partition for the executor. Only plain text requests
// without tools, schema, metadata or streaming are eligible. On a hit, Metadata
// contains cache_hit=true and Usage is nil because no provider ran.
func (m *CacheMiddleware) Wrap(next model.Executor) model.Executor {
	m.mu.Lock()
	m.executors++
	id := m.executors
	m.mu.Unlock()
	return model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			key, ok := m.key(ctx, id, req)
			if !ok {
				if err := ctx.Err(); err != nil {
					yield(nil, err)
					return
				}
				next.Generate(ctx, req)(yield)
				return
			}
			hit, generation := m.lookup(key)
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			if hit != nil {
				yield(&model.Response{
					Message:      message.NewAIMessageFromText(hit.text),
					FinishReason: hit.finish,
					Metadata:     map[string]any{"cache_hit": true},
				}, nil)
				return
			}
			m.generate(ctx, next, req, key, generation, yield)
		}
	})
}

func (m *CacheMiddleware) generate(ctx context.Context, next model.Executor, req *model.Request, key cacheKey, generation uint64, yield func(*model.Response, error) bool) {
	a := runAttempt(ctx, next, req, yield)
	if a.err != nil {
		yield(nil, a.err)
		return
	}
	if a.final == nil { // The consumer stopped on a preview.
		return
	}
	if a.visible {
		yield(a.final, nil)
		return
	}
	// Capture immutable fields before handing the response to the caller.
	text, ok := answerText(a.final)
	finish := a.final.FinishReason
	if !yield(a.final, nil) || !ok || ctx.Err() != nil {
		return
	}
	// A short substring can retain a much larger provider buffer.
	m.store(generation, &cacheEntry{key: key, text: strings.Clone(text), finish: strings.Clone(finish)})
}

func answerText(r *model.Response) (string, bool) {
	if _, ok := r.Message.(*message.AIMessage); !ok || r.Reasoning != "" || r.Logprobs != nil || len(r.Metadata) > 0 {
		return "", false
	}
	switch r.FinishReason {
	case "", "stop", "STOP", "end_turn", "stop_sequence":
		text, ok := plainText(r.Message)
		return text, ok && len(text) <= maxAnswerBytes && strings.TrimSpace(text) != ""
	default:
		return "", false
	}
}

func plainText(msg message.Message) (string, bool) {
	switch msg.(type) {
	case *message.HumanMessage, *message.SystemMessage, *message.AIMessage:
	default:
		return "", false
	}
	if validate.NotNil(msg, "message") != nil {
		return "", false
	}
	sm := message.ToSerializable(msg)
	if len(sm.Metadata) > 0 || sm.Name != "" || len(sm.ToolCalls) > 0 || len(sm.Parts) != 1 || sm.Parts[0].Kind != message.PartKindText {
		return "", false
	}
	text, ok := sm.Parts[0].Data["text"].(string)
	return text, ok && utf8.ValidString(text)
}

func (m *CacheMiddleware) key(ctx context.Context, executor uint64, req *model.Request) (cacheKey, bool) {
	if m.capacity <= 0 || m.scope == nil || req == nil || req.Stream || len(req.Tools) > 0 || req.OutputSchema != nil || len(req.Metadata) > 0 || len(req.Messages) == 0 {
		return cacheKey{}, false
	}
	scope := m.scope(ctx)
	if strings.TrimSpace(scope) == "" {
		return cacheKey{}, false
	}

	// Prefix every field with its byte length so text cannot change where a
	// role, turn or instruction ends. Hold only the digest after lookup.
	h := sha256.New()
	write := func(s string) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(s)))
		h.Write(size[:])
		h.Write([]byte(s))
	}
	write(scope)
	write(req.Instructions)
	for _, msg := range req.Messages {
		text, ok := plainText(msg)
		if !ok {
			return cacheKey{}, false
		}
		write(string(msg.Type()))
		write(text)
	}
	key := cacheKey{executor: executor}
	h.Sum(key.digest[:0])
	return key, true
}

func (m *CacheMiddleware) lookup(key cacheKey) (*cacheEntry, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if elem := m.entries[key]; elem != nil {
		m.recent.MoveToFront(elem)
		return elem.Value.(*cacheEntry), m.generation
	}
	return nil, m.generation
}

func (m *CacheMiddleware) store(generation uint64, entry *cacheEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Clear may have invalidated this generation, or another concurrent
	// request may already have filled the same key.
	if m.generation != generation || m.entries[entry.key] != nil {
		return
	}
	if len(m.entries) >= m.capacity {
		oldest := m.recent.Remove(m.recent.Back()).(*cacheEntry)
		delete(m.entries, oldest.key)
	}
	m.entries[entry.key] = m.recent.PushFront(entry)
}

// Clear removes all entries and prevents outstanding misses from refilling them.
func (m *CacheMiddleware) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.generation++
	clear(m.entries)
	m.recent.Init()
}

// Size returns the number of entries retained across all partitions.
func (m *CacheMiddleware) Size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}
