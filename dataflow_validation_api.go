package kql

import (
	"context"
	"errors"
	"fmt"
)

// ErrInvalidDataflow identifies a malformed supplied dataflow or invocation
// graph. A valid graph does not imply complete or executable query semantics.
var ErrInvalidDataflow = errors.New("invalid dataflow")

type invalidDataflowCause struct {
	reason string
}

func (e invalidDataflowCause) Error() string {
	return "dataflow source unavailable: " + e.reason
}

func (e invalidDataflowCause) Unwrap() error { return ErrInvalidDataflow }

// ValidateDataflow checks the integrity of a supplied ParseResult's dataflow
// and invocation graph without parsing or changing the result.
func ValidateDataflow(result *ParseResult) error {
	return ValidateDataflowContext(context.Background(), result)
}

// ValidateDataflowContext checks graph integrity within the normal bounded
// parser work budget and MaxParseTime. It does not certify query completeness,
// syntax, runtime inputs, or execution semantics. The caller must not mutate
// result concurrently with validation.
func ValidateDataflowContext(ctx context.Context, result *ParseResult) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = parseFailure(value)
		}
	}()
	budget, cancel := newParseBudget(ctx, defaultParseLimits())
	defer cancel()
	return validateDataflowWithBudget(result, budget)
}

func validateDataflowWithBudget(result *ParseResult, budget *parseBudget) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = parseFailure(value)
		}
	}()
	budget.check()
	if result == nil || result.Dataflow == nil {
		return fmt.Errorf("%w: root dataflow is missing", ErrInvalidDataflow)
	}
	finalizeDataflow(result, budget)
	budget.check()
	return nil
}
