// Package bad panics on the wrong type.
package bad

// Name assumes v is a string.
func Name(v any) string {
	return v.(string)
}
