package viz

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInspectorOrigin(t *testing.T) {
	s, err := NewServer(Config{EventBufferSize: 2})
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:8080", s.config.Addr)
	require.Equal(t, 2, s.eventStore.maxSize)
	for _, tc := range []struct {
		method, path, origin string
		status               int
	}{
		{http.MethodPost, "/api/graphs/example/run", "https://other.example", 403},
		{http.MethodGet, "/ws", "https://other.example", 403},
		{http.MethodGet, "/api/graphs", "https://example.com", 403},
		{http.MethodGet, "/api/graphs", "null", 403},
		{http.MethodGet, "/api/graphs", "http://example.com", 200},
		{http.MethodGet, "/api/graphs", "", 200},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.path)
	}
	_, err = NewServer(Config{EventBufferSize: -1})
	require.Error(t, err)
}

func TestEventPagination(t *testing.T) {
	s, err := NewServer(Config{EventBufferSize: 2})
	require.NoError(t, err)
	for i := range 3 {
		require.NoError(t, s.eventStore.Append(ExecutionEvent{RunID: "r", Superstep: i, Timestamp: time.Unix(int64(i), 0)}))
	}
	for qs, count := range map[string]int{"offset=1": 2, "start_time=1970-01-01T00:00:02Z": 1} {
		w := httptest.NewRecorder()
		s.handleRunEvents(w, httptest.NewRequest(http.MethodGet, "/?"+qs, nil), "r")
		require.Equal(t, 200, w.Code)
		var page struct {
			Total  int
			Events []ExecutionEvent
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
		require.Equal(t, count, page.Total)
		require.Len(t, page.Events, 1)
		require.Equal(t, 2, page.Events[0].Superstep)
	}
	for _, qs := range []string{"offset=-1", "limit=x", "start_time=invalid"} {
		w := httptest.NewRecorder()
		s.handleRunEvents(w, httptest.NewRequest(http.MethodGet, "/?"+qs, nil), "r")
		require.Equal(t, 400, w.Code)
	}
}
