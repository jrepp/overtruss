// Package reviewverdict answers "may this pull request merge at this head?"
// for the two-tier review topology of RFC-015: review sessions record verdicts
// as non-claimable evidence records keyed by system, PR, head SHA, tier and
// reviewer session, and only a non-blocking gate verdict at the exact head —
// with blocking findings at that head resolved — unlocks the merge.
//
// The package is a pure core: it validates verdict records, refuses
// self-authored gate verdicts, and evaluates the merge block over a set of
// recorded verdicts. Storage and transport live with the callers; a durable
// store implements the append-only, keyed read behavior these helpers expect.
package reviewverdict

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

// Tier classifies the review depth a verdict was produced at. Triage is
// shallow and fast and never satisfies the merge block; gate runs on a
// gate-eligible session and is the only tier that can.
type Tier string

// The two review tiers.
const (
	TierTriage Tier = "triage"
	TierGate   Tier = "gate"
)

// Valid reports whether t is one of the two defined tiers.
func (t Tier) Valid() bool {
	return t == TierTriage || t == TierGate
}

// Outcome records what a reviewer concluded.
type Outcome string

// The two verdict outcomes. Only a gate non_blocking verdict satisfies the
// merge block; blocking verdicts must be addressed at the same head.
const (
	OutcomeBlocking    Outcome = "blocking"
	OutcomeNonBlocking Outcome = "non_blocking"
)

// Valid reports whether o is one of the two defined outcomes.
func (o Outcome) Valid() bool {
	return o == OutcomeBlocking || o == OutcomeNonBlocking
}

// Key identifies a verdict record. Records are keyed by system, PR, head SHA,
// tier and reviewer session: the same reviewer may record both tiers at one
// head, and two reviewers may record the same tier at one head.
type Key struct {
	System          string `json:"system"`
	PR              string `json:"pr"`
	HeadSHA         string `json:"head_sha"`
	Tier            Tier   `json:"tier"`
	ReviewerSession string `json:"reviewer_session"`
}

// Verdict is one recorded review result: non-claimable evidence attached to
// the PR's workflow resource. Records are append-only; a dismissal is a new
// gate record that references the dismissed triage record and states a
// reason, never an edit of an existing record. Optional author and reviewer
// family session lists let validation detect a named independence conflict;
// their absence does not establish independence.
type Verdict struct {
	System                 string    `json:"system"`
	PR                     string    `json:"pr"`
	HeadSHA                string    `json:"head_sha"`
	Tier                   Tier      `json:"tier"`
	ReviewerSession        string    `json:"reviewer_session"`
	ReviewerOperator       string    `json:"reviewer_operator,omitempty"`
	ReviewerHarness        string    `json:"reviewer_harness,omitempty"`
	ReviewerModel          string    `json:"reviewer_model,omitempty"`
	HeadAuthorSessions     []string  `json:"head_author_sessions,omitempty"`
	ReviewerFamilySessions []string  `json:"reviewer_family_sessions,omitempty"`
	Outcome                Outcome   `json:"outcome"`
	FindingsRef            string    `json:"findings_ref,omitempty"`
	Dismissed              *Key      `json:"dismissed,omitempty"`
	DismissalReason        string    `json:"dismissal_reason,omitempty"`
	CreatedAt              time.Time `json:"created_at"`
}

// Key returns the verdict's identity.
func (v Verdict) Key() Key {
	return Key{
		System:          v.System,
		PR:              v.PR,
		HeadSHA:         v.HeadSHA,
		Tier:            v.Tier,
		ReviewerSession: v.ReviewerSession,
	}
}

// Errors reported by Validate, IndependenceViolation and the merge-block
// helpers. Callers match with errors.Is.
var (
	ErrSelfGate              = errors.New("gate reviewer authored the reviewed head")
	ErrDismissalNeedsReason  = errors.New("dismissal requires a reason")
	ErrDismissalNotGate      = errors.New("only a gate verdict may dismiss another verdict")
	ErrDismissalNotTriage    = errors.New("only a triage verdict may be dismissed")
	ErrDismissalHeadMismatch = errors.New("dismissal does not reference a verdict at the same head")
	ErrDismissalSelf         = errors.New("a verdict may not dismiss itself")
)

// Validate reports whether v is a well-formed verdict record: known tier and
// outcome, identity fields present, and, when it dismisses another verdict,
// the RFC-015 dismissal rules satisfied — a gate record dismisses a triage
// record at the same head and states a reason. When optional head-author or
// reviewer-family sessions are present, it also detects a named independence
// conflict; omitted provenance does not establish independence.
func Validate(v Verdict) error {
	switch {
	case v.System == "":
		return errors.New("verdict: system is required")
	case v.PR == "":
		return errors.New("verdict: pr is required")
	case v.HeadSHA == "":
		return fmt.Errorf("verdict %s %s: head_sha is required", v.System, v.PR)
	case !v.Tier.Valid():
		return fmt.Errorf("verdict %s %s: unknown tier %q", v.System, v.PR, v.Tier)
	case !v.Outcome.Valid():
		return fmt.Errorf("verdict %s %s: unknown outcome %q", v.System, v.PR, v.Outcome)
	case v.ReviewerSession == "":
		return fmt.Errorf("verdict %s %s: reviewer_session is required", v.System, v.PR)
	case v.CreatedAt.IsZero():
		return fmt.Errorf("verdict %s %s: created_at is required", v.System, v.PR)
	}
	if err := IndependenceViolation(v, v.HeadAuthorSessions, v.ReviewerFamilySessions); err != nil {
		return err
	}
	if v.Dismissed == nil {
		if v.DismissalReason != "" {
			return fmt.Errorf("verdict %s %s: dismissal_reason set without a dismissed verdict", v.System, v.PR)
		}
		return nil
	}
	if v.Tier != TierGate {
		return fmt.Errorf("verdict %s %s: %w", v.System, v.PR, ErrDismissalNotGate)
	}
	if v.DismissalReason == "" {
		return fmt.Errorf("verdict %s %s: %w", v.System, v.PR, ErrDismissalNeedsReason)
	}
	if *v.Dismissed == v.Key() {
		return fmt.Errorf("verdict %s %s: %w", v.System, v.PR, ErrDismissalSelf)
	}
	if v.Dismissed.Tier != TierTriage {
		return fmt.Errorf("verdict %s %s: %w (got tier %q)", v.System, v.PR, ErrDismissalNotTriage, v.Dismissed.Tier)
	}
	if v.Dismissed.System != v.System || v.Dismissed.PR != v.PR || v.Dismissed.HeadSHA != v.HeadSHA {
		return fmt.Errorf("verdict %s %s: %w", v.System, v.PR, ErrDismissalHeadMismatch)
	}
	return nil
}

// IndependenceViolation reports whether recording gate verdict v would violate
// reviewer independence: the reviewer session, or a session in its family
// (for example the operator-owned impl sessions of the same operator),
// authored the reviewed head. Triage verdicts authorize nothing and are never
// refused on independence grounds.
//
// headAuthors lists the sessions that authored the head commit;
// reviewerFamily lists the reviewer's related sessions.
func IndependenceViolation(v Verdict, headAuthors, reviewerFamily []string) error {
	if v.Tier != TierGate {
		return nil
	}
	for _, session := range append([]string{v.ReviewerSession}, reviewerFamily...) {
		for _, author := range headAuthors {
			if session != "" && session == author {
				return fmt.Errorf("verdict %s %s head %s: %w (session %q)",
					v.System, v.PR, v.HeadSHA, ErrSelfGate, session)
			}
		}
	}
	return nil
}

// sortingKey orders unresolved findings deterministically.
func sortingKey(k Key) string {
	return k.System + "\x00" + k.PR + "\x00" + k.HeadSHA + "\x00" + string(k.Tier) + "\x00" + k.ReviewerSession
}

// UnresolvedTriage returns the blocking triage verdicts at (system, pr, head)
// that the gate tier has not yet addressed: a non-blocking gate verdict at the
// same head confirms the findings are addressed, and a gate dismissal of that
// exact triage record dismisses it. Sorted for deterministic output; empty
// when nothing blocking remains.
func UnresolvedTriage(verdicts []Verdict, system, pr, head string) []Key {
	confirmed := false
	dismissed := make(map[Key]bool)
	for _, v := range verdicts {
		if v.System != system || v.PR != pr || v.HeadSHA != head {
			continue
		}
		if v.Tier == TierGate && v.Outcome == OutcomeNonBlocking {
			confirmed = true
		}
		if v.Tier == TierGate && v.Dismissed != nil {
			dismissed[*v.Dismissed] = true
		}
	}
	var unresolved []Key
	for _, v := range verdicts {
		if v.System != system || v.PR != pr || v.HeadSHA != head {
			continue
		}
		if v.Tier != TierTriage || v.Outcome != OutcomeBlocking {
			continue
		}
		k := v.Key()
		if !confirmed && !dismissed[k] {
			unresolved = append(unresolved, k)
		}
	}
	sort.Slice(unresolved, func(i, j int) bool {
		return sortingKey(unresolved[i]) < sortingKey(unresolved[j])
	})
	return unresolved
}

// MergeUnlocked reports whether the RFC-015 merge block is satisfied at
// (system, pr, head): a non-blocking gate verdict exists at exactly that head,
// no blocking gate verdict stands at that head (only a new gate verdict at a
// new head, or an operator, clears one), and no blocking triage verdict at
// that head is left unaddressed. Triage verdicts never unlock a merge.
func MergeUnlocked(verdicts []Verdict, system, pr, head string) bool {
	if system == "" || pr == "" || head == "" {
		return false
	}
	gateUnlocks := false
	for _, v := range verdicts {
		if v.System != system || v.PR != pr || v.HeadSHA != head || v.Tier != TierGate {
			continue
		}
		if v.Outcome == OutcomeNonBlocking {
			gateUnlocks = true
		}
		if v.Outcome == OutcomeBlocking {
			return false
		}
	}
	if !gateUnlocks {
		return false
	}
	return len(UnresolvedTriage(verdicts, system, pr, head)) == 0
}
