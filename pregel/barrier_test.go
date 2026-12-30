package pregel

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestBarrierFrontier(t *testing.T) {
	var receives []int
	g := &testGraph{roots: []string{"A", "B"}, nodes: map[string]*testNode{
		"A": {name: "A", compute: func(v *VertexContext[*testState, testMessage], _ []Message[testMessage]) error {
			v.Send(Message[testMessage]{From: "A", To: "B"})
			return nil
		}},
		"B": {name: "B", compute: func(_ *VertexContext[*testState, testMessage], in []Message[testMessage]) error {
			receives = append(receives, len(in))
			return nil
		}},
	}}
	rt, err := NewRuntime(g, WithMaxWorkers[*testState, testMessage](1))
	if err != nil {
		t.Fatal(err)
	}
	if err = runToCompletion(context.Background(), rt); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(receives, []int{0, 1}) {
		t.Fatalf("B received %v want [0 1]", receives)
	}
}
func TestBarrierErrors(t *testing.T) {
	rt, _ := NewRuntime[mockState, mockMessage](&errorGraph{})
	n := 0
	for _, err := range rt.Run(context.Background()) {
		if err != nil {
			n++
			t.Logf("error: %v", err)
		}
	}
	if n != 1 {
		t.Errorf("want one error, got %d", n)
	}
}
func TestBarrierCancel(t *testing.T) {
	g := &testGraph{roots: []string{"A"}, nodes: map[string]*testNode{
		"A": {name: "A", compute: func(v *VertexContext[*testState, testMessage], _ []Message[testMessage]) error {
			time.Sleep(time.Millisecond * 10)
			v.Send(Message[testMessage]{From: "A", To: "A"})
			return nil
		}},
	}}
	rt, _ := NewRuntime(g, WithMaxIterations[*testState, testMessage](10))
	for range rt.Run(context.Background()) {
		break
	}
	if rt.Stats().Vertices > 2 {
		t.Errorf("early break still ran %d vertices", rt.Stats().Vertices)
	}
}
func TestBarrierWorkerPanic(t *testing.T) {
	for i := 0; i < 50; i++ {
		ctx := context.Background()
		pool, err := NewWorkerPool(ctx, WorkerPoolConfig{WorkerCount: 1}, func(context.Context, string) error { panic("expected test panic") })
		if err != nil {
			t.Fatal(err)
		}
		pool.Submit(ctx, "one")
		if err := pool.Wait(); err == nil {
			t.Fatalf("missed panic at iteration %d", i)
		}
	}
}
func TestBarrierClose(t *testing.T) {
	b := NewInMemoryMessageBus[int](1, time.Second, nil)
	ctx := context.Background()
	msg := []Message[int]{{To: "B", Data: 1}}
	if err := b.Send(ctx, msg); err != nil {
		t.Fatal(err)
	}
	done := make(chan any, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- p
			}
		}()
		done <- b.Send(ctx, msg)
	}()
	time.Sleep(time.Millisecond * 20)
	b.Close()
	if e := <-done; e != ErrMessageBusClosed {
		t.Fatalf("got %v, want closed error", e)
	}
}

func TestCancellationPreservesSeed(t *testing.T) {
	n := 0
	g := &testGraph{nodes: map[string]*testNode{"A": {name: "A", compute: func(v *VertexContext[*testState, testMessage], msgs []Message[testMessage]) error {
		n += len(msgs)
		return nil
	}}}}
	rt, _ := NewRuntime(g)
	if err := rt.Deliver(t.Context(), Message[testMessage]{To: "A"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := runToCompletion(ctx, rt); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := runToCompletion(t.Context(), rt); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("first run cancelled before start, retry processed %d of 1 seeded messages", n)
	}
}

func TestStepOverflowBeforeDispatch(t *testing.T) {
	n := 0
	g := &testGraph{roots: []string{"A"}, nodes: map[string]*testNode{"A": {name: "A", compute: func(v *VertexContext[*testState, testMessage], msgs []Message[testMessage]) error { n++; return nil }}}}
	rt, _ := NewRuntime(g, WithInitialSuperstep[*testState, testMessage](math.MaxInt64))
	err := runToCompletion(t.Context(), rt)
	if n != 0 || err == nil {
		t.Fatalf("calls=%d, step=%d err=%v", n, rt.CurrentSuperstep(), err)
	}
}

func TestRepeatedSeedOverflow(t *testing.T) {
	g := &testGraph{}
	rt, _ := NewRuntime(g, WithMaxMailboxSize[*testState, testMessage](1))
	if err := rt.Deliver(t.Context(), Message[testMessage]{To: "A"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := rt.Deliver(ctx, Message[testMessage]{To: "A"}); !errors.Is(err, ErrMailboxFull) {
		t.Fatalf("repeated seeding overflow: %v", err)
	}
}
