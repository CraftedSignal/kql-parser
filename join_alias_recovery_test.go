package kql

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

// This directly supplied private decoder context reaches decoding, not public
// context setup. Production constructs its decoder with context.Background.
type aliasDecoderContext struct {
	context.Context
	err func() error
}

func (c aliasDecoderContext) Err() error { return c.err() }

func aliasRecoveryProof(ctx context.Context) *joinScopeProof {
	return &joinScopeProof{
		budget:  &eventProofBudget{items: 65536, bytes: 128 << 10},
		decoder: &parseBudget{ctx: ctx, limits: defaultParseLimits()},
	}
}

func TestJoinAliasRecoveryUnexpectedPanic(t *testing.T) {
	for name, sentinel := range map[string]any{
		"pointer_identity":      &struct{ label string }{"alias decoder sentinel"},
		"budget_looking_error":  errors.New("parser limit exceeded: work budget"),
		"budget_looking_string": "parser limit exceeded: work budget",
		"runtime_error":         &runtime.TypeAssertionError{},
		"pointer_budget_abort":  &budgetAbort{err: errors.New("pointer is not the concrete abort value")},
	} {
		t.Run(name, func(t *testing.T) {
			entered := false
			p := aliasRecoveryProof(aliasDecoderContext{Context: context.Background(), err: func() error {
				entered = true
				panic(sentinel)
			}})
			defer func() {
				got := recover()
				if !entered {
					t.Fatal("private alias decoder phase was not entered")
				}
				if got != sentinel {
					t.Fatalf("decoder panic identity lost: got %#v, want %#v", got, sentinel)
				}
			}()
			p.aliasSource(`["old"]`)
		})
	}
}

func TestJoinAliasRecoveryNames(t *testing.T) {
	for _, tc := range []struct {
		text, want string
		ok         bool
	}{
		{"old", "old", true},
		{`["old"]`, "old", true},
		{`['Old' ' Name']`, "Old Name", true},
		{"", "", false},
		{"[]", "", false},
		{`["unterminated]`, "", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			p := aliasRecoveryProof(context.Background())
			if got, ok := p.aliasSource(tc.text); got != tc.want || ok != tc.ok {
				t.Fatalf("alias %q = %q,%t; want %q,%t", tc.text, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestJoinAliasRecoveryExpectedBounds(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, expire := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer expire()
	for _, tc := range []struct {
		name       string
		ctx        context.Context
		configure  func(*joinScopeProof)
		wantDecode bool
	}{
		{"proof_work", context.Background(), func(p *joinScopeProof) { p.budget.items = 0 }, false},
		{"proof_bytes", context.Background(), func(p *joinScopeProof) { p.budget.bytes = 1 }, false},
		{"decoder_work", context.Background(), func(p *joinScopeProof) { p.budget.items = 1 }, true},
		{"decoder_input", context.Background(), func(p *joinScopeProof) { p.decoder.limits.maxInputBytes = 1 }, true},
		{"decoder_canceled", canceled, nil, true},
		{"decoder_deadline", expired, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered := false
			p := aliasRecoveryProof(aliasDecoderContext{Context: tc.ctx, err: func() error {
				entered = true
				return tc.ctx.Err()
			}})
			if tc.configure != nil {
				tc.configure(p)
			}
			if got, ok := p.aliasSource(`["old"]`); got != "" || ok {
				t.Fatalf("expected unknown alias, got %q,%t", got, ok)
			}
			if entered != tc.wantDecode {
				t.Fatalf("decoder entered = %t; want %t", entered, tc.wantDecode)
			}
		})
	}
}
