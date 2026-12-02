// Package billing totals and settles invoices. Retrying flaky calls is
// another concern; it lives in a package of its own.
package billing

import "errors"

// Invoice is a bill for one customer.
type Invoice struct {
	Customer string
	Lines    []Line
	Paid     bool
}

// Line is one charge on an invoice.
type Line struct {
	What   string
	Cents  int64
	Amount int
}

// Total is the sum of the invoice's lines.
func (i Invoice) Total() int64 {
	var total int64
	for _, line := range i.Lines {
		total += line.Cents * int64(line.Amount)
	}
	return total
}

// Add appends a charge.
func (i *Invoice) Add(what string, cents int64, amount int) error {
	if cents < 0 {
		return errors.New("billing: negative price")
	}
	if amount <= 0 {
		return errors.New("billing: amount must be positive")
	}
	i.Lines = append(i.Lines, Line{What: what, Cents: cents, Amount: amount})
	return nil
}

// Remove drops every charge for what, and reports whether there was one.
func (i *Invoice) Remove(what string) bool {
	if i.Paid {
		return false
	}
	kept := i.Lines[:0]
	for _, line := range i.Lines {
		if line.What != what {
			kept = append(kept, line)
		}
	}
	removed := len(kept) != len(i.Lines)
	i.Lines = kept
	return removed
}

// Pay marks the invoice paid once its total is known.
func (i *Invoice) Pay() error {
	if i.Paid {
		return errors.New("billing: already paid")
	}
	if len(i.Lines) == 0 {
		return errors.New("billing: nothing to pay")
	}
	i.Paid = true
	return nil
}

// Summary describes the invoice for a statement.
func (i Invoice) Summary() string {
	state := "open"
	if i.Paid {
		state = "paid"
	}
	return i.Customer + ": " + state + ", " + cents(i.Total())
}

func cents(v int64) string {
	whole, part := v/100, v%100
	digits := []byte{byte('0' + part/10), byte('0' + part%10)}
	out := ""
	for whole > 0 || out == "" {
		out = string(rune('0'+whole%10)) + out
		whole /= 10
	}
	return out + "." + string(digits)
}
