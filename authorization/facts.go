package authorization

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type Facts struct {
	ActiveUser            bool
	ActiveSession         bool
	CredentialGrantActive bool

	ActiveWorkspaceMembership bool
	ActiveProjectMembership   bool

	WorkspaceRoles []string
	ProjectRoles   []string

	Assurance        Assurance
	RecentPasswordAt time.Time
	RecentMFAAt      time.Time

	// Passwordless marks an account with no password credential (OAuth,
	// email-code or provisioned JIT users). Recent-auth rules substitute the
	// MFA proof for the password leg on such accounts instead of issuing a
	// password challenge no confirm-password call can satisfy (C-017). The
	// zero value keeps the historical password requirement.
	Passwordless bool

	IdempotencyValid bool

	Product map[string]any
}

type FactsProvider interface {
	Facts(ctx context.Context, principal Principal, scope Scope) (Facts, error)
}

type Evaluator struct {
	catalog  Catalog
	registry *Registry
	provider FactsProvider
}

func NewEvaluator(catalog Catalog, registry *Registry, provider FactsProvider) (*Evaluator, error) {
	if registry == nil {
		registry = NewRegistry()
	}
	if provider == nil {
		return nil, errors.New("authorization: facts provider is required")
	}
	normalized := catalog.normalized()
	if err := normalized.Validate(registry); err != nil {
		return nil, err
	}
	// Store the normalized catalog: programmatically constructed catalogs
	// (Go literals omitting RecentAuth/Assurance/Idempotency) must evaluate
	// with the same zero-value semantics as YAML-parsed ones instead of
	// failing closed on every operation (C-027).
	return &Evaluator{catalog: normalized, registry: registry, provider: provider}, nil
}

func (e *Evaluator) Catalog() Catalog { return e.catalog }

func (e *Evaluator) Registry() *Registry { return e.registry }

func (e *Evaluator) Authorize(ctx context.Context, operationID string, principal Principal, scope Scope, now time.Time) (Decision, error) {
	operation, ok := e.catalog.Operation(operationID)
	if !ok {
		return deny(StagePolicy, ReasonUnknownOperationOrScope), nil
	}
	facts, err := e.provider.Facts(ctx, principal, scope)
	if err != nil {
		return Decision{}, fmt.Errorf("authorization: load facts for %q: %w", operationID, err)
	}
	if err := e.registry.ValidateFacts(facts); err != nil {
		return Decision{}, err
	}
	rules, err := e.registry.Resolve(operation.Rules)
	if err != nil {
		return Decision{}, err
	}
	return Evaluate(Request{
		Operation: operation,
		Principal: principal,
		Scope:     scope,
		Facts:     facts,
		Now:       now,
		Rules:     rules,
	}), nil
}
