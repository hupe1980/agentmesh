package viz

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/internal/safego"
)

const (
	actionRun        = "run"
	fieldCheckpoints = "checkpoints"
	fieldCount       = "count"
	fieldRunID       = "run_id"
	fieldState       = "state"
	fieldStatus      = "status"
	fieldSuiteID     = "suite_id"
	fieldSuperstep   = "superstep"
	fieldTestName    = "test_name"
	messageControl   = "control"
	messageEvent     = "event"
	messageLifecycle = "lifecycle"
	statusAccepted   = "accepted"
	statusCompleted  = "completed"
	statusDeleted    = "deleted"
	statusReceived   = "received"
)

// generateRunID creates a unique run identifier using cryptographic randomness.
func generateRunID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// Fallback to timestamp-based ID if crypto fails
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

//go:embed ui/static/*
var staticFiles embed.FS

// getStaticFS returns the filesystem for static files
func getStaticFS() (fs.FS, error) {
	return fs.Sub(staticFiles, "ui/static")
}

// Server provides graph visualization and debugging capabilities.
// It serves a web UI for monitoring graph execution, viewing events, and debugging state.
type Server struct {
	config             Config
	registry           *Registry
	eventStore         *EventStore
	wsHub              *WebSocketHub
	httpServer         *http.Server
	testRunner         *TestRunner
	analyticsCollector *AnalyticsCollector

	mu                   sync.RWMutex
	activeRuns           map[string]*RunController
	executionControllers map[string]*ExecutionController
	graphStateTrackers   map[string]*GraphStateTracker
	testSuites           map[string]*TestSuite
	testRuns             map[string]*TestRun
}

// Config configures the visualization server.
type Config struct {
	Addr            string                  // HTTP listen address (default: "127.0.0.1:8080")
	EventBufferSize int                     // Maximum events per run (default: 10000)
	Checkpointer    checkpoint.Checkpointer // Checkpoint storage for time-travel debugging
	StaticDir       string                  // Custom UI directory (optional, for development)
}

// NewServer creates a new visualization server with the given configuration.
func NewServer(config Config) (*Server, error) {
	// Apply defaults
	if config.Addr == "" {
		config.Addr = "127.0.0.1:8080"
	}
	if config.EventBufferSize < 0 {
		return nil, fmt.Errorf("negative event buffer size")
	}
	if config.EventBufferSize == 0 {
		config.EventBufferSize = 10000
	}
	if config.Checkpointer == nil {
		config.Checkpointer = checkpoint.NewInMemoryCheckpointer()
	}

	server := &Server{
		config:               config,
		registry:             NewRegistry(),
		eventStore:           NewEventStore(config.EventBufferSize),
		wsHub:                NewWebSocketHub(),
		activeRuns:           make(map[string]*RunController),
		executionControllers: make(map[string]*ExecutionController),
		graphStateTrackers:   make(map[string]*GraphStateTracker),
		testSuites:           make(map[string]*TestSuite),
		testRuns:             make(map[string]*TestRun),
	}

	server.testRunner = NewTestRunner(server)
	server.analyticsCollector = NewAnalyticsCollector(server.eventStore)

	// Setup HTTP routes
	mux := http.NewServeMux()
	server.setupRoutes(mux)
	server.httpServer = &http.Server{
		Addr:              config.Addr,
		Handler:           sameOrigin(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	return server, nil
}

// Start starts the HTTP and WebSocket servers.
// It blocks until the context is canceled or an error occurs.
func (s *Server) Start(ctx context.Context) error {
	// Start WebSocket hub
	go s.wsHub.Run()

	// Start HTTP server in goroutine
	errCh := make(chan error, 1)
	go func() {
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	// Wait for context cancellation or error
	select {
	case <-ctx.Done():
		return s.httpServer.Shutdown(context.Background())
	case err := <-errCh:
		return err
	}
}

// Stop gracefully stops the server.
func (s *Server) Stop(ctx context.Context) error {
	s.wsHub.Stop()
	return s.httpServer.Shutdown(ctx)
}

// Register adds a runnable to the server.
// Use [NewGraphAdapter] for compiled graphs and agents.
func (s *Server) Register(id string, runnable Runnable) error {
	return s.registry.Register(id, runnable)
}

// Unregister removes a runnable from the server.
func (s *Server) Unregister(id string) error {
	return s.registry.Unregister(id)
}

// ExecuteGraph executes a registered graph with visualization enabled.
// Returns the run ID for tracking execution progress.
func (s *Server) ExecuteGraph(ctx context.Context, graphID string, input any) (string, error) {
	// A launched job outlives the HTTP request that started it.
	id, run, err := s.prepareRun(context.WithoutCancel(ctx), graphID, input)
	if err != nil {
		return "", err
	}
	go func() { _, _ = run() }()
	return id, nil
}

// prepareRun registers the attempt before exposing its ID. Tests call run
// synchronously so that cancellation, cleanup and the final outcome stay paired.
func (s *Server) prepareRun(ctx context.Context, graphID string, input any) (string, func() (any, error), error) {
	runnable, err := s.registry.Get(graphID)
	if err != nil {
		return "", nil, err
	}
	id := generateRunID()
	s.eventStore.InitRun(id, graphID)
	controller := newRunController(ctx, id, runnable)
	execution := NewExecutionController(controller.Context(), id)
	ctx = WithExecutionController(execution.Context(), execution)
	handler := NewGraphEventHandler(s, id)
	s.mu.Lock()
	s.activeRuns[id] = controller
	s.executionControllers[id] = execution
	s.graphStateTrackers[id] = handler.stateTracker
	s.mu.Unlock()

	// Do not attach this run's interceptor to a bus shared by other runs.
	bus := event.NewBus()
	if parent := event.BusFromContext(ctx); parent != nil {
		bus.Subscribe(event.HandlerFunc(func(c context.Context, e event.Event) error { parent.Publish(c, e); return nil }))
	}
	bus.Subscribe(NewExecutionInterceptor(handler))
	ctx = event.WithBus(ctx, bus)
	s.wsHub.BroadcastMessage(Message{Type: messageLifecycle, RunID: id, Data: map[string]any{fieldStatus: "started", "graph": graphID}})
	return id, func() (any, error) {
		defer func() {
			s.mu.Lock()
			delete(s.activeRuns, id)
			delete(s.executionControllers, id)
			delete(s.graphStateTrackers, id)
			s.mu.Unlock()
			execution.Stop()
			controller.cancel()
		}()
		var last any
		err := safego.Run(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			values, ok := input.(map[string]any)
			if !ok {
				values = map[string]any{"content": fmt.Sprint(input)}
			}
			for output, err := range runnable.Execute(ctx, values, graph.WithRunID(id)) {
				if err != nil {
					return err
				}
				last = output
			}
			return ctx.Err()
		})
		s.finishAttempt(id, attemptStatus(err))
		return last, err
	}, nil
}

func attemptStatus(err error) RunStatus {
	switch {
	case err == nil:
		return StatusCompleted
	case errors.As(err, new(*graph.WaitError)):
		return StatusWaiting
	case errors.As(err, new(*graph.InterruptError)):
		return StatusPaused
	case errors.Is(err, context.Canceled):
		return StatusCanceled
	default:
		return StatusFailed
	}
}

// GetEvents retrieves events for a specific run.
func (s *Server) GetEvents(runID string, fromStep int64) ([]ExecutionEvent, error) {
	return s.eventStore.GetEvents(runID, fromStep)
}

// CheckpointLoader returns a checkpoint loader for time-travel debugging.
func (s *Server) CheckpointLoader() *CheckpointLoader {
	return NewCheckpointLoader(s.config.Checkpointer, s.eventStore)
}

// StateDiffer returns a state differ for computing checkpoint diffs.
func (s *Server) StateDiffer() *StateDiffer {
	return NewStateDiffer()
}

// setupRoutes configures HTTP endpoints.
func (s *Server) setupRoutes(mux *http.ServeMux) {
	// Static files
	if s.config.StaticDir != "" {
		mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir(s.config.StaticDir))))
	} else {
		staticFS, _ := fs.Sub(staticFiles, "ui/static")
		mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))
	}

	// API endpoints
	mux.HandleFunc("/api/graphs", s.handleGraphs)
	mux.HandleFunc("/api/graphs/", s.handleGraph)
	mux.HandleFunc("/api/runs", s.handleRuns)
	mux.HandleFunc("/api/runs/", s.handleRun)
	mux.HandleFunc("/api/tests", s.handleTests)
	mux.HandleFunc("/api/tests/", s.handleTest)
	mux.HandleFunc("/api/golden/", func(w http.ResponseWriter, r *http.Request) {
		// Route to either handleGoldenFiles or handleGoldenFile based on path
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/golden/"), "/")
		switch {
		case len(parts) == 1 && parts[0] != "":
			s.handleGoldenFiles(w, r)
		case len(parts) >= 2:
			s.handleGoldenFile(w, r)
		default:
			http.Error(w, "Invalid golden file path", http.StatusBadRequest)
		}
	})
	mux.HandleFunc("/api/analytics/summary", s.handleAnalyticsSummary)
	mux.HandleFunc("/api/analytics/predict", s.handleCostPrediction)
	mux.HandleFunc("/api/openapi.yaml", s.handleOpenAPI)

	// WebSocket
	mux.HandleFunc("/ws", s.handleWebSocket)

	// UI root - serve index.html
	staticFS, err := getStaticFS()
	if err == nil {
		if s.config.StaticDir != "" {
			// Use custom directory for development
			mux.Handle("/", http.FileServer(http.Dir(s.config.StaticDir)))
		} else {
			// Use embedded files
			mux.Handle("/", http.FileServer(http.FS(staticFS)))
		}
	}
}

// sameOrigin confines browser requests to this inspector. Non-browser callers
// still require host-level access control when the service is shared.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Scheme != scheme || !strings.EqualFold(u.Host, r.Host) {
				http.Error(w, "cross-origin request", http.StatusForbidden)
				return
			}
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "cross-site request", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) finishAttempt(runID string, status RunStatus) {
	if s.eventStore.UpdateRunStatus(runID, status) != nil {
		return
	}
	run, err := s.eventStore.GetRun(runID)
	if err != nil {
		return
	}
	s.wsHub.BroadcastMessage(Message{Type: "run_status", RunID: runID, Data: map[string]any{actionRun: run}})
	s.wsHub.BroadcastMessage(Message{Type: messageLifecycle, RunID: runID, Data: map[string]any{fieldStatus: run.Status}})
}
