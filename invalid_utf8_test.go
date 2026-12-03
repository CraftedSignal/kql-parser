package kql

import (
	"context"
	"strings"
	"testing"
)

func malformedUTF8Query(kind string) string {
	bad := string([]byte{0xff})
	switch kind {
	case "bare value":
		return "T | where F == " + bad
	case "quoted value":
		return "T | where F == \"" + bad + "\""
	case "identifier":
		return "T | where " + bad + ` == "x"`
	default:
		panic("unknown malformed UTF-8 query kind")
	}
}

func TestPublicQueryAPIsRejectMalformedUTF8(t *testing.T) {
	for _, kind := range []string{"bare value", "quoted value", "identifier"} {
		t.Run(kind, func(t *testing.T) {
			query := malformedUTF8Query(kind)
			for name, result := range map[string]*ParseResult{
				"extract":                  ExtractConditions(query),
				"extract context":          ExtractConditionsContext(context.Background(), query),
				"extract declarations":     ExtractConditionsWithDeclarations(query),
				"extract declarations ctx": ExtractConditionsWithDeclarationsContext(context.Background(), query),
			} {
				if len(result.Errors) == 0 || !result.ExpressionIncomplete || result.Expression != nil || len(result.Conditions) != 0 {
					t.Errorf("%s did not fail closed: errors=%q incomplete=%t conditions=%+v expression=%+v", name, result.Errors, result.ExpressionIncomplete, result.Conditions, result.Expression)
				}
			}
			for name, result := range map[string]*SemanticQuery{
				"analyze":                  AnalyzeQuery(query),
				"analyze context":          AnalyzeQueryContext(context.Background(), query),
				"analyze declarations":     AnalyzeQueryWithDeclarations(query),
				"analyze declarations ctx": AnalyzeQueryWithDeclarationsContext(context.Background(), query),
			} {
				if len(result.Errors) == 0 || !result.ExpressionIncomplete || result.Expression != nil || len(result.Conditions) != 0 {
					t.Errorf("%s did not fail closed: errors=%q incomplete=%t conditions=%+v expression=%+v", name, result.Errors, result.ExpressionIncomplete, result.Conditions, result.Expression)
				}
			}
			if diagnostics := Validate(query); len(diagnostics) == 0 {
				t.Error("Validate accepted malformed UTF-8")
			}
			if diagnostics := ValidateContext(context.Background(), query); len(diagnostics) == 0 {
				t.Error("ValidateContext accepted malformed UTF-8")
			}
			batch := ParseBatch(query)
			if len(batch.Errors) == 0 || len(batch.Results) != 0 {
				t.Errorf("ParseBatch did not reject malformed UTF-8: %+v", batch)
			}
			batch = ParseBatchContext(context.Background(), query)
			if len(batch.Errors) == 0 || len(batch.Results) != 0 {
				t.Errorf("ParseBatchContext did not reject malformed UTF-8: %+v", batch)
			}
			if diagnostics := ValidateBatch(query); len(diagnostics) == 0 {
				t.Error("ValidateBatch accepted malformed UTF-8")
			}
			if diagnostics := ValidateBatchContext(context.Background(), query); len(diagnostics) == 0 {
				t.Error("ValidateBatchContext accepted malformed UTF-8")
			}
			if got := NormalizeQueryForDebug(query); got != query {
				t.Errorf("debug normalization changed malformed bytes: got %x want %x", []byte(got), []byte(query))
			}
		})
	}
}

func TestMalformedUTF8PreflightPreservesCancellationAndSizePrecedence(t *testing.T) {
	query := malformedUTF8Query("quoted value")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) != 1 || result.Errors[0] != context.Canceled.Error() {
		t.Errorf("canceled extraction error = %q", result.Errors)
	}
	if result := AnalyzeQueryContext(ctx, query); len(result.Errors) != 1 || result.Errors[0] != context.Canceled.Error() {
		t.Errorf("canceled analysis error = %q", result.Errors)
	}
	if diagnostics := ValidateContext(ctx, query); len(diagnostics) != 1 || diagnostics[0] != context.Canceled.Error() {
		t.Errorf("canceled validation error = %q", diagnostics)
	}
	if result := ParseBatchContext(ctx, query); len(result.Errors) != 1 || result.Errors[0] != context.Canceled.Error() || len(result.Results) != 0 {
		t.Errorf("canceled batch parse = %+v", result)
	}
	if diagnostics := ValidateBatchContext(ctx, query); len(diagnostics) != 1 || diagnostics[0] != context.Canceled.Error() {
		t.Errorf("canceled batch validation error = %q", diagnostics)
	}

	overLimit := strings.Repeat(" ", defaultParseLimits().maxInputBytes) + string([]byte{0xff})
	for name, result := range map[string]*ParseResult{"extract": ExtractConditions(overLimit)} {
		if len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "input bytes") || len(result.Conditions) != 0 || result.Expression != nil {
			t.Errorf("%s did not preserve input-size precedence: %+v", name, result)
		}
	}
	if result := AnalyzeQuery(overLimit); len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "input bytes") || len(result.Conditions) != 0 || result.Expression != nil {
		t.Errorf("analysis did not preserve input-size precedence: %+v", result)
	}
	if diagnostics := Validate(overLimit); len(diagnostics) != 1 || !strings.Contains(diagnostics[0], "input bytes") {
		t.Errorf("validation did not preserve input-size precedence: %q", diagnostics)
	}
	if result := ParseBatch(overLimit); len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "input bytes") || len(result.Results) != 0 {
		t.Errorf("batch parsing did not preserve input-size precedence: %+v", result)
	}
	if diagnostics := ValidateBatch(overLimit); len(diagnostics) != 1 || !strings.Contains(diagnostics[0], "input bytes") {
		t.Errorf("batch validation did not preserve input-size precedence: %q", diagnostics)
	}
}

func TestValidReplacementRuneRemainsValidUTF8(t *testing.T) {
	query := `T | where F == "�"`
	for name, result := range map[string]*ParseResult{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query)} {
		if len(result.Errors) != 0 || result.ExpressionIncomplete || result.Expression == nil || len(result.Conditions) != 1 || result.Conditions[0].Value != "�" {
			t.Errorf("%s rejected valid replacement rune: %+v", name, result)
		}
	}
	for name, result := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "context": AnalyzeQueryContext(context.Background(), query)} {
		if len(result.Errors) != 0 || result.ExpressionIncomplete || result.Expression == nil || len(result.Conditions) != 1 || result.Conditions[0].Value != "�" {
			t.Errorf("%s rejected valid replacement rune: %+v", name, result)
		}
	}
	if got := NormalizeQueryForDebug(query); !strings.Contains(got, `"�"`) {
		t.Errorf("normalization lost valid replacement rune: %q", got)
	}
}

func TestParserRecoveryDoesNotPublishGenericKeywordExpression(t *testing.T) {
	// This is valid UTF-8 (U+FFFD), but not a valid KQL identifier. Recovery
	// may retain its portable keyword condition while marking the expression
	// incomplete; it must not claim that condition is authoritative.
	query := `T | where � == "x"`
	if diagnostics := Validate(query); len(diagnostics) == 0 {
		t.Fatal("expected invalid identifier diagnostic")
	}
	for name, result := range map[string]*ParseResult{"extract": ExtractConditions(query)} {
		if !result.ExpressionIncomplete || result.Expression != nil {
			t.Errorf("%s published recovered expression: incomplete=%t expression=%+v conditions=%+v errors=%q", name, result.ExpressionIncomplete, result.Expression, result.Conditions, result.Errors)
		}
		if len(result.Errors) == 0 || !strings.Contains(strings.Join(result.Errors, " "), "mismatched input") {
			t.Errorf("%s did not retain parser diagnostics: %q", name, result.Errors)
		}
		if len(result.Conditions) != 1 || result.Conditions[0].Field != "_keyword_" || result.Conditions[0].Operator != "contains" || result.Conditions[0].Value != "x" {
			t.Errorf("%s did not retain flat best-effort keyword condition: %+v", name, result.Conditions)
		}
	}
	result := AnalyzeQuery(query)
	if !result.ExpressionIncomplete || result.Expression != nil {
		t.Errorf("analysis published recovered expression: incomplete=%t expression=%+v conditions=%+v errors=%q", result.ExpressionIncomplete, result.Expression, result.Conditions, result.Errors)
	}
	if len(result.Errors) == 0 || !strings.Contains(strings.Join(result.Errors, " "), "mismatched input") || len(result.Conditions) != 1 || result.Conditions[0].Field != "_keyword_" || result.Conditions[0].Value != "x" {
		t.Errorf("analysis did not preserve diagnostics and best-effort condition: %+v", result)
	}
}
