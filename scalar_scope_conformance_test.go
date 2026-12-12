package kql

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

type scalarScopeCase struct {
	Name          string   `json:"name"`
	Errors        []string `json:"expected_errors"`
	Family        string   `json:"family"`
	Depth         int      `json:"depth"`
	Lexical       string   `json:"lexical"`
	Query         string   `json:"query"`
	Hidden        bool     `json:"want_hidden_dependency"`
	Sources       []string `json:"expected_sources"`
	Field         string   `json:"expected_field"`
	LiteralSource string   `json:"expected_literal_source"`
	LiteralValue  string   `json:"expected_literal_value"`
	ScalarText    string   `json:"expected_scalar_text"`
}

// A dropped dependency, an over-conservative shadow/unused-function result,
// leaked formal source, or dropped/rewritten Unicode predicate must fail here.
func loadScalarScopeMatrix(t testing.TB) []scalarScopeCase {
	t.Helper()
	contents, err := os.ReadFile("testdata/kusto_scalar_scope_matrix.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Package string            `json:"reference_package"`
		Version string            `json:"reference_version"`
		Cases   []scalarScopeCase `json:"cases"`
	}
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.Package != "@kusto/language-service-next" || fixture.Version != "12.4.1" {
		t.Fatalf("unexpected scalar scope reference: %s %s", fixture.Package, fixture.Version)
	}
	families := []string{"global-capture", "formal-shadow", "local-shadow", "captured-scalar-alias", "unused-function", "forwarded-table-alias", "unused-table-formal", "captured-table-alias"}
	styles := []string{"compact", "comments", "quoted"}
	wantNames := make(map[string]bool)
	for _, family := range families {
		for depth := 1; depth <= 3; depth++ {
			for _, style := range styles {
				wantNames[fmt.Sprintf("%s/depth-%d/%s", family, depth, style)] = true
			}
		}
	}
	if len(fixture.Cases) != len(wantNames) {
		t.Fatalf("scope matrix has %d cases, want %d", len(fixture.Cases), len(wantNames))
	}
	queries := make(map[string]bool)
	hidden := 0
	for _, tc := range fixture.Cases {
		if !wantNames[tc.Name] || tc.Name != fmt.Sprintf("%s/depth-%d/%s", tc.Family, tc.Depth, tc.Lexical) {
			t.Fatalf("duplicate or unexpected scope identity: %q", tc.Name)
		}
		delete(wantNames, tc.Name)
		if tc.Query == "" || len(tc.Query) > 4096 || queries[tc.Query] || len(tc.Sources) == 0 || tc.Field == "" || tc.LiteralSource == "" || tc.LiteralValue == "" || tc.ScalarText == "" {
			t.Fatalf("unbounded, duplicate or incomplete scope case: %q", tc.Name)
		}
		queries[tc.Query] = true
		if tc.Hidden {
			hidden++
		}
	}
	if hidden != 36 {
		t.Fatalf("scope matrix has %d hidden cases, want 36 hidden and 36 complete controls", hidden)
	}
	return fixture.Cases
}

func checkScalarScopeResult(t testing.TB, tc scalarScopeCase, api string, errors, sources, patterns []string, flow *QueryDataflow, conditions []Condition, expression *semanticExpressionFingerprint) {
	t.Helper()
	if !reflect.DeepEqual(sources, tc.Sources) || len(patterns) != 0 {
		t.Errorf("%s sources=%q patterns=%q, want sources=%q: %s", api, sources, patterns, tc.Sources, tc.Query)
	}
	if tc.Hidden && flow != nil && flow.Complete || !tc.Hidden && (flow == nil || !flow.Complete) {
		t.Errorf("%s flow=%+v, want hidden dependency=%t: %s", api, flow, tc.Hidden, tc.Query)
	}
	if tc.Hidden {
		if len(errors) == 0 {
			t.Errorf("%s missing hidden scalar-subquery diagnostic: %s", api, tc.Query)
		}
		for _, message := range errors {
			if !strings.Contains(message, "scalar subquery dataflow") && !strings.Contains(message, "scalar let reference may resolve") {
				t.Errorf("%s unexpected diagnostic %q: %s", api, message, tc.Query)
			}
		}
	} else if len(errors) != 0 {
		t.Errorf("%s complete control has errors=%q: %s", api, errors, tc.Query)
	}
	if len(conditions) != 1 {
		t.Errorf("%s conditions=%+v, want one literal predicate: %s", api, conditions, tc.Query)
	}
	literalCount := 0
	for _, condition := range conditions {
		if condition.Field != tc.Field {
			continue
		}
		literalCount++
		if condition.Operator != "==" || condition.Negated || condition.RHS == nil || condition.RHS.Kind != OperandString || condition.RHS.Source != tc.LiteralSource || condition.RHS.Value != tc.LiteralValue {
			t.Errorf("%s changed authored literal predicate: %+v RHS=%+v, want %q (%q)", api, condition, condition.RHS, tc.LiteralSource, tc.LiteralValue)
		}
	}
	if literalCount != 1 {
		t.Errorf("%s literal predicate count=%d, want one", api, literalCount)
	}
	// UDF comparisons remain unevaluated scalar predicates, not Conditions.
	// Assert the complete AND tree so dropping either predicate cannot pass.
	if expression == nil || expression.Operator != BooleanAnd || len(expression.Children) != 2 {
		t.Errorf("%s lost root AND expression: %+v", api, expression)
		return
	}
	scalar := expression.Children[0]
	literal := expression.Children[1]
	if scalar.Operator != BooleanScalar || scalar.Scalar == nil || scalar.Scalar.Text != tc.ScalarText || scalar.Scalar.Negated || literal.Operator != BooleanCondition || literal.Condition == nil || literal.Condition.Field != tc.Field {
		t.Errorf("%s changed scalar/literal expression: %+v %+v, want scalar %q", api, scalar, literal, tc.ScalarText)
	}
}

func TestKQLGeneratedScalarScopeConformance(t *testing.T) {
	for _, tc := range loadScalarScopeMatrix(t) {
		t.Run(tc.Name, func(t *testing.T) { checkScalarScopeAPIs(t, tc) })
	}
}

func checkScalarScopeAPIs(t *testing.T, tc scalarScopeCase) {
	t.Helper()
	if errors := Validate(tc.Query); len(errors) != 0 {
		t.Fatalf("generated supported query rejected: %v", errors)
	}
	for api, result := range map[string]*ParseResult{
		"extract":                      ExtractConditions(tc.Query),
		"extract context":              ExtractConditionsContext(context.Background(), tc.Query),
		"extract declarations":         ExtractConditionsWithDeclarations(tc.Query),
		"extract declarations context": ExtractConditionsWithDeclarationsContext(context.Background(), tc.Query),
	} {
		checkScalarScopeResult(t, tc, api, result.Errors, result.DataSources, result.DataSourcePatterns, result.Dataflow, result.Conditions, fingerprintParseResult(result).Expression)
	}
	for api, result := range map[string]*SemanticQuery{
		"analyze":                      AnalyzeQuery(tc.Query),
		"analyze context":              AnalyzeQueryContext(context.Background(), tc.Query),
		"analyze declarations":         AnalyzeQueryWithDeclarations(tc.Query),
		"analyze declarations context": AnalyzeQueryWithDeclarationsContext(context.Background(), tc.Query),
	} {
		checkScalarScopeResult(t, tc, api, result.Errors, result.DataSources, result.DataSourcePatterns, result.Dataflow, result.Conditions, fingerprintSemanticQuery(result).Expression)
	}
}

// Mutation chooses one supported scope shape, then varies actual authored string
// bytes and comment count. Expectations stay independent of the parser. Each
// input does two parses; no arbitrary syntax, recursion, or full-matrix sweep.
func FuzzKQLScalarScopeConformance(f *testing.F) {
	cases := append(loadScalarScopeMatrix(f), loadScalarScopeRegressions(f)...)
	for i := range cases {
		f.Add([]byte{byte(i), byte(i % 4), byte(i)})
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 || len(data) > 64 {
			return
		}
		tc := cases[int(data[0])%len(cases)]
		value := "café🧁-" + hex.EncodeToString(data[2:])
		source := "'" + value + "'"
		tc.Query = strings.Repeat("// 🧁 toscalar(W|count) { let Q=1; }\n", int(data[1]%4)) + strings.Replace(tc.Query, tc.LiteralSource, source, 1)
		tc.LiteralSource, tc.LiteralValue = source, value
		if len(tc.Query) > 4096 {
			t.Fatal("generated fuzz query exceeds 4096-byte bound")
		}
		extract := ExtractConditions(tc.Query)
		checkScalarScopeResult(t, tc, "extract", extract.Errors, extract.DataSources, extract.DataSourcePatterns, extract.Dataflow, extract.Conditions, fingerprintParseResult(extract).Expression)
		analyze := AnalyzeQuery(tc.Query)
		checkScalarScopeResult(t, tc, "analyze", analyze.Errors, analyze.DataSources, analyze.DataSourcePatterns, analyze.Dataflow, analyze.Conditions, fingerprintSemanticQuery(analyze).Expression)
	})
}

func loadScalarScopeRegressions(t testing.TB) []scalarScopeCase {
	t.Helper()
	contents, err := os.ReadFile("testdata/kusto_scalar_scope_matrix.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []scalarScopeCase `json:"regressions"`
	}
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) != 16 {
		t.Fatalf("bare-return regressions=%d, want 16", len(fixture.Cases))
	}
	return fixture.Cases
}

func TestScalarScopeBareBodyInventory(t *testing.T) {
	cases := loadScalarScopeRegressions(t)
	// Go-only authored-source control: Q is an unknown physical table before a
	// later scalar declaration. Reference binding needs a real catalog for Q.
	cases = append(cases, scalarScopeCase{Name: "physical-before-later-scalar",
		Query:   `let F=(){Q}; let Q=1; let Outer=(){toscalar(F()|count)}; T|where a==Outer() | where ['méssage'] == 'café🧁scope'`,
		Sources: []string{"Q", "T"}, Hidden: true, Field: "méssage", ScalarText: "a==Outer()",
		LiteralSource: `'café🧁scope'`, LiteralValue: "café🧁scope"})
	seen := make(map[string]bool)
	for _, tc := range cases {
		if tc.Name == "" || seen[tc.Name] || len(tc.Query) == 0 || len(tc.Query) > 4096 {
			t.Fatalf("invalid bare-return regression: %q", tc.Name)
		}
		seen[tc.Name] = true
		t.Run(tc.Name, func(t *testing.T) { checkScalarScopeAPIs(t, tc) })
	}
}

// These SDK-accepted calls preserve exact local binding identity under quoting.
func TestScalarScopeQuotedFunctionCalls(t *testing.T) {
	contents, err := os.ReadFile("testdata/kusto_scalar_scope_matrix.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []scalarScopeCase `json:"quoted_function_calls"`
	}
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) != 10 {
		t.Fatalf("quoted function cases=%d, want 10", len(fixture.Cases))
	}
	seen := make(map[string]bool)
	for _, tc := range fixture.Cases {
		if tc.Name == "" || seen[tc.Name] || len(tc.Query) == 0 || len(tc.Query) > 4096 || !reflect.DeepEqual(tc.Sources, []string{"T"}) || len(tc.Errors) != 0 {
			t.Fatalf("invalid quoted function regression: %q", tc.Name)
		}
		seen[tc.Name] = true
		t.Run(tc.Name, func(t *testing.T) {
			if errors := Validate(tc.Query); len(errors) != 0 {
				t.Errorf("supported query rejected: %v", errors)
			}
			check := func(api string, errors, sources, patterns []string, conditions []Condition, incomplete bool, owned bool) {
				if len(errors) != 0 || !owned || incomplete || len(conditions) != 0 || len(patterns) != 0 || !reflect.DeepEqual(sources, tc.Sources) {
					t.Errorf("%s errors=%q incomplete=%t sources=%q patterns=%q conditions=%+v, want errors=%q sources=%q", api, errors, incomplete, sources, patterns, conditions, tc.Errors, tc.Sources)
				}
			}
			for api, result := range map[string]*ParseResult{
				"extract":                      ExtractConditions(tc.Query),
				"extract context":              ExtractConditionsContext(context.Background(), tc.Query),
				"extract declarations":         ExtractConditionsWithDeclarations(tc.Query),
				"extract declarations context": ExtractConditionsWithDeclarationsContext(context.Background(), tc.Query),
			} {
				check(api, result.Errors, result.DataSources, result.DataSourcePatterns, result.Conditions, result.ExpressionIncomplete, result.BindingGraph != nil && result.BindingGraph.Complete && len(result.BindingGraph.Invocations) > 0)
			}
			for api, result := range map[string]*SemanticQuery{
				"analyze":                      AnalyzeQuery(tc.Query),
				"analyze context":              AnalyzeQueryContext(context.Background(), tc.Query),
				"analyze declarations":         AnalyzeQueryWithDeclarations(tc.Query),
				"analyze declarations context": AnalyzeQueryWithDeclarationsContext(context.Background(), tc.Query),
			} {
				check(api, result.Errors, result.DataSources, result.DataSourcePatterns, result.Conditions, result.ExpressionIncomplete, result.BindingGraph != nil && result.BindingGraph.Complete && len(result.BindingGraph.Invocations) > 0)
			}
		})
	}
}

func TestQuotedAggregateCallPreservesOpaqueIdentity(t *testing.T) {
	query := `T | summarize Result=['count'](v)`
	if errors := Validate(query); len(errors) != 0 {
		t.Fatal(errors)
	}
	result := ExtractConditions(query)
	if len(result.Aggregations) != 1 {
		t.Fatalf("aggregations=%+v", result.Aggregations)
	}
	aggregate := result.Aggregations[0]
	if aggregate.Function != "count" || aggregate.Column != "Result" {
		t.Fatalf("quoted aggregate identity lost: %+v", aggregate)
	}
	unaliased := ExtractConditions(`T | summarize ['count'](v)`)
	if len(unaliased.Aggregations) != 1 || unaliased.Aggregations[0].Function != "count" || unaliased.Aggregations[0].Column != "" {
		t.Fatalf("quoted aggregate inferred output: %+v", unaliased.Aggregations)
	}
}
