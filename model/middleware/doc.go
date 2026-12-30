// Package middleware provides reusable middleware for model executors.
//
// Available middleware:
//   - CacheMiddleware: Reuses exact text answers within trusted scopes and a fixed capacity
//   - RetryMiddleware: Retries generation failures only before visible output
//   - SchemaValidationMiddleware: Validates final answers, with correction attempts before visible output
//   - RateLimitMiddleware: Rate limits model calls to prevent quota exhaustion
//   - TokenCounterMiddleware: Tracks token usage across model calls
package middleware
