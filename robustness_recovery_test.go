package kql

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// robustnessRecoveryError preserves the complete reproducer and original diagnostic.
func robustnessRecoveryError(input string, diagnostics []string) error {
	for _, diagnostic := range diagnostics {
		if hasRecoveredParserPanic([]string{diagnostic}) {
			return fmt.Errorf("recovered internal parser failure for input:\n%s\ndiagnostic:\n%s", input, diagnostic)
		}
	}
	return nil
}

func TestRobustnessRecoveredParserPanic(t *testing.T) {
	input := `T | where Message == "full recovery input"`
	ctx := panicDeadlineContext{context.Background()}
	diagnostics := ExtractConditionsContext(ctx, input).Errors
	if !hasRecoveredParserPanic(diagnostics) {
		t.Fatalf("recovery control did not expose a reserved diagnostic: %v", diagnostics)
	}
	for _, errors := range [][]string{diagnostics, append([]string{"ordinary diagnostic"}, diagnostics...)} {
		err := robustnessRecoveryError(input, errors)
		want := "recovered internal parser failure for input:\n" + input + "\ndiagnostic:\n" + diagnostics[0]
		if err == nil || err.Error() != want {
			t.Fatalf("robustness wrapper accepted recovery or lost reproducer: got %v, want %q", err, want)
		}
	}
}

func TestRobustnessAllowsExpectedDiagnostics(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	oversized := strings.Repeat(" ", defaultParseLimits().maxInputBytes+1)
	for name, tc := range map[string]struct {
		input       string
		diagnostics []string
	}{
		"syntax":        {`T | where (`, ExtractConditions(`T | where (`).Errors},
		"canceled":      {`T | where x == 1`, ExtractConditionsContext(ctx, `T | where x == 1`).Errors},
		"input_limit":   {oversized, ExtractConditions(oversized).Errors},
		"echoed_prefix": {"quoted input", []string{"invalid value: 'parser panic: echoed input'"}},
	} {
		t.Run(name, func(t *testing.T) {
			if len(tc.diagnostics) == 0 {
				t.Fatal("expected rejection diagnostic")
			}
			if err := robustnessRecoveryError(tc.input, tc.diagnostics); err != nil {
				t.Fatal(err)
			}
		})
	}
	quoted := `T | where Message == "parser panic: quoted input"`
	result := ExtractConditions(quoted)
	if result == nil || len(result.Errors) != 0 || len(result.Conditions) == 0 {
		t.Fatalf("quoted reserved text was not accepted: %+v", result)
	}
	if err := robustnessRecoveryError(quoted, result.Errors); err != nil {
		t.Fatal(err)
	}
	if err := robustnessRecoveryError("", nil); err != nil {
		t.Fatal(err)
	}
}
