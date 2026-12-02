// Package bad has the same function twice.
package bad

// First collects the leading items.
func First(prefix string, items []string) []string {
	var out []string
	if len(items) > 0 && items[0] != "" {
		out = append(out, prefix+items[0])
	}
	if len(items) > 1 && items[1] != "" {
		out = append(out, prefix+items[1])
	}
	if len(items) > 2 && items[2] != "" {
		out = append(out, prefix+items[2])
	}
	if len(items) > 3 && items[3] != "" {
		out = append(out, prefix+items[3])
	}
	if len(items) > 4 && items[4] != "" {
		out = append(out, prefix+items[4])
	}
	if len(items) > 5 && items[5] != "" {
		out = append(out, prefix+items[5])
	}
	if len(items) > 6 && items[6] != "" {
		out = append(out, prefix+items[6])
	}
	if len(items) > 7 && items[7] != "" {
		out = append(out, prefix+items[7])
	}
	if len(items) > 8 && items[8] != "" {
		out = append(out, prefix+items[8])
	}
	if len(items) > 9 && items[9] != "" {
		out = append(out, prefix+items[9])
	}
	if len(items) > 10 && items[10] != "" {
		out = append(out, prefix+items[10])
	}
	if len(items) > 11 && items[11] != "" {
		out = append(out, prefix+items[11])
	}
	return out
}

// Second is First under another name.
func Second(prefix string, items []string) []string {
	var out []string
	if len(items) > 0 && items[0] != "" {
		out = append(out, prefix+items[0])
	}
	if len(items) > 1 && items[1] != "" {
		out = append(out, prefix+items[1])
	}
	if len(items) > 2 && items[2] != "" {
		out = append(out, prefix+items[2])
	}
	if len(items) > 3 && items[3] != "" {
		out = append(out, prefix+items[3])
	}
	if len(items) > 4 && items[4] != "" {
		out = append(out, prefix+items[4])
	}
	if len(items) > 5 && items[5] != "" {
		out = append(out, prefix+items[5])
	}
	if len(items) > 6 && items[6] != "" {
		out = append(out, prefix+items[6])
	}
	if len(items) > 7 && items[7] != "" {
		out = append(out, prefix+items[7])
	}
	if len(items) > 8 && items[8] != "" {
		out = append(out, prefix+items[8])
	}
	if len(items) > 9 && items[9] != "" {
		out = append(out, prefix+items[9])
	}
	if len(items) > 10 && items[10] != "" {
		out = append(out, prefix+items[10])
	}
	if len(items) > 11 && items[11] != "" {
		out = append(out, prefix+items[11])
	}
	return out
}
