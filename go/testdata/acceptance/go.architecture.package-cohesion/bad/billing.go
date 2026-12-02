// Package billing totals and settles invoices, and, because it was the
// nearest package, also retries flaky calls: two concerns joined only by
// the directory.
package billing

import (
	"errors"
	"time"
)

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

// Backoff is how long to wait between attempts of a flaky call.
type Backoff struct {
	First time.Duration
	Max   time.Duration
	Tries int
}

// Delays lists the waits before each retry.
func (b Backoff) Delays() []time.Duration {
	var out []time.Duration
	wait := b.First
	for range b.Tries {
		out = append(out, wait)
		wait *= 2
		if wait > b.Max {
			wait = b.Max
		}
	}
	return out
}

// Validate refuses a backoff that would never wait or never stop.
func (b Backoff) Validate() error {
	switch {
	case b.First <= 0:
		return errors.New("retry: first wait must be positive")
	case b.Max < b.First:
		return errors.New("retry: max wait is below the first")
	case b.Tries <= 0:
		return errors.New("retry: tries must be positive")
	case b.Tries > 32:
		return errors.New("retry: too many tries")
	}
	return nil
}

// Retry calls fn until it succeeds, the tries run out or the budget is
// spent, spreading its waits so callers do not retry together.
func Retry(b Backoff, budget *Budget, seed int64, sleep func(time.Duration), fn func() error) error {
	if err := b.Validate(); err != nil {
		return err
	}
	err := fn()
	for _, wait := range Jitter(b.Delays(), seed) {
		if err == nil || !Temporary(err) {
			return err
		}
		if !budget.Spend(wait) {
			return errors.Join(err, ErrBudgetSpent)
		}
		sleep(wait)
		err = fn()
	}
	return err
}

// ErrBudgetSpent reports that a retry loop ran out of time.
var ErrBudgetSpent = errors.New("retry budget spent")

// ErrTemporary marks an error worth retrying.
var ErrTemporary = errors.New("temporary")

// Temporary reports whether an error is worth retrying.
func Temporary(err error) bool {
	return errors.Is(err, ErrTemporary)
}

// Jitter spreads waits so callers do not retry together.
func Jitter(waits []time.Duration, seed int64) []time.Duration {
	out := make([]time.Duration, len(waits))
	for i, wait := range waits {
		seed = seed*6364136223846793005 + 1442695040888963407
		spread := time.Duration(uint64(seed)>>33) % (wait/4 + 1)
		out[i] = wait - wait/8 + spread
	}
	return out
}

// Budget caps the total time a retry loop may spend.
type Budget struct {
	Limit time.Duration
	spent time.Duration
}

// Spend records a wait and reports whether the budget still allows it.
func (b *Budget) Spend(wait time.Duration) bool {
	if b.spent+wait > b.Limit {
		return false
	}
	b.spent += wait
	return true
}
