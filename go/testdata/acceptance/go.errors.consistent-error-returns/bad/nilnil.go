package bad

// Entry is a lookup result.
type Entry struct{ Name string }

// Find returns neither a value nor an error when the entry is missing.
func Find(entries map[string]*Entry, name string) (*Entry, error) {
	if entry, ok := entries[name]; ok {
		return entry, nil
	}
	return nil, nil
}
