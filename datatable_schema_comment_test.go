package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

type schemaCommentCase struct {
	splitCase
	Standalone, Normalized, FullNormalized string
}

func schemaCommentCases() []schemaCommentCase {
	var cases []schemaCommentCase
	if err := json.Unmarshal([]byte(schemaCommentCasesJSON), &cases); err != nil {
		panic(err)
	}
	return cases
}

func TestDatatableSchemaCommentOwnership(t *testing.T) {
	for _, c := range schemaCommentCases() {
		t.Run(c.Name, func(t *testing.T) {
			mvExpandEach(t, c.Query, func(t *testing.T, r *ParseResult, v any) {
				if len(c.Chain) > 0 {
					if err := splitCaseError(r, v, c.splitCase); err != nil {
						t.Fatal(err)
					}
					return
				}
				// The direct case has a root generated stage, not an invocation body.
				if r == nil || len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Diagnostics) != 0 || len(r.DataSources) != 0 || len(r.DataSourcePatterns) != 0 {
					t.Fatal("direct source unavailable")
				}
				f := r.Dataflow
				if len(f.Stages) != 2 || len(f.Scopes) != 2 || len(f.Bindings) != 2 || len(r.Conditions) != 1 {
					t.Fatal("direct inventory")
				}
				source, where, closed := f.Stages[0], f.Stages[1], f.Scopes[0]
				if source.Command != "datatable" || source.Source != c.Source || source.Effect != "generate" || source.PipeStage != -1 || len(source.Inputs) != 0 || source.OutputScopeID != closed.ID || closed.Mode != "closed" || closed.ParentID != "" || closed.Target != nil || !reflect.DeepEqual(source.BindingIDs, closed.BindingIDs) || len(source.BindingIDs) != 2 {
					t.Fatal("direct generated source")
				}
				for i, want := range c.Columns {
					b := f.Bindings[i]
					if b.Field != want.Name || b.DeclaredType != want.Type || b.Ordinal != i || b.Kind != "generated" || b.InputScopeID != "" || b.Expression != "" || b.StageID != source.ID || b.ID != source.BindingIDs[i] {
						t.Fatal("direct ordered columns")
					}
				}
				if where.Command != "where" || where.Source != "where A == 2" || where.Effect != "filter" || len(where.Inputs) != 1 || where.Inputs[0].ScopeID != source.OutputScopeID || where.OutputScopeID != f.OutputScopeID {
					t.Fatal("direct caller scope")
				}
				if r.BindingGraph != nil && (len(r.BindingGraph.Declarations) != 0 || len(r.BindingGraph.Invocations) != 0) {
					t.Fatal("direct invented invocation")
				}
				want := Condition{Field: "A", Operator: "==", Value: "2", RHS: &Operand{Kind: OperandNumber, Source: "2", Value: "2"}, StageID: where.ID, InputScopeID: where.Inputs[0].ScopeID, FieldBinding: &FieldBindingRef{ScopeID: where.Inputs[0].ScopeID, Kind: "binding", BindingID: f.Bindings[0].ID}, PipeStage: where.PipeStage, Pipeline: where.Pipeline, LogicalOp: "AND", IsComputed: true}
				if err := legacyFunctionLeafError(&r.Conditions[0], want); err != nil {
					t.Fatal(err)
				}
				switch actual := v.(type) {
				case *ParseResult:
					if len(actual.Conditions) != 1 || legacyFunctionLeafError(&actual.Conditions[0], want) != nil {
						t.Fatal("direct public leaf")
					}
				case *SemanticQuery:
					leaves := legacyFunctionSemanticLeaves(actual.Expression)
					if len(actual.Conditions) != 1 || legacyFunctionLeafError(&actual.Conditions[0], want) != nil || len(leaves) != 1 || legacyFunctionLeafError(leaves[0], want) != nil {
						t.Fatal("direct embedded leaf")
					}
				default:
					t.Fatal("public type")
				}
				if legacyFunctionPublicTree(v) != "A=2" {
					t.Fatal("direct Boolean expression")
				}
			})
		})
	}
}

func TestDatatableSchemaCommentNormalization(t *testing.T) {
	for _, c := range schemaCommentCases() {
		t.Run(c.Name, func(t *testing.T) {
			if got := replaceDatatableWithData(c.Standalone); got != c.Normalized {
				t.Fatalf("standalone replacement: %q", got)
			}
			if got := replaceDatatableWithData(c.Query); got != c.FullNormalized {
				t.Fatalf("original tail: %q", got)
			}
		})
	}
}

func TestDatatableSchemaCommentGuards(t *testing.T) {
	for _, q := range schemaCommentUnmatched {
		if got := replaceDatatableWithData(q); got != q {
			t.Fatalf("unmatched replacement: %q", got)
		}
		mvExpandEach(t, q, func(t *testing.T, r *ParseResult, _ any) {
			if len(r.Errors) == 0 && r.Dataflow != nil && r.Dataflow.Complete {
				t.Fatal("unmatched complete owner")
			}
		})
	}
	for _, q := range schemaCommentFalseRoles {
		if got := replaceDatatableWithData(q); got != q {
			t.Fatalf("false role replacement: %q", got)
		}
	}
}

func TestDatatableSchemaCommentResources(t *testing.T) {
	q := schemaCommentCases()[0].Query
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), ExtractConditionsWithDeclarationsContext(ctx, q), legacyParseResult(t, AnalyzeQueryContext(ctx, q)), legacyParseResult(t, AnalyzeQueryWithDeclarationsContext(ctx, q))} {
		if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Dataflow != nil || r.BindingGraph != nil {
			t.Fatal("canceled authority")
		}
	}
	limits := defaultParseLimits()
	limits.maxWork = 1
	r := extractConditionsContext(context.Background(), q, limits)
	if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Dataflow != nil || r.BindingGraph != nil {
		t.Fatal("tiny work authority")
	}
}

const schemaCommentCasesJSON = "[{\"Name\": \"local-close-lf\", \"Query\": \"let F=(){ let Q=datatable(A:long, // )\\nB:string)[2,\\\"x]y\\\"]; Q }; F() | where A == 2\", \"Source\": \"datatable(A:long, // )\\nB:string)[2,\\\"x]y\\\"]\", \"Columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"Field\": \"A\", \"Grouped\": false, \"Declarations\": [{\"Name\": \"F\", \"Kind\": \"function\", \"Expression\": \"(){ let Q=datatable(A:long, // )\\nB:string)[2,\\\"x]y\\\"]; Q }\", \"Body\": \"Q\"}, {\"Name\": \"Q\", \"Kind\": \"let\", \"Expression\": \"datatable(A:long, // )\\nB:string)[2,\\\"x]y\\\"]\", \"Body\": \"datatable(A:long, // )\\nB:string)[2,\\\"x]y\\\"]\"}], \"Chain\": [0, 1], \"Standalone\": \"datatable(A:long, // )\\nB:string)[2,\\\"x]y\\\"] | where A == 2\", \"Normalized\": \"DatatableResult | where A == 2\", \"FullNormalized\": \"let F=(){ let Q=DatatableResult; Q }; F() | where A == 2\"}, {\"Name\": \"local-close-crlf\", \"Query\": \"let F=(){ let Q=datatable(A:long, // )\\r\\nB:string)[2,\\\"x]y\\\"]; Q }; F() | where A == 2\", \"Source\": \"datatable(A:long, // )\\r\\nB:string)[2,\\\"x]y\\\"]\", \"Columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"Field\": \"A\", \"Grouped\": false, \"Declarations\": [{\"Name\": \"F\", \"Kind\": \"function\", \"Expression\": \"(){ let Q=datatable(A:long, // )\\r\\nB:string)[2,\\\"x]y\\\"]; Q }\", \"Body\": \"Q\"}, {\"Name\": \"Q\", \"Kind\": \"let\", \"Expression\": \"datatable(A:long, // )\\r\\nB:string)[2,\\\"x]y\\\"]\", \"Body\": \"datatable(A:long, // )\\r\\nB:string)[2,\\\"x]y\\\"]\"}], \"Chain\": [0, 1], \"Standalone\": \"datatable(A:long, // )\\r\\nB:string)[2,\\\"x]y\\\"] | where A == 2\", \"Normalized\": \"DatatableResult | where A == 2\", \"FullNormalized\": \"let F=(){ let Q=DatatableResult; Q }; F() | where A == 2\"}, {\"Name\": \"local-open-before-first\", \"Query\": \"let F=(){ let Q=datatable(// (\\nA:long,B:string)[2,\\\"x]y\\\"]; Q }; F() | where A == 2\", \"Source\": \"datatable(// (\\nA:long,B:string)[2,\\\"x]y\\\"]\", \"Columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"Field\": \"A\", \"Grouped\": false, \"Declarations\": [{\"Name\": \"F\", \"Kind\": \"function\", \"Expression\": \"(){ let Q=datatable(// (\\nA:long,B:string)[2,\\\"x]y\\\"]; Q }\", \"Body\": \"Q\"}, {\"Name\": \"Q\", \"Kind\": \"let\", \"Expression\": \"datatable(// (\\nA:long,B:string)[2,\\\"x]y\\\"]\", \"Body\": \"datatable(// (\\nA:long,B:string)[2,\\\"x]y\\\"]\"}], \"Chain\": [0, 1], \"Standalone\": \"datatable(// (\\nA:long,B:string)[2,\\\"x]y\\\"] | where A == 2\", \"Normalized\": \"DatatableResult | where A == 2\", \"FullNormalized\": \"let F=(){ let Q=DatatableResult; Q }; F() | where A == 2\"}, {\"Name\": \"direct-before-close\", \"Query\": \"datatable(A:long,B:string // )\\n)[2,\\\"x]y\\\"] | where A == 2\", \"Source\": \"datatable(A:long,B:string // )\\n)[2,\\\"x]y\\\"]\", \"Columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"Field\": \"A\", \"Grouped\": false, \"Declarations\": [], \"Chain\": [], \"Standalone\": \"datatable(A:long,B:string // )\\n)[2,\\\"x]y\\\"] | where A == 2\", \"Normalized\": \"DatatableResult | where A == 2\", \"FullNormalized\": \"DatatableResult | where A == 2\"}, {\"Name\": \"top-mixed\", \"Query\": \"let Q=datatable(A:long, // )(()\\nB:string)[2,\\\"x]y\\\"]; Q | where A == 2\", \"Source\": \"datatable(A:long, // )(()\\nB:string)[2,\\\"x]y\\\"]\", \"Columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"Field\": \"A\", \"Grouped\": false, \"Declarations\": [{\"Name\": \"Q\", \"Kind\": \"let\", \"Expression\": \"datatable(A:long, // )(()\\nB:string)[2,\\\"x]y\\\"]\", \"Body\": \"datatable(A:long, // )(()\\nB:string)[2,\\\"x]y\\\"]\"}], \"Chain\": [0], \"Standalone\": \"datatable(A:long, // )(()\\nB:string)[2,\\\"x]y\\\"] | where A == 2\", \"Normalized\": \"DatatableResult | where A == 2\", \"FullNormalized\": \"let Q=DatatableResult; Q | where A == 2\"}, {\"Name\": \"local-unicode\", \"Query\": \"let F=(){ let Q=datatable(A:long, // \\u03c0 )(\\nB:string)[2,\\\"x]y\\\"]; Q }; F() | where A == 2\", \"Source\": \"datatable(A:long, // \\u03c0 )(\\nB:string)[2,\\\"x]y\\\"]\", \"Columns\": [{\"Name\": \"A\", \"Type\": \"long\"}, {\"Name\": \"B\", \"Type\": \"string\"}], \"Field\": \"A\", \"Grouped\": false, \"Declarations\": [{\"Name\": \"F\", \"Kind\": \"function\", \"Expression\": \"(){ let Q=datatable(A:long, // \\u03c0 )(\\nB:string)[2,\\\"x]y\\\"]; Q }\", \"Body\": \"Q\"}, {\"Name\": \"Q\", \"Kind\": \"let\", \"Expression\": \"datatable(A:long, // \\u03c0 )(\\nB:string)[2,\\\"x]y\\\"]\", \"Body\": \"datatable(A:long, // \\u03c0 )(\\nB:string)[2,\\\"x]y\\\"]\"}], \"Chain\": [0, 1], \"Standalone\": \"datatable(A:long, // \\u03c0 )(\\nB:string)[2,\\\"x]y\\\"] | where A == 2\", \"Normalized\": \"DatatableResult | where A == 2\", \"FullNormalized\": \"let F=(){ let Q=DatatableResult; Q }; F() | where A == 2\"}]"

var schemaCommentUnmatched = []string{"datatable(A:long, // )\nB:string[2,\"x]y\"] | where A == 2", "datatable(A:long, // )[2,\"x]y\"] | where A == 2"}

var schemaCommentFalseRoles = []string{"DatatableResult | where A == 2", "mydatatable(A:long)[2]", "T | where Message == \"datatable(A:long)[2]\"", "T | where Message == 'datatable(A:long, // )) )[2]'"}
