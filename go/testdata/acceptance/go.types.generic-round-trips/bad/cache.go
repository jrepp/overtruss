// Package cache erases a type and makes someone recover it.
package cache

type cache struct{ items map[string]any }

func (c cache) get(key string) any { return c.items[key] }

func size(c cache) int {
	return c.get("size").(int)
}

func describe(v any) string {
	switch v.(type) {
	case int:
		return "int"
	case string:
		return "string"
	}
	return "other"
}

var _, _ = size, describe
