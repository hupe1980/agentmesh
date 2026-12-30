// Package s3vectors stores embeddings in an Amazon S3 vector index.
//
// [New] accepts an AWS SDK client, vector bucket name and index name.
// Use a fresh index when upgrading from the old unscoped layout. Leave
// agentmeshScope filterable and prefix user field names with m_ when
// configuring non-filterable fields. Use logical field names in Go filters.
//
// A physical key includes the encoded namespace, a dot and the logical ID.
// Every query filters on the encoded namespace, even the empty partition.
// Use strings for integer identifiers larger than 53 bits. Insert-only writes
// and queries requesting embeddings return [errors.ErrUnsupported].
package s3vectors
