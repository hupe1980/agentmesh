// Package agentmesh is a Go library for building agents and workflows.
//
// Start with graph for explicit routing and typed state. Use agent for
// workflows that ask a model to select a tool, retrieve context or produce a
// structured response. Map a slice with graph.NewMapNode or schedule the
// next step with graph.Cmd().WaitUntil. The host owns wake-ups.
// Run, Resume and Continue return lazy iterators. Check each error,
// including one returned after a partial reply.
//
// Run a typed tool with a scripted model and no API key.
//
//	go run github.com/hupe1980/agentmesh/examples/quickstart@v0.3.0
//
// See https://hupe1980.github.io/agentmesh/docs/ for examples and recovery semantics.
package agentmesh
