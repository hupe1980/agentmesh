// Package remote contains the physical naming and predicate conventions
// shared by remote vector adapters.
package remote

import "encoding/hex"

// Scope encodes every namespace, including the empty one, as a single
// nonempty lowercase token. The version marker excludes legacy records.
func Scope(namespace string) string {
	return "am1" + hex.EncodeToString([]byte(namespace))
}
