package authorization

import "time"

var builtinRules = []Rule{builtinAssuranceRule{}, builtinRecentAuthRule{}}

type builtinAssuranceRule struct{}

func (builtinAssuranceRule) RuleName() string { return RuleNameAssurance }
func (builtinAssuranceRule) Stage() Stage     { return StageAuthentication }
func (builtinAssuranceRule) Evaluate(req Request) (Decision, bool) {
	if req.Operation.Assurance != AssuranceAAL2 || req.Facts.Assurance == AssuranceAAL2 {
		return Decision{}, false
	}
	decision := NewChallengeFor(req.Operation, AssuranceAAL2)
	decision.ReasonCode = ReasonAssuranceRequired
	return decision, true
}

type builtinRecentAuthRule struct{}

func (builtinRecentAuthRule) RuleName() string { return RuleNameRecentAuth }
func (builtinRecentAuthRule) Stage() Stage     { return StageAuthentication }
func (builtinRecentAuthRule) Evaluate(req Request) (Decision, bool) {
	// The window is the operation's own declared catalog field (ADR 0011: the
	// window is product policy — per-operation, explicit, no package default).
	window := req.Operation.RecentAuthWindow()
	recent := func(at time.Time) bool {
		return !at.IsZero() && !at.After(req.Now) && !at.Before(req.Now.Add(-window))
	}
	needPassword, needMFA := false, false
	switch req.Operation.RecentAuth {
	case RecentAuthNone:
		return Decision{}, false
	case RecentAuthPassword:
		needPassword = true
	case RecentAuthPasswordAndMFA:
		needPassword, needMFA = true, true
	default:
		// Unknown values cannot pass catalog validation; fail closed with the
		// default challenge.
		decision := NewChallenge(req.Operation)
		decision.ReasonCode = ReasonRecentAuthRequired
		return decision, true
	}
	missingPassword := needPassword && !req.Facts.Passwordless && !recent(req.Facts.RecentPasswordAt)
	missingMFA := needMFA && !recent(req.Facts.RecentMFAAt)
	if req.Facts.Passwordless && needPassword {
		// Passwordless accounts cannot satisfy a password proof; the MFA
		// proof substitutes for the password leg (C-017).
		missingMFA = !recent(req.Facts.RecentMFAAt)
	}
	if !missingPassword && !missingMFA {
		return Decision{}, false
	}
	required := AssuranceAAL2
	if missingPassword {
		// One proof at a time: the password leg clears first (AAL1). When both
		// legs are stale, completing the password leg makes the retry surface
		// the remaining MFA leg (AAL2) instead of repeating the same challenge.
		required = AssuranceAAL1
	}
	decision := NewChallengeFor(req.Operation, required)
	decision.ReasonCode = ReasonRecentAuthRequired
	return decision, true
}

// NewChallenge builds the challenge for op using the assurance implied by
// its declared policy. Rules that know which proof is missing should use
// NewChallengeFor to request that proof explicitly.
func NewChallenge(op Operation) Decision {
	required := AssuranceAAL2
	if op.RecentAuth == RecentAuthPassword && op.Assurance == AssuranceAAL1 {
		required = AssuranceAAL1
	}
	return NewChallengeFor(op, required)
}

// NewChallengeFor builds a challenge carrying the explicit required
// assurance of the missing proof: AAL1 for a fresh password confirmation,
// AAL2 for a fresh MFA proof. A challenge asks for one proof at a time; when
// an operation needs both legs, completing the first and retrying surfaces
// the remaining one.
func NewChallengeFor(op Operation, required Assurance) Decision {
	return Decision{
		Outcome: OutcomeChallenge,
		Stage:   StageAuthentication,
		Challenge: &Challenge{
			TargetOperationID: op.OperationID,
			RequiredAssurance: required,
			MaxAge:            op.RecentAuthWindow(),
		},
	}
}
