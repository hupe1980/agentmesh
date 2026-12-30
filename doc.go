// Package agentmesh is a Go library for building agents and workflows.
//
// Start with graph for explicit routing and typed state. Use agent for
// workflows that ask a model to select a tool, retrieve context or produce a
// structured response. Run and Resume are lazy iterators. Check each error,
// including one returned after a partial reply.
//
// Run a typed tool with a scripted model and no API key.
//
//	go run github.com/hupe1980/agentmesh/examples/quickstart@v0.1.0
//
// See https://hupe1980.github.io/agentmesh/docs/ for examples and recovery semantics.
package agentmesh
