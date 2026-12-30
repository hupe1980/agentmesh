// Package trace defines the tracing interfaces used by workflow integrations.
//
// Pass the caller's context through every operation to retain parent
// relationships. Configure exporters in the host and omit sensitive message
// contents from attributes.
package trace
