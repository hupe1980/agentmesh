package middleware

import (
	"context"
	"crypto/sha256"

	"encoding/json"
	"iter"
	"sync"
	"sync/atomic"

	"github.com/hupe1980/agentmesh/message"

	"github.com/hupe1980/agentmesh/model"
)

// CacheMiddleware caches model responses to reduce redundant API calls.
// Uses request content hash as cache key. Only caches complete (non-streaming) responses.
type CacheMiddleware struct {
	cache  sync.Map
	scopes atomic.Uint64
}

// NewCacheMiddleware creates a new cache middleware.
func NewCacheMiddleware() *CacheMiddleware {
	return &CacheMiddleware{}
}

// Keep model identity separate even when middleware is reused across executors.
type cacheKey struct {
	scope  uint64
	digest [sha256.Size]byte
}

type cachedResponse struct {
	*model.Response
	Message *message.SerializableMessage
}

// Wrap isolates cached replies by executor and serialized prompt.
func (m *CacheMiddleware) Wrap(next model.Executor) model.Executor {
	scope := m.scopes.Add(1)
	return model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			key, ok := requestKey(scope, req)
			if !ok {
				next.Generate(ctx, req)(yield)
				return
			}
			if cached := m.lookup(key); cached != nil {
				yield(cached, nil)
				return
			}
			var snapshot []byte
			for resp, err := range next.Generate(ctx, req) {
				if err != nil {
					yield(nil, err)
					return
				}
				snapshot = nil
				if resp != nil && !resp.Partial && resp.Message != nil && !message.HasToolCalls(resp.Message) && len(resp.Metadata) == 0 {
					snapshot, _ = json.Marshal(cachedResponse{resp, message.ToSerializable(resp.Message)})
				}
				if !yield(resp, nil) {
					return
				}
			}
			if snapshot != nil && ctx.Err() == nil {
				m.cache.Store(key, snapshot)
			}
		}
	})
}

func requestKey(scope uint64, req *model.Request) (cacheKey, bool) {
	if req == nil || req.Stream || len(req.Tools) > 0 || req.OutputSchema != nil {
		return cacheKey{}, false
	}
	// Concrete messages keep content private. Marshaling the interface directly
	// collapses different prompts to the same JSON object.
	history := make([]*message.SerializableMessage, len(req.Messages))
	for i, msg := range req.Messages {
		history[i] = message.ToSerializable(msg)
	}
	data, err := json.Marshal(struct {
		*model.Request
		Messages []*message.SerializableMessage
	}{req, history})
	if err != nil {
		return cacheKey{}, false
	}
	return cacheKey{scope, sha256.Sum256(data)}, true
}

// Clear clears the cache.
func (m *CacheMiddleware) Clear() {
	m.cache.Clear()
}

// Size returns the approximate number of cached entries.
func (m *CacheMiddleware) Size() int {
	count := 0
	m.cache.Range(func(_, _ interface{}) bool {
		count++
		return true
	})
	return count
}

func (m *CacheMiddleware) lookup(key cacheKey) *model.Response {
	data, hit := m.cache.Load(key)
	if !hit {
		return nil
	}
	var cached cachedResponse
	if json.Unmarshal(data.([]byte), &cached) != nil || cached.Response == nil {
		return nil
	}
	msg, err := message.FromSerializable(cached.Message)
	if err != nil {
		return nil
	}
	cached.Response.Message = msg
	return cached.Response
}
