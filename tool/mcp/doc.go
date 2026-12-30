// Package mcp adapts Model Context Protocol sessions to AgentMesh tools.
//
// [NewToolset] discovers tools through a session factory. Use
// [NewInMemorySessionFactory] for local fixtures. Approve remote endpoints and
// child processes in host code, scope forwarded credentials, and treat
// returned data as untrusted input.
package mcp
