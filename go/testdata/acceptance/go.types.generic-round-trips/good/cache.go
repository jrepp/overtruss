// Package cache says its type in its signature.
package cache

type cache[V any] struct{ items map[string]V }

func (c cache[V]) get(key string) (V, bool) {
	v, ok := c.items[key]
	return v, ok
}

func size(c cache[int]) int {
	n, _ := c.get("size")
	return n
}

type describer interface{ Describe() string }

func describe(v describer) string { return v.Describe() }

// asError asserts a value that was any before it arrived: there is no
// function of this package to give a type parameter.
func asError(v any) (error, bool) {
	err, ok := v.(error)
	return err, ok
}

var _, _, _ = size, describe, asError
