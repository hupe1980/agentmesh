// Package schema builds and validates JSON schemas for structured model output.
//
// Use [NewOutputSchema] with a Go struct or a schema map. Pass the result
// to the model or agent and check the returned data with [NewValidator].
// The validator distinguishes a validation failure from an error preparing
// the schema. Check the error before reading [ValidationResult.Valid].
//
// Use graph.LastStructured or model.LastStructured to decode the final
// message. Enforce business rules in the application.
package schema
