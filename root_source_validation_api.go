package kql

import (
	"context"
	"errors"
	"fmt"
)

// ErrRootSourceUnavailable means the supplied result or native source analysis
// has no authenticated physical-root identity.
var ErrRootSourceUnavailable = errors.New("root source unavailable")

// ErrInvalidRootSource means a supplied physical-root identity or its input
// source witness contradicts the authoritative authored query.
var ErrInvalidRootSource = errors.New("invalid root source")

// ValidateRootSource checks that result's physical-root identity and designated
// root input are bound to query. It validates the supplied graph as-is and does
// not certify vendor syntax, catalog resolution, or runtime execution.
func ValidateRootSource(query string, result *ParseResult) error {
	return ValidateRootSourceContext(context.Background(), query, result)
}

// ValidateRootSourceContext checks the supplied root identity and graph within
// the normal parser input, work, and time limits. It does not replace or mutate
// result. The caller must not mutate result concurrently with validation.
func ValidateRootSourceContext(ctx context.Context, query string, result *ParseResult) (err error) {
	return validateRootSourceWithLimits(ctx, query, result, defaultParseLimits())
}

func validateRootSourceWithLimits(ctx context.Context, query string, result *ParseResult, limits parseLimits) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = parseFailure(value)
		}
	}()
	budget, cancel := newParseBudget(ctx, limits)
	defer cancel()
	rejectInvalidUTF8(query, budget)

	// Validate the caller's graph first. A newly extracted graph below is only a
	// source witness and must never stand in for the supplied graph.
	if err := validateDataflowWithBudget(result, budget); err != nil {
		return err
	}
	if result.RootSource == nil {
		return fmt.Errorf("%w: supplied result has no physical root", ErrRootSourceUnavailable)
	}

	authenticated := extractConditionsInternal(query, budget)
	if authenticated == nil || authenticated.RootSource == nil {
		return fmt.Errorf("%w: authored query has no authenticated physical root", ErrRootSourceUnavailable)
	}

	supplied := result.RootSource
	witness := authenticated.RootSource
	budget.reserveWork(len(supplied.Name) + len(witness.Name) + len(supplied.ScopeID) + len(witness.ScopeID) + 1)
	if *supplied != *witness {
		return fmt.Errorf("%w: supplied identity does not match authored root", ErrInvalidRootSource)
	}

	inputScopeID, ok := authenticatedRootInputScope(result.Dataflow, supplied.Pipeline, budget)
	if !ok || inputScopeID != supplied.ScopeID {
		return fmt.Errorf("%w: supplied graph has no unique linked root input", ErrInvalidDataflow)
	}

	suppliedSource, suppliedOK := rootInputSource(result.Dataflow, inputScopeID, supplied.Pipeline, budget)
	authenticatedSource, authenticatedOK := rootInputSource(authenticated.Dataflow, witness.ScopeID, witness.Pipeline, budget)
	if !suppliedOK || !authenticatedOK {
		return fmt.Errorf("%w: native root input witness is unavailable", ErrRootSourceUnavailable)
	}
	budget.reserveWork(len(suppliedSource) + len(authenticatedSource) + 1)
	if suppliedSource != authenticatedSource {
		return fmt.Errorf("%w: designated root input source does not match authored source", ErrInvalidRootSource)
	}
	return nil
}

func rootInputSource(flow *QueryDataflow, scopeID string, pipeline int, budget *parseBudget) (string, bool) {
	budget.step()
	if flow == nil {
		return "", false
	}
	var source string
	found := false
	for i := range flow.Scopes {
		budget.step()
		scope := &flow.Scopes[i]
		if scope.ID != scopeID || scope.Pipeline != pipeline || scope.Mode != "input" || scope.ParentID != "" {
			continue
		}
		if found {
			return "", false
		}
		found = true
		source = scope.Source
	}
	return source, found
}
