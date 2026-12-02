package reviewverdict

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

const (
	testReviewerSessionTwo = "review-2"
	testOtherHeadSHA       = "cc44dd55"
	testImplSession        = "impl-9"
)

func fixedTestTime() time.Time { return time.Date(2026, 11, 18, 0, 30, 0, 0, time.UTC) }

func gateVerdict(mod func(*Verdict)) Verdict {
	v := Verdict{
		System:          "github",
		PR:              "42",
		HeadSHA:         "aa11bb33",
		Tier:            TierGate,
		ReviewerSession: "review-1",
		Outcome:         OutcomeNonBlocking,
		CreatedAt:       fixedTestTime(),
	}
	if mod != nil {
		mod(&v)
	}
	return v
}

func triageVerdict(mod func(*Verdict)) Verdict {
	v := Verdict{
		System:          "github",
		PR:              "42",
		HeadSHA:         "aa11bb33",
		Tier:            TierTriage,
		ReviewerSession: "triage-1",
		Outcome:         OutcomeBlocking,
		CreatedAt:       fixedTestTime(),
	}
	if mod != nil {
		mod(&v)
	}
	return v
}

// TestValidate distinguishes structural errors from sentinel failures and
// covers valid and invalid dismissals across both verdict tiers.
func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		verdict Verdict
		wantErr error
		wantAny bool
	}{
		{"valid gate", gateVerdict(nil), nil, false},
		{"valid triage", triageVerdict(nil), nil, false},
		{"missing system", gateVerdict(func(v *Verdict) { v.System = "" }), nil, true},
		{"missing pr", gateVerdict(func(v *Verdict) { v.PR = "" }), nil, true},
		{"missing head", gateVerdict(func(v *Verdict) { v.HeadSHA = "" }), nil, true},
		{"unknown tier", gateVerdict(func(v *Verdict) { v.Tier = "strong" }), nil, true},
		{"unknown outcome", gateVerdict(func(v *Verdict) { v.Outcome = "maybe" }), nil, true},
		{"missing reviewer", gateVerdict(func(v *Verdict) { v.ReviewerSession = "" }), nil, true},
		{"zero time", gateVerdict(func(v *Verdict) { v.CreatedAt = time.Time{} }), nil, true},
		{"reason without dismissal", gateVerdict(func(v *Verdict) { v.DismissalReason = "looks fine" }), nil, true},
		{"dismissal valid", gateVerdict(func(v *Verdict) {
			k := triageVerdict(nil).Key()
			v.Outcome = OutcomeNonBlocking
			v.Dismissed = &k
			v.DismissalReason = "finding is a test artifact"
		}), nil, false},
		{"dismissal by triage refused", triageVerdict(func(v *Verdict) {
			k := triageVerdict(func(v *Verdict) { v.ReviewerSession = "triage-2" }).Key()
			v.Dismissed = &k
			v.DismissalReason = "nope"
		}), ErrDismissalNotGate, false},
		{"dismissal without reason refused", gateVerdict(func(v *Verdict) {
			k := triageVerdict(nil).Key()
			v.Dismissed = &k
		}), ErrDismissalNeedsReason, false},
		{"dismissal of gate refused", gateVerdict(func(v *Verdict) {
			k := gateVerdict(func(v *Verdict) { v.ReviewerSession = testReviewerSessionTwo }).Key()
			v.Dismissed = &k
			v.DismissalReason = "gate findings overruled"
		}), ErrDismissalNotTriage, false},
		{"dismissal at other head refused", gateVerdict(func(v *Verdict) {
			k := triageVerdict(func(v *Verdict) { v.HeadSHA = testOtherHeadSHA }).Key()
			v.Dismissed = &k
			v.DismissalReason = "different head"
		}), ErrDismissalHeadMismatch, false},
		{"self dismissal refused", gateVerdict(func(v *Verdict) {
			v.Outcome = OutcomeNonBlocking
			k := gateVerdict(nil).Key()
			v.Dismissed = &k
			v.DismissalReason = "myself"
		}), ErrDismissalSelf, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.verdict)
			if tt.wantAny {
				if err == nil {
					t.Fatalf("Validate() = nil, want error")
				}
				return
			}
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// TestSelfGateRefused covers direct authorship, family authorship, independent
// reviewers, and triage verdicts that do not authorize a gate.
func TestSelfGateRefused(t *testing.T) {
	v := gateVerdict(nil)
	err := IndependenceViolation(v, []string{"review-1", testImplSession}, nil)
	if !errors.Is(err, ErrSelfGate) {
		t.Fatalf("IndependenceViolation() = %v, want ErrSelfGate", err)
	}
	err = IndependenceViolation(v, []string{"impl-7"}, []string{"impl-7"})
	if !errors.Is(err, ErrSelfGate) {
		t.Fatalf("IndependenceViolation(family) = %v, want ErrSelfGate", err)
	}
	err = IndependenceViolation(v, []string{testImplSession}, []string{"impl-8"})
	if err != nil {
		t.Fatalf("IndependenceViolation(independent) = %v, want nil", err)
	}
	tri := triageVerdict(func(v *Verdict) { v.ReviewerSession = testImplSession })
	if err := IndependenceViolation(tri, []string{testImplSession}, nil); err != nil {
		t.Fatalf("IndependenceViolation(triage) = %v, want nil", err)
	}
}

// TestValidateDetectsImportedIndependenceConflicts verifies that optional
// provenance on a decoded record triggers the same self-review guard as a
// direct call. Missing provenance is not evidence of independence.
func TestValidateDetectsImportedIndependenceConflicts(t *testing.T) {
	tests := []struct {
		name    string
		verdict Verdict
		wantErr error
	}{
		{
			name: "reviewer authored head",
			verdict: func() Verdict {
				v := gateVerdict(nil)
				v.HeadAuthorSessions = []string{v.ReviewerSession}
				return v
			}(),
			wantErr: ErrSelfGate,
		},
		{
			name: "reviewer family authored head",
			verdict: func() Verdict {
				v := gateVerdict(nil)
				v.HeadAuthorSessions = []string{testImplSession}
				v.ReviewerFamilySessions = []string{testImplSession}
				return v
			}(),
			wantErr: ErrSelfGate,
		},
		{
			name: "triage is not rejected",
			verdict: func() Verdict {
				v := triageVerdict(nil)
				v.HeadAuthorSessions = []string{v.ReviewerSession}
				return v
			}(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.verdict)
			if err != nil {
				t.Fatal(err)
			}
			var imported Verdict
			if err := json.Unmarshal(raw, &imported); err != nil {
				t.Fatal(err)
			}
			err = Validate(imported)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Validate(imported) = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate(imported) = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestMergeUnlocked(t *testing.T) {
	const system, pr, head = "github", "42", "aa11bb33"
	otherHead := testOtherHeadSHA

	t.Run("gate non blocking at exact head unlocks", func(t *testing.T) {
		verdicts := []Verdict{gateVerdict(nil)}
		if !MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("MergeUnlocked() = false, want true")
		}
	})
	t.Run("gate at a different head does not unlock", func(t *testing.T) {
		verdicts := []Verdict{gateVerdict(func(v *Verdict) { v.HeadSHA = otherHead })}
		if MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("head-SHA mismatch: MergeUnlocked() = true, want false")
		}
	})
	t.Run("triage never unlocks the merge", func(t *testing.T) {
		verdicts := []Verdict{triageVerdict(func(v *Verdict) { v.Outcome = OutcomeNonBlocking })}
		if MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("triage unlocked the merge")
		}
	})
	t.Run("blocking gate at the head locks it", func(t *testing.T) {
		verdicts := []Verdict{
			gateVerdict(nil),
			gateVerdict(func(v *Verdict) { v.ReviewerSession = "review-2"; v.Outcome = OutcomeBlocking }),
		}
		if MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("blocking gate did not lock the head")
		}
	})
	t.Run("blocking triage with no gate at the head blocks", func(t *testing.T) {
		verdicts := []Verdict{triageVerdict(nil)}
		if MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("unaddressed triage did not block")
		}
	})
	t.Run("gate at another head does not address blocking triage", func(t *testing.T) {
		verdicts := []Verdict{
			triageVerdict(nil),
			gateVerdict(func(v *Verdict) { v.HeadSHA = otherHead }),
		}
		if MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("gate at another head unlocked this head")
		}
	})
	t.Run("gate dismissal of blocking triage with reason unlocks", func(t *testing.T) {
		tri := triageVerdict(nil)
		dismissal := gateVerdict(func(v *Verdict) {
			k := tri.Key()
			v.Dismissed = &k
			v.DismissalReason = "finding is a test fixture artifact"
		})
		verdicts := []Verdict{tri, dismissal}
		if err := Validate(dismissal); err != nil {
			t.Fatalf("Validate(dismissal) = %v", err)
		}
		if !MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("dismissed triage still blocks")
		}
	})
	t.Run("second reviewer non blocking gate confirms triage head", func(t *testing.T) {
		verdicts := []Verdict{
			triageVerdict(nil),
			gateVerdict(nil),
			gateVerdict(func(v *Verdict) { v.ReviewerSession = "review-2" }),
		}
		if !MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("confirmed triage still blocks")
		}
	})
	t.Run("no gate at all stays locked", func(t *testing.T) {
		verdicts := []Verdict{triageVerdict(func(v *Verdict) { v.Outcome = OutcomeNonBlocking })}
		if MergeUnlocked(verdicts, system, pr, head) {
			t.Fatal("merge unlocked without a gate verdict")
		}
	})
	t.Run("empty key stays locked", func(t *testing.T) {
		verdicts := []Verdict{gateVerdict(nil)}
		if MergeUnlocked(verdicts, system, pr, "") {
			t.Fatal("empty head unlocked")
		}
	})
}

func TestUnresolvedTriageSortedAndFiltered(t *testing.T) {
	const system, pr, head = "github", "7", "aa11bb33"
	a := triageVerdict(func(v *Verdict) { v.PR = pr; v.ReviewerSession = "triage-b" })
	b := triageVerdict(func(v *Verdict) { v.PR = pr; v.ReviewerSession = "triage-a" })
	otherHead := triageVerdict(func(v *Verdict) { v.PR = pr; v.ReviewerSession = "triage-c"; v.HeadSHA = "cc44dd55" })
	unresolved := UnresolvedTriage([]Verdict{a, b, otherHead}, system, pr, head)
	if len(unresolved) != 2 {
		t.Fatalf("len = %d, want 2 (other-head triage excluded)", len(unresolved))
	}
	if unresolved[0].ReviewerSession != "triage-a" || unresolved[1].ReviewerSession != "triage-b" {
		t.Fatalf("not sorted: %v", unresolved)
	}
}

func TestVerdictJSONRoundTrip(t *testing.T) {
	v := gateVerdict(func(v *Verdict) {
		v.ReviewerOperator = "alice"
		v.ReviewerHarness = "pi"
		v.ReviewerModel = "opus"
		v.FindingsRef = "artifact://filesystem/wf/review/findings.md"
		v.HeadAuthorSessions = []string{"author-1"}
		v.ReviewerFamilySessions = []string{testImplSession}
	})
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal = %v", err)
	}
	var got Verdict
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal = %v", err)
	}
	if !reflect.DeepEqual(got, v) {
		t.Fatalf("round trip mismatch: got %+v want %+v", got, v)
	}
	if got.Key() != v.Key() {
		t.Fatalf("key mismatch: got %+v want %+v", got.Key(), v.Key())
	}
}
