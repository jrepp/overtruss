// Package good treats the wrong type as an error path.
package good

// Name reports whether v is a string and returns it.
func Name(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}
