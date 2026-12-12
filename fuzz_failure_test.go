package kql

import (
	"context"
	"strings"
	"testing"
)

func hasRecoveredParserPanic(diagnostics []string) bool {
	for _, diagnostic := range diagnostics {
		if strings.HasPrefix(diagnostic, "parser panic: ") {
			return true
		}
	}
	return false
}

func TestFuzzRecoveredParserPanicDetection(t *testing.T) {
	result := ExtractConditionsContext(panicDeadlineContext{context.Background()}, `T | where x == 1`)
	if result == nil || !hasRecoveredParserPanic(result.Errors) {
		t.Fatalf("fuzz detector accepted public panic recovery: %+v", result)
	}
	if !hasRecoveredParserPanic(append([]string{"ordinary diagnostic"}, result.Errors...)) {
		t.Fatal("fuzz detector missed a recovered panic after another diagnostic")
	}
}

func TestFuzzAllowsExpectedDiagnostics(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, diagnostics := range map[string][]string{
		"malformed":     ExtractConditions(`T | where (`).Errors,
		"canceled":      ExtractConditionsContext(ctx, `T | where x == 1`).Errors,
		"input_limit":   ExtractConditions(strings.Repeat(" ", defaultParseLimits().maxInputBytes+1)).Errors,
		"echoed_prefix": {"invalid value: 'parser panic: echoed input'"},
	} {
		t.Run(name, func(t *testing.T) {
			if len(diagnostics) == 0 || hasRecoveredParserPanic(diagnostics) {
				t.Fatalf("expected input rejection classified as internal panic: %v", diagnostics)
			}
		})
	}
	if hasRecoveredParserPanic(nil) {
		t.Fatal("empty diagnostics classified as internal panic")
	}
}
