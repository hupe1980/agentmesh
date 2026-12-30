// Package agent constructs executable graphs from models, tools and
// retrievers.
//
// [NewReAct] alternates model and tool nodes. [NewRAG] retrieves context
// before generation. [NewSupervisor] delegates work. [NewConversational] adds
// session memory to a graph. A graph step budget counts node rounds, so one
// tool interaction can require multiple steps.
//
// Provide a context deadline, authorize tool operations in host code and
// handle terminal iterator errors. A provider can return partial output before
// failing.
package agent
