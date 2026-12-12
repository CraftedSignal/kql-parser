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
	ctx := panicDeadlineContext{context.Background()}
	for name, diagnostics := range map[string][]string{
		"extraction":            ExtractConditionsContext(ctx, `T | where x == 1`).Errors,
		"semantic":              AnalyzeQueryContext(ctx, `T | where x == 1`).Errors,
		"semantic_declarations": AnalyzeQueryWithDeclarationsContext(ctx, `let A = T | where x == 1; A`).Errors,
	} {
		t.Run(name, func(t *testing.T) {
			if !hasRecoveredParserPanic(diagnostics) {
				t.Fatalf("fuzz detector accepted public panic recovery: %v", diagnostics)
			}
			if !hasRecoveredParserPanic(append([]string{"ordinary diagnostic"}, diagnostics...)) {
				t.Fatal("fuzz detector missed a recovered panic after another diagnostic")
			}
		})
	}
}

func TestFuzzAllowsExpectedDiagnostics(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, diagnostics := range map[string][]string{
		"malformed":            ExtractConditions(`T | where (`).Errors,
		"canceled":             ExtractConditionsContext(ctx, `T | where x == 1`).Errors,
		"input_limit":          ExtractConditions(strings.Repeat(" ", defaultParseLimits().maxInputBytes+1)).Errors,
		"semantic_malformed":   AnalyzeQueryWithDeclarations(`T | where (`).Errors,
		"semantic_canceled":    AnalyzeQueryWithDeclarationsContext(ctx, `T | where x == 1`).Errors,
		"semantic_input_limit": AnalyzeQueryWithDeclarations(strings.Repeat(" ", defaultParseLimits().maxInputBytes+1)).Errors,
		"echoed_prefix":        {"invalid value: 'parser panic: echoed input'"},
	} {
		t.Run(name, func(t *testing.T) {
			if len(diagnostics) == 0 || hasRecoveredParserPanic(diagnostics) {
				t.Fatalf("expected input rejection classified as internal panic: %v", diagnostics)
			}
		})
	}
	if result := AnalyzeQueryWithDeclarations(`let A = T | where x == 1; A`); result == nil || hasRecoveredParserPanic(result.Errors) {
		t.Fatalf("ordinary semantic result classified as internal panic: %+v", result)
	}
	if hasRecoveredParserPanic(nil) {
		t.Fatal("empty diagnostics classified as internal panic")
	}
}
