package middleware

import (
	"context"
	"errors"
	"iter"
	"strings"
	"sync"
	"testing"

	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/tool"
	"github.com/stretchr/testify/require"
)

// countingExecutor creates an executor that counts how many times it's called.
func countingExecutor(response string, callCount *int) model.Executor {
	return model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			*callCount++
			yield(&model.Response{
				Message: message.NewAIMessageFromText(response),
				Partial: false,
			}, nil)
		}
	})
}

func BenchmarkCacheHit(b *testing.B) {
	m := NewCacheMiddleware(8, publicScope)
	var calls int
	exec := m.Wrap(countingExecutor("answer", &calls))
	req := &model.Request{Instructions: "Reply briefly.", Messages: []message.Message{message.NewHumanMessageFromText("question")}}
	ctx := b.Context()
	if _, err := model.Last(exec.Generate(ctx, req)); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := model.Last(exec.Generate(ctx, req)); err != nil {
			b.Fatal(err)
		}
	}
	if calls != 1 {
		b.Fatalf("expected one provider call, got %d", calls)
	}
}

func publicScope(context.Context) string { return "public-v1" }

func cacheRequest(text string) *model.Request {
	return &model.Request{Messages: []message.Message{message.NewHumanMessageFromText(text)}}
}

func cacheAnswer(t *testing.T, ctx context.Context, exec model.Executor, req *model.Request) *model.Response {
	t.Helper()
	r, err := model.Last(exec.Generate(ctx, req))
	require.NoError(t, err)
	return r
}

func TestCacheScope(t *testing.T) {
	type tenant struct{}
	scope := func(ctx context.Context) string {
		value, _ := ctx.Value(tenant{}).(string)
		return value
	}
	m := NewCacheMiddleware(8, scope)
	calls := 0
	exec := m.Wrap(model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			calls++
			yield(&model.Response{Message: message.NewAIMessageFromText(scope(ctx))}, nil)
		}
	}))
	req := cacheRequest("same")
	for _, name := range []string{"red-v1", "red-v1", "blue-v1", "red-v2", "red-v1"} {
		ctx := context.WithValue(t.Context(), tenant{}, name)
		require.Equal(t, name, cacheAnswer(t, ctx, exec, req).Message.String())
	}
	require.Equal(t, 3, calls)
	other := m.Wrap(countingExecutor("other", &calls))
	ctx := context.WithValue(t.Context(), tenant{}, "red-v1")
	require.Equal(t, "other", cacheAnswer(t, ctx, other, req).Message.String())
	require.Equal(t, 4, calls)
	for _, name := range []string{"", " ", ""} {
		cacheAnswer(t, context.WithValue(t.Context(), tenant{}, name), exec, req)
	}
	require.Equal(t, 7, calls)
	require.Equal(t, 4, m.Size())
	for _, disabled := range []*CacheMiddleware{NewCacheMiddleware(0, scope), NewCacheMiddleware(-1, scope), NewCacheMiddleware(2, nil), {}} {
		n := 0
		e := disabled.Wrap(countingExecutor("uncached", &n))
		for range 2 {
			cacheAnswer(t, ctx, e, req)
		}
		require.Equal(t, 2, n)
		require.Zero(t, disabled.Size())
	}
}

func TestCacheIdentity(t *testing.T) {
	m := NewCacheMiddleware(10, publicScope)
	var calls int
	exec := m.Wrap(countingExecutor("answer", &calls))
	questions := []*model.Request{
		cacheRequest("red"),
		cacheRequest("green"),
		{Messages: []message.Message{message.NewSystemMessageFromText("red")}},
		{Messages: []message.Message{message.NewAIMessageFromText("red")}},
		{Messages: []message.Message{message.NewHumanMessageFromText("red")}, Instructions: "green"},
		{Messages: []message.Message{message.NewHumanMessageFromText("red"), message.NewHumanMessageFromText("green")}},
		{Messages: []message.Message{message.NewHumanMessageFromText("green"), message.NewHumanMessageFromText("red")}},
		cacheRequest("red\ngreen"),
	}
	for range 2 {
		for _, q := range questions {
			cacheAnswer(t, t.Context(), exec, q)
		}
		require.Equal(t, len(questions), calls)
	}
}

func TestCacheCapacity(t *testing.T) {
	m := NewCacheMiddleware(2, publicScope)
	var calls int
	exec := m.Wrap(countingExecutor("answer", &calls))
	for _, item := range []struct {
		text     string
		expected int
	}{
		{"A", 1}, {"B", 2}, {"A", 2}, {"C", 3}, {"A", 3}, {"B", 4},
	} {
		cacheAnswer(t, t.Context(), exec, cacheRequest(item.text))
		require.Equal(t, item.expected, calls)
		require.LessOrEqual(t, m.Size(), 2)
	}
	other := m.Wrap(countingExecutor("other", &calls))
	cacheAnswer(t, t.Context(), other, cacheRequest("A"))
	require.Equal(t, 2, m.Size())
	m.Clear()
	require.Zero(t, m.Size())
	cacheAnswer(t, t.Context(), exec, cacheRequest("B"))
	require.Equal(t, 6, calls)
}

func TestCacheOwnership(t *testing.T) {
	m := NewCacheMiddleware(1, publicScope)
	text := strings.Repeat("x", 64<<10)
	original := &model.Response{Message: message.NewAIMessageFromText(text), FinishReason: "stop", Usage: &model.UsageInfo{TotalTokens: 42}}
	exec := m.Wrap(model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) { yield(original, nil) }
	}))
	req := cacheRequest("hello")
	for r, err := range exec.Generate(t.Context(), req) {
		require.NoError(t, err)
		require.Equal(t, 42, r.Usage.TotalTokens)
		r.Message = message.NewAIMessageFromText("changed")
		r.FinishReason = "length"
	}
	for range 2 {
		got := cacheAnswer(t, t.Context(), exec, req)
		require.Equal(t, text, got.Message.String())
		require.Equal(t, "stop", got.FinishReason)
		require.Nil(t, got.Usage)
		require.Equal(t, true, got.Metadata["cache_hit"])
		got.Message.(*message.AIMessage).Name = "changed"
		got.Message = message.NewAIMessageFromText("again")
		got.Metadata["cache_hit"] = false
	}
}

func TestCacheCancellation(t *testing.T) {
	m := NewCacheMiddleware(1, publicScope)
	var calls int
	exec := m.Wrap(countingExecutor("answer", &calls))
	req := cacheRequest("same")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 2 {
		r, err := model.Last(exec.Generate(ctx, req))
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, r)
		cacheAnswer(t, t.Context(), exec, req)
	}
	require.Equal(t, 1, calls)
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	for range exec.Generate(ctx, cacheRequest("cancel")) {
		cancel()
	}
	require.Equal(t, 1, m.Size())
	for range exec.Generate(t.Context(), cacheRequest("break")) {
		break
	}
	require.Equal(t, 1, m.Size())
	cacheAnswer(t, t.Context(), exec, req)
	require.Equal(t, 3, calls)

	for _, scope := range []string{"", "public"} {
		ctx, cancel := context.WithCancel(t.Context())
		m := NewCacheMiddleware(1, func(context.Context) string {
			cancel()
			return scope
		})
		e := m.Wrap(countingExecutor("unreachable", &calls))
		_, err := model.Last(e.Generate(ctx, req))
		cancel()
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, 3, calls)
	}
}

func TestCacheStopDuringPreview(t *testing.T) {
	m := NewCacheMiddleware(1, publicScope)
	exec := m.Wrap(model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			require.False(t, yield(&model.Response{Partial: true, Message: message.NewAIMessageFromText("preview")}, nil))
			require.ErrorIs(t, ctx.Err(), context.Canceled)
		}
	}))
	for range exec.Generate(t.Context(), cacheRequest("same")) {
		break
	}
	require.Zero(t, m.Size())
}

func TestCacheClearInFlight(t *testing.T) {
	m := NewCacheMiddleware(1, publicScope)
	var calls int
	exec := m.Wrap(countingExecutor("answer", &calls))
	req := cacheRequest("hello")
	for range exec.Generate(t.Context(), req) {
		m.Clear()
	}
	require.Zero(t, m.Size())
	cacheAnswer(t, t.Context(), exec, req)
	require.Equal(t, 2, calls)
}

func TestCacheEligibility(t *testing.T) {
	txt := message.NewHumanMessageFromText("question")
	for name, req := range map[string]*model.Request{
		"nil":              nil,
		"empty":            {},
		"nil message":      {Messages: []message.Message{nil}},
		"typed nil":        {Messages: []message.Message{(*message.AIMessage)(nil)}},
		"stream":           {Messages: []message.Message{txt}, Stream: true},
		"schema":           {Messages: []message.Message{txt}, OutputSchema: &schema.OutputSchema{}},
		"tools":            {Messages: []message.Message{txt}, Tools: []tool.Tool{nil}},
		"metadata":         {Messages: []message.Message{txt}, Metadata: map[string]any{"route": "A"}},
		"message metadata": {Messages: []message.Message{message.NewHumanMessageFromText("question", message.WithMetadata(map[string]any{"route": "A"}))}},
		"custom role":      {Messages: []message.Message{message.NewChatMessage("human", "question")}},
		"chunk":            {Messages: []message.Message{message.NewAIMessageChunk("preview")}},
		"file":             {Messages: []message.Message{message.NewHumanMessage(message.Parts{message.FilePart{File: message.FilePath{Path: "mutable"}}})}},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewCacheMiddleware(1, publicScope)
			calls := 0
			exec := m.Wrap(countingExecutor("answer", &calls))
			for range 2 {
				cacheAnswer(t, t.Context(), exec, req)
			}
			require.Zero(t, m.Size())
			require.Equal(t, 2, calls)
		})
	}
	toolProposal := message.NewAIMessageFromText("action")
	toolProposal.ToolCalls = []message.ToolCall{{Name: "send", ID: "one", Arguments: "{}"}}
	msg := message.NewAIMessageFromText("answer")
	final := &model.Response{Message: msg}
	preview := &model.Response{Message: msg, Partial: true}
	for _, tc := range []struct {
		name    string
		replies []*model.Response
		err     error
	}{
		{"empty stream", nil, model.ErrNoResponse},
		{"nil response", []*model.Response{nil}, model.ErrNoResponse},
		{"two finals", []*model.Response{final, final}, model.ErrNoResponse},
		{"preview only", []*model.Response{preview}, model.ErrNoResponse},
		{"unexpected previews", []*model.Response{preview, final}, nil},
		{"late failure", []*model.Response{final}, errors.New("late")},
		{"truncated", []*model.Response{{Message: msg, FinishReason: "length"}}, nil},
		{"unsupported stop", []*model.Response{{Message: msg, FinishReason: "unknown"}}, nil},
		{"proposal", []*model.Response{{Message: toolProposal}}, nil},
		{"human", []*model.Response{{Message: txt}}, nil},
		{"blank", []*model.Response{{Message: message.NewAIMessageFromText(" ")}}, nil},
		{"oversized", []*model.Response{{Message: message.NewAIMessageFromText(strings.Repeat("x", 1+64<<10))}}, nil},
		{"response metadata", []*model.Response{{Message: msg, Metadata: map[string]any{"trace": "one"}}}, nil},
		{"reasoning", []*model.Response{{Message: msg, Reasoning: "private"}}, nil},
		{"logprobs", []*model.Response{{Message: msg, Logprobs: &model.Logprobs{}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewCacheMiddleware(1, publicScope)
			calls := 0
			exec := m.Wrap(model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					calls++
					for _, r := range tc.replies {
						if !yield(r, nil) {
							return
						}
					}
					if tc.err != nil && !errors.Is(tc.err, model.ErrNoResponse) {
						yield(nil, tc.err)
					}
				}
			}))
			for range 2 {
				out, err := model.Collect(exec.Generate(t.Context(), cacheRequest("same")))
				require.ErrorIs(t, err, tc.err)
				if tc.err == nil {
					require.Len(t, out, len(tc.replies))
				}
			}
			require.Zero(t, m.Size())
			require.Equal(t, 2, calls)
		})
	}
}

func TestCacheConcurrent(t *testing.T) {
	m := NewCacheMiddleware(2, publicScope)
	var workers sync.WaitGroup
	const n = 12
	workers.Add(n)
	exec := m.Wrap(model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			workers.Done()
			workers.Wait()
			yield(&model.Response{Message: message.NewAIMessageFromText("answer")}, nil)
		}
	}))
	var done sync.WaitGroup
	req := cacheRequest("same")
	for range n {
		done.Go(func() {
			r, err := model.Last(exec.Generate(t.Context(), req))
			if err != nil || r.Message.String() != "answer" {
				t.Errorf("unexpected result %v, %v", r, err)
			}
		})
	}
	done.Wait()
	require.Equal(t, 1, m.Size())
}
