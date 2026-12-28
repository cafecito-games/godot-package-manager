package packager

import (
	"maps"
	"slices"
)

// sortedKeys returns a map's keys in ascending order. Every map this package
// walks is visited through it, so diagnostics, archive membership, and the
// emitted index never depend on map iteration order.
func sortedKeys[Value any](table map[string]Value) []string {
	return slices.Sorted(maps.Keys(table))
}
