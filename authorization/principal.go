package authorization

import "time"

type Principal interface {
	principal()

	AuthMethod() AuthMethod

	Subject() string
}

type SessionPrincipal struct {
	SubjectID      string
	SessionID      string
	Assurance      Assurance
	AbsoluteExpiry time.Time
	IdleExpiry     time.Time
}

func (SessionPrincipal) principal()             {}
func (SessionPrincipal) AuthMethod() AuthMethod { return AuthMethodSession }
func (p SessionPrincipal) Subject() string      { return p.SubjectID }

type ScopedTokenPrincipal struct {
	SubjectID string
	TokenID   string
	Scope     ProjectScope
}

func (ScopedTokenPrincipal) principal()             {}
func (ScopedTokenPrincipal) AuthMethod() AuthMethod { return AuthMethodScopedToken }
func (p ScopedTokenPrincipal) Subject() string      { return p.SubjectID }

type MachineCredentialPrincipal struct {
	CredentialID string
	Scope        ProjectScope
	NotBefore    time.Time
	ExpiresAt    time.Time
}

func (MachineCredentialPrincipal) principal()             {}
func (MachineCredentialPrincipal) AuthMethod() AuthMethod { return AuthMethodMachineCredential }
func (p MachineCredentialPrincipal) Subject() string      { return p.CredentialID }

// The concrete principal types implement the interface with value receivers,
// so both T and *T satisfy Principal. The evaluator therefore matches both
// forms explicitly: a pointer principal passed by a product must receive the
// same session/credential/scope-binding checks as its value counterpart
// (C-030).
func asSessionPrincipal(p Principal) (SessionPrincipal, bool) {
	switch typed := p.(type) {
	case SessionPrincipal:
		return typed, true
	case *SessionPrincipal:
		if typed == nil {
			return SessionPrincipal{}, false
		}
		return *typed, true
	default:
		return SessionPrincipal{}, false
	}
}

func asMachinePrincipal(p Principal) (MachineCredentialPrincipal, bool) {
	switch typed := p.(type) {
	case MachineCredentialPrincipal:
		return typed, true
	case *MachineCredentialPrincipal:
		if typed == nil {
			return MachineCredentialPrincipal{}, false
		}
		return *typed, true
	default:
		return MachineCredentialPrincipal{}, false
	}
}

// isNilPrincipal reports whether p is a typed nil pointer implementing
// Principal; calling value-receiver methods on it would panic.
func isNilPrincipal(p Principal) bool {
	switch typed := p.(type) {
	case *SessionPrincipal:
		return typed == nil
	case *ScopedTokenPrincipal:
		return typed == nil
	case *MachineCredentialPrincipal:
		return typed == nil
	default:
		return false
	}
}

func principalScopeBinding(p Principal) (ProjectScope, bool) {
	switch typed := p.(type) {
	case ScopedTokenPrincipal:
		return typed.Scope, true
	case *ScopedTokenPrincipal:
		if typed == nil {
			return ProjectScope{}, false
		}
		return typed.Scope, true
	case MachineCredentialPrincipal:
		return typed.Scope, true
	case *MachineCredentialPrincipal:
		if typed == nil {
			return ProjectScope{}, false
		}
		return typed.Scope, true
	default:
		return ProjectScope{}, false
	}
}
