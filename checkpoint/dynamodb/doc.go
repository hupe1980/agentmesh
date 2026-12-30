// Package dynamodb stores versioned checkpoints keyed by run ID and superstep.
//
// [NewCheckpointer] accepts an application-supplied client. Loading a run uses
// its partition. Listing pending approvals scans projected keys and status,
// then queries each candidate run. Grant Scan only to applications that need that
// administrative operation. Keep payloads within the service item limit.
package dynamodb
