package kql

import (
	"context"
	"encoding/json"
	"testing"
)

// Microsoft defines literals as quoted Unicode character sequences, and == as
// case-sensitive equality; reserved-field recovery cannot alter their contents.
// https://learn.microsoft.com/en-us/kusto/query/scalar-data-types/string
func TestReservedFieldRecoveryPreservesLiteralIdentity(t *testing.T) {
	for _, tc := range []struct{ source, value, decoded string }{
		{`" pattern "`, ` pattern `, ` pattern `}, {`" nodes "`, ` nodes `, ` nodes `}, {`" Pattern NODES "`, ` Pattern NODES `, ` Pattern NODES `},
		{`' pattern nodes '`, ` pattern nodes `, ` pattern nodes `}, {`@" pattern nodes "`, ` pattern nodes `, ` pattern nodes `}, {`@' pattern nodes '`, ` pattern nodes `, ` pattern nodes `},
		{`"α \" pattern \" nodes β"`, `α \" pattern \" nodes β`, `α " pattern " nodes β`},
		{`" patterns patternx "`, ` patterns patternx `, ` patterns patternx `}, {`"pattern"`, `pattern`, `pattern`},
	} {
		q := `T | where Message == ` + tc.source
		for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var r ParseResult
			if err = json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			if len(r.Errors) > 0 || r.ExpressionIncomplete || r.Expression == nil || len(r.Conditions) != 1 {
				t.Fatalf("literal query failed: %+v", r)
			}
			c := r.Conditions[0]
			if c.Field != "Message" || c.Value != tc.value || c.RHS == nil || c.RHS.Kind != "string" || c.RHS.Source != tc.source || c.RHS.Value != tc.decoded {
				t.Fatalf("literal changed for %s: %+v", tc.source, c)
			}
			if r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Stages) != 1 || r.Dataflow.Stages[0].Source != `where Message == `+tc.source || c.StageID != r.Dataflow.Stages[0].ID {
				t.Fatalf("authored source disagrees with predicate: %+v", r)
			}
		}
	}
}

func reservedFieldResults(t *testing.T, q string) []ParseResult {
	t.Helper()
	var out []ParseResult
	for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var r ParseResult
		if err = json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestReservedFieldRecoveryStillModelsUnquotedFields(t *testing.T) {
	for _, name := range []string{"pattern", "nodes", "Pattern", "NODES"} {
		q := `T | extend ` + name + `=src | where ` + name + `==" Pattern nodes "`
		for _, r := range reservedFieldResults(t, q) {
			if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 || len(r.Dataflow.Bindings) != 1 {
				t.Fatalf("reserved field recovery failed: %+v", r)
			}
			c := r.Conditions[0]
			b := r.Dataflow.Bindings[0]
			if c.Field != name || c.Value != ` Pattern nodes ` || c.RHS == nil || c.RHS.Source != `" Pattern nodes "` || b.Field != name || b.Expression != "src" || c.FieldBinding == nil || c.FieldBinding.BindingID != b.ID {
				t.Fatalf("field identity or literal was changed: %+v", r)
			}
		}
	}
	for _, q := range []string{`T | where ['Column pattern nodes']==" pattern "`, `T | where /* pattern nodes */ Message==" pattern "`, "T | where // pattern nodes\n Message==\" pattern \""} {
		for _, r := range reservedFieldResults(t, q) {
			if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].Value != ` pattern ` || r.Conditions[0].RHS.Source != `" pattern "` {
				t.Fatalf("quoted identity/comment changed predicate: %+v", r)
			}
		}
	}
}

func TestReservedFieldRecoveryLeavesProtectedBytesUntouched(t *testing.T) {
	for _, q := range []string{
		`T /* pattern nodes */ | where Message == " pattern nodes "`,
		"T // pattern nodes\n | where Message == ' pattern nodes '",
		`T | project ['Column pattern nodes']`, `T | project ["Column Pattern Nodes"]`,
		`T | where Message == @"α "" pattern "" nodes β"`,
		"T | where Message == ```α pattern nodes β```",
	} {
		if got := renameReservedFieldNames(q); got != q {
			t.Fatalf("protected text rewritten: %q", got)
		}
	}
}

func TestReservedFieldRecoveryNestedLiteralOwnership(t *testing.T) {
	for _, q := range []string{
		`T | join (U | where Message == " pattern ") on K | where A==1`,
		`union (T | where Message == " pattern "), U`,
		`let Q=U; T | join (Q | where Message == " pattern ") on K | where A==1`,
		`T | where (Message == " pattern " or Message == ' pattern ') and Kind==" nodes "`,
	} {
		for _, value := range []any{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var r map[string]any
			if err = json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			if errors, ok := r["errors"].([]any); ok && len(errors) > 0 {
				t.Fatalf("nested errors: %v", errors)
			}
			found := false
			var visit func(any)
			visit = func(value any) {
				switch v := value.(type) {
				case map[string]any:
					if v["field"] == "Message" && v["operator"] == "==" {
						found = true
						rhs, ok := v["rhs"].(map[string]any)
						if !ok || v["value"] != ` pattern ` {
							t.Fatalf("nested literal changed: %+v", v)
						}
						var checkOperand func(map[string]any)
						checkOperand = func(operand map[string]any) {
							if operand["kind"] == "list" {
								items, ok := operand["items"].([]any)
								if !ok || len(items) == 0 {
									t.Fatal("missing OR operands")
								}
								for _, item := range items {
									child, ok := item.(map[string]any)
									if !ok {
										t.Fatal("invalid OR operand")
									}
									checkOperand(child)
								}
								return
							}
							if operand["kind"] != "string" || operand["value"] != ` pattern ` || operand["source"] != `" pattern "` && operand["source"] != `' pattern '` {
								t.Fatalf("nested typed literal changed: %+v", operand)
							}
						}
						checkOperand(rhs)
					}
					for _, child := range v {
						visit(child)
					}
				case []any:
					for _, child := range v {
						visit(child)
					}
				}
			}
			visit(r)
			if !found {
				t.Fatal("missing scoped predicate")
			}
		}
	}
}

func TestReservedFieldLiteralRecoveryHonorsLimits(t *testing.T) {
	q := `T | where Message == " pattern nodes "`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, value := range []any{ExtractConditionsContext(ctx, q), AnalyzeQueryContext(ctx, q)} {
		raw, _ := json.Marshal(value)
		var r ParseResult
		_ = json.Unmarshal(raw, &r)
		if len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil {
			t.Fatalf("cancellation leaked output: %+v", r)
		}
	}
	for _, kind := range []string{"work", "tokens", "metadata", "output"} {
		t.Run(kind, func(t *testing.T) {
			limits := defaultParseLimits()
			switch kind {
			case "work":
				limits.maxWork = 50
			case "tokens":
				limits.maxTokens = 2
			case "metadata":
				limits.maxMetadataItems = 1
			case "output":
				limits.maxOutputItems = 1
			}
			for _, value := range []any{extractConditionsContext(context.Background(), q, limits), analyzeQueryContext(context.Background(), q, limits)} {
				raw, _ := json.Marshal(value)
				var r ParseResult
				_ = json.Unmarshal(raw, &r)
				if len(r.Errors) == 0 || len(r.Conditions) > 0 || r.Dataflow != nil {
					t.Fatalf("limit leaked output: %+v", r)
				}
			}
		})
	}
}
