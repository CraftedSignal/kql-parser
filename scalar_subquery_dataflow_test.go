package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestReachableScalarTabularSubqueriesMakeDataflowIncomplete(t *testing.T) {
	queries := map[string]string{
		"scalar function":                      `let X=(n:long){toscalar(U | count)}; T | where A==X(1)`,
		"scalar function source precedes root": `let X=(){toscalar(U | count)}; T | where A==X()`,
		"scalar function wildcard source":      `let F=(){toscalar(union K*, Other | count)}; T|where A==F()`,
		"comments and strings in reachable function": `let F=(){// toscalar(V|count)
let S='toscalar(W|count)'; toscalar(U|count)}; T|where A==F()`,
		"declared parameter preserves source offsets": `declare query_parameters(x:string = 'café'); // café
 let F=(){toscalar(U|count)}; T|where A==F()`,
		"multiple declarations preserve selected spans": `declare query_parameters(a:string = 'café'); let F=(){toscalar(U|count)}; declare query_parameters(b:string = '🧁'); let G=(){F()}; T|where A==G()`,
		"nested local scalar function":                  `let X=(){let Inner=(){toscalar(U|count)}; Inner()}; T|where A==X()`,
		"nested scalar let":                             `let X=(){let Q=toscalar(U|count); Q}; T|where A==X()`,
		"unused local scalar let":                       `let F=(){let Unused=toscalar(V|count); let Needed=toscalar(U|count); Needed}; T|where A==F()`,
		"unused nested function":                        `let X=(){let Inner=(){toscalar(U|count)}; let Unused=(){toscalar(V|count)}; Inner()}; T|where A==X()`,
		"tabular function inside scalar subquery":       `let F=(){U}; let X=(){toscalar(F()|count)}; T|where A==X()`,
		"shadowed scalar function":                      `let X=(){toscalar(U | count)}; let X=(){toscalar(V | count)}; T | where A==X()`,
		"zero argument scalar function":                 `let X=(){toscalar(U|count)}; T|where X()==1`,
		"scalar let":                                    `let n=toscalar(U | count); T | where A==n`,
		"nested tabular udf":                            `let F=(){U | where V==1}; let X=(n:long){toscalar(F() | count)}; T | where A==X(1)`,
		"compact tabular udf":                           `let F=(){U}; let X=(n:long){toscalar(F() | count)}; T | where A==X(1)`,
		"tabular let alias":                             `let Y=U; let F=(n:long){toscalar(Y | count)}; T | where A==F(1)`,
		"nested scalar udf":                             `let Inner=(n:long){toscalar(U | count)}; let X=(n:long){Inner(n)}; T | where A==X(1)`,
		"global scalar let":                             `let Q=toscalar(U | count); let X=(n:long){Q+n}; T | where A==X(1)`,
		"global scalar let transitive":                  `let Q=toscalar(U | count); let X=(n:long){Q+n}; let Outer=(n:long){X(n)}; T | where A==Outer(1)`,
		"datatable subquery":                            `let F=(n:long){toscalar(datatable(x:long)[1] | count)}; T | where A==F(1)`,
		"pipe-free datatable argument":                  `let F=(n:long){toscalar(datatable(x:long)[1])}; T | where A==F(1)`,
		"bare table argument":                           `let F=(n:long){toscalar(U)}; T | where A==F(1)`,
		"tabular UDF argument":                          `let F2=(){U}; let X=(n:long){toscalar(F2())}; T | where A==X(1)`,
		"tabular formal argument":                       `let F=(T:(a:int)){toscalar(T)}; U | where A==F(U)`,
		"unproven tabular formal actual":                `let F=(T:(A:long)){toscalar(T|count)}; V | where X==F(U)`,
		"unused tabular formal actual":                  `let F=(Tab:(v:long)){toscalar(T|count)}; V | where a==F(U)`,
		"tabular formal actual with nested call":        `let Inner=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(Tab:(v:long)){Inner(Tab)}; T | where a==Outer(U)`,
		"nested forwarding multiple invocations":        `let Inner=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(Tab:(v:long)){Inner(Tab)}; V | where a==Outer(U) or a==Outer(W)`,
		"tabular formal with scalar default":            `let F=(Tab:(v:long),n:long=1){toscalar(Tab|count)}; V | where a==F(U)`,
		"case-distinct tabular formals":                 `let F=(Tab:(v:long),tab:(v:long)){toscalar(Tab|count)+toscalar(tab|count)}; V | where a==F(U,W)`,
		"quoted tabular actual":                         `let F=(Tab:(v:long)){toscalar(Tab|count)}; V | where a==F(['U'])`,
		"local shadows table formal":                    `let F=(Tab:(v:long)){let Tab=datatable(v:long)[1];toscalar(Tab|count)}; V | where a==F(U)`,
		"recursive scalar subquery fails closed":        `let F=(Tab:(v:long)){toscalar(F(Tab)|count)}; V | where a==F(U)`,
		"unresolved table actual stays incomplete":      `let F=(Tab:(v:long)){toscalar(Tab|count)}; V | where a==F(Unknown())`,
		"tabular formal actual through alias":           `let Alias=U; let F=(Tab:(v:long)){toscalar(Tab|count)}; T | where a==F(Alias)`,
		"tabular formal actual wildcard multiple calls": `let F=(Tab:(A:long)){toscalar(Tab|count)}; V | where X==F((union K*,Other)) or X==F((union L*,Another))`,
		"nested shadowed function actual":               `let F=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(){let F=(Tab:(v:long)){toscalar(U|count)}; F(W)}; V | where a==Outer()`,
		"outer call survives nested shadowing":          `let F=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(){let F=(n:long){toscalar(U|count)}; F(1)}; V | where a==F(W) and a==Outer()`,
		"actual matches formal in unrelated function":   `let F=(Tab:(v:long)){toscalar(Tab|count)}; T | where A==F(Tab)`,
		"sibling local function does not shadow global": `let F=(Tab:(v:long)){toscalar(Tab|count)}; let A=(){let F=(n:long, Tab:(v:long)){toscalar(U|count)}; F(1,W)}; let B=(){F(X)}; V | where a==A() or a==B()`,
		"function call shares column name":              `let X=(n:long){toscalar(U|count)}; T|extend X=1|where X(1)==2`,
		"nested call shares column name":                `let X=(n:long){toscalar(U|count)}; let Outer=(){X(1)}; T|extend X=1|where Outer()==2`,
		"bare scalar column ambiguity":                  `let U=datatable(v:long)[1]; let X=toscalar(U|count); T|extend X=1|where B==X`,
		"datatable column ambiguity":                    `let U=datatable(v:long)[1]; let X=toscalar(U|count); datatable(X:long)[1]|where X==1`,
		"referenced local scalar alias":                 `let Q=toscalar(U | count); let F=(n:long){let A=Q; A}; T | where A==F(1)`,
	}
	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			if errors := Validate(query); len(errors) != 0 {
				t.Fatalf("Microsoft-valid KQL rejected by syntax validator: %v", errors)
			}
			extract := ExtractConditions(query)
			extractContext := ExtractConditionsContext(context.Background(), query)
			analyze := AnalyzeQuery(query)
			analyzeContext := AnalyzeQueryContext(context.Background(), query)
			for api, result := range map[string]struct {
				errors   []string
				sources  []string
				patterns []string
				flow     *QueryDataflow
			}{
				"extract":         {extract.Errors, extract.DataSources, extract.DataSourcePatterns, extract.Dataflow},
				"extract context": {extractContext.Errors, extractContext.DataSources, extractContext.DataSourcePatterns, extractContext.Dataflow},
				"analyze":         {analyze.Errors, analyze.DataSources, analyze.DataSourcePatterns, analyze.Dataflow},
				"analyze context": {analyzeContext.Errors, analyzeContext.DataSources, analyzeContext.DataSourcePatterns, analyzeContext.Dataflow},
			} {
				joinedErrors := strings.Join(result.errors, " ")
				if !strings.Contains(joinedErrors, "scalar subquery dataflow") && !strings.Contains(joinedErrors, "scalar let reference may resolve") {
					t.Errorf("%s errors = %q, want explicit incomplete scalar-subquery or binding-ambiguity diagnostic", api, result.errors)
				}
				if name == "scalar function" && strings.Contains(joinedErrors, "tabular function formal") {
					t.Errorf("%s errors = %q, diagnostic must not claim unresolved tabular formals without evidence", api, result.errors)
				}
				if result.flow != nil && result.flow.Complete {
					t.Errorf("%s published complete rowset dataflow: %+v", api, result.flow)
				}
				wantSources := []string{"T"}
				if name == "scalar function" || name == "zero argument scalar function" || name == "scalar function source precedes root" || name == "nested scalar udf" || name == "nested call shares column name" || name == "function call shares column name" || name == "nested local scalar function" || name == "declared parameter preserves source offsets" || name == "multiple declarations preserve selected spans" || name == "scalar function wildcard source" || name == "comments and strings in reachable function" || name == "nested scalar let" || name == "unused local scalar let" || name == "unused nested function" || name == "tabular function inside scalar subquery" {
					wantSources = []string{"U", "T"}
				}
				if name == "scalar function wildcard source" {
					wantSources = []string{"Other", "T"}
				}
				if name == "compact tabular udf" || name == "tabular UDF argument" {
					wantSources = []string{"U", "T"}
				}
				if name == "shadowed scalar function" {
					wantSources = []string{"V", "T"}
				}
				if name == "tabular formal argument" {
					wantSources = []string{"U"}
				}
				if name == "unproven tabular formal actual" {
					wantSources = []string{"V", "U"}
				}
				if name == "unused tabular formal actual" {
					wantSources = []string{"T", "V", "U"}
				}
				if name == "tabular formal actual with nested call" {
					wantSources = []string{"T", "U"}
				}
				if name == "nested forwarding multiple invocations" {
					wantSources = []string{"V", "U", "W"}
				}
				if name == "tabular formal with scalar default" || name == "quoted tabular actual" || name == "local shadows table formal" || name == "recursive scalar subquery fails closed" {
					wantSources = []string{"V", "U"}
				}
				if name == "case-distinct tabular formals" {
					wantSources = []string{"V", "U", "W"}
				}
				if name == "unresolved table actual stays incomplete" {
					wantSources = []string{"V"}
				}
				if name == "tabular formal actual through alias" {
					wantSources = []string{"U", "T"}
				}
				if name == "tabular formal actual wildcard multiple calls" {
					wantSources = []string{"V", "Other", "Another"}
					if !reflect.DeepEqual(result.patterns, []string{"K*", "L*"}) {
						t.Errorf("%s patterns = %q, want [K* L*]", api, result.patterns)
					}
				}
				if name == "nested shadowed function actual" {
					wantSources = []string{"U", "V", "W"}
				}
				if name == "outer call survives nested shadowing" {
					wantSources = []string{"U", "V", "W"}
				}
				if name == "actual matches formal in unrelated function" {
					wantSources = []string{"T", "Tab"}
				}
				if name == "sibling local function does not shadow global" {
					wantSources = []string{"U", "V", "W", "X"}
				}
				if name == "scalar let" || name == "global scalar let" || name == "global scalar let transitive" || name == "tabular let alias" || name == "referenced local scalar alias" {
					wantSources = []string{"U", "T"}
				}
				if name == "datatable column ambiguity" {
					wantSources = nil
				}
				if name == "scalar function wildcard source" && !reflect.DeepEqual(result.patterns, []string{"K*"}) {
					t.Errorf("%s patterns = %q, want [K*]", api, result.patterns)
				}
				if !reflect.DeepEqual(result.sources, wantSources) {
					t.Errorf("%s sources = %q, want %q", api, result.sources, wantSources)
				}
			}
		})
	}
}

func TestScalarFormalInventoryHonorsCancellationAndBudgets(t *testing.T) {
	query := `let F=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(){let Alias=U; let Alias2=Alias; F(Alias2)}; V | where a==Outer()`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(ctx, query); len(got.Errors) == 0 || !strings.Contains(got.Errors[0], "context canceled") || len(got.Conditions) != 0 {
		t.Fatalf("canceled source traversal returned partial results: %+v", got)
	}
	for name, limits := range map[string]parseLimits{
		"work":           func() parseLimits { l := defaultParseLimits(); l.maxWork = 1; return l }(),
		"metadata items": func() parseLimits { l := defaultParseLimits(); l.maxMetadataItems = 0; return l }(),
		"metadata bytes": func() parseLimits { l := defaultParseLimits(); l.maxMetadataBytes = 0; return l }(),
	} {
		t.Run(name, func(t *testing.T) {
			got := extractConditionsContext(context.Background(), query, limits)
			if len(got.Errors) == 0 || len(got.Conditions) != 0 || got.Dataflow != nil {
				t.Fatalf("budget exhaustion returned partial results: %+v", got)
			}
		})
	}
}

func TestNestedTabularFormalAliasForwarding(t *testing.T) {
	queries := []struct {
		name    string
		query   string
		sources []string
	}{
		{
			name:    "formal passed through local alias",
			query:   `let F=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(A:(v:long)){let Alias=A; F(Alias)}; V | where a==Outer(U)`,
			sources: []string{"V", "U"},
		},
		{
			name:    "multi-hop aliases",
			query:   `let F=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(){let Alias=U; let Alias2=Alias; F(Alias2)}; V | where a==Outer()`,
			sources: []string{"V", "U"},
		},
		{
			name:    "declaration scope survives nested shadow",
			query:   `let F=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(){let A=U; let Alias=A; let Inner=(){let A=W; F(Alias)}; Inner()}; V | where a==Outer()`,
			sources: []string{"V", "U"},
		},
	}
	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			if errors := Validate(tc.query); len(errors) != 0 {
				t.Fatalf("KQL rejected by syntax validator: %v", errors)
			}
			extract := ExtractConditions(tc.query)
			extractContext := ExtractConditionsContext(context.Background(), tc.query)
			analyze := AnalyzeQuery(tc.query)
			analyzeContext := AnalyzeQueryContext(context.Background(), tc.query)
			for api, result := range map[string]struct {
				errors  []string
				sources []string
				flow    *QueryDataflow
			}{
				"extract":         {extract.Errors, extract.DataSources, extract.Dataflow},
				"extract context": {extractContext.Errors, extractContext.DataSources, extractContext.Dataflow},
				"analyze":         {analyze.Errors, analyze.DataSources, analyze.Dataflow},
				"analyze context": {analyzeContext.Errors, analyzeContext.DataSources, analyzeContext.Dataflow},
			} {
				if !reflect.DeepEqual(result.sources, tc.sources) {
					t.Errorf("%s sources = %q, want %q", api, result.sources, tc.sources)
				}
				if len(result.errors) == 0 || result.flow != nil && result.flow.Complete {
					t.Errorf("%s should retain incomplete hidden-subquery metadata: errors=%q flow=%+v", api, result.errors, result.flow)
				}
			}
		})
	}
}

func TestScalarFormalAliasForwardingInBatch(t *testing.T) {
	query := `let F=(Tab:(v:long)){toscalar(Tab|count)}; let Outer=(A:(v:long)){let Alias=A; F(Alias)}; V | where a==Outer(U);`
	for name, result := range map[string]*ParseBatchResult{
		"batch":         ParseBatch(query),
		"batch context": ParseBatchContext(context.Background(), query),
	} {
		if len(result.Errors) != 0 || len(result.Results) != 1 || result.Results[0].Result == nil {
			t.Fatalf("%s result = %+v", name, result)
		}
		if got, want := result.Results[0].Result.DataSources, []string{"V", "U"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s sources = %q, want %q", name, got, want)
		}
	}
}

func TestResolveScalarActualStopsAliasCycles(t *testing.T) {
	stream := antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream("A B")), antlr.TokenDefaultChannel)
	stream.Fill()
	tokens := stream.GetAllTokens()
	if len(tokens) < 2 || !isKQLNameToken(tokens[0]) || !isKQLNameToken(tokens[1]) {
		t.Fatalf("cycle test tokens = %#v", tokens)
	}
	a := &scalarSubqueryScope{name: "A"}
	b := &scalarSubqueryScope{name: "B"}
	a.binding = scalarSubqueryBinding{tabular: true, rhs: []antlr.Token{tokens[1]}, env: b}
	b.binding = scalarSubqueryBinding{tabular: true, rhs: []antlr.Token{tokens[0]}, env: a}

	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	got := resolveScalarActual([]antlr.Token{tokens[0]}, a, nil, budget)
	if len(got) != 0 {
		t.Fatalf("cyclic aliases resolved to %q; want fail-closed empty result", got[0].GetText())
	}
}

func TestUnreachableAndScalarOnlyBindingsKeepCompleteDataflow(t *testing.T) {
	for name, query := range map[string]string{
		"unused subquery let":            `let n=toscalar(U | count); T | where A==1`,
		"unused scalar function":         `let X=(n:long){toscalar(U | count)}; T | where A==1`,
		"scalar formal shadows global":   `let Q=toscalar(U | count); let F=(Q:long){Q + 1}; T | where A==F(1)`,
		"nested formal shadows global":   `let Q=toscalar(U | count); let Inner=(Q:long){Q}; let Outer=(Q:long){Inner(1)}; T | where A==Outer(1)`,
		"scalar toscalar argument":       `let F=(n:long){toscalar(n)}; T | where A==F(1)`,
		"grouped scalar formal":          `let F=(n:long){toscalar((((n))))}; T | where A==F(1)`,
		"grouped second scalar formal":   `let F=(a:long,b:string){toscalar(((b)))}; T | where A==F(1,"x")`,
		"scalar toscalar expression":     `let F=(n:long){toscalar(1+2)}; T | where A==F(1)`,
		"member name not a binding":      `let Q=toscalar(U | count); T | where Payload.Q==1`,
		"project alias is not a read":    `let X=toscalar(U|count); T|project X=1`,
		"project field list role":        `let X=toscalar(U|count); T|project-away X`,
		"extend alias is not a read":     `let X=toscalar(U|count); T|extend X=1`,
		"rename target is not a read":    `let X=toscalar(U|count); T|project-rename X=A`,
		"summarize alias is not a read":  `let X=toscalar(U|count); T|summarize X=count()`,
		"uninvoked scalar function name": `let X=(){toscalar(U | count)}; T | where X==1`,
		"member function name":           `let X=(){toscalar(U | count)}; T | where Payload.X(1)==1`,
		"local declaration order":        `let Q=1; let U=datatable(x:int)[1]; let F=(){let A=Q; let Q=toscalar(U|count); A}; T | where B==F()`,
		"used ordinary scalar function":  `let Add=(n:long){n+1}; T | where A==Add(1)`,
		"unused local subquery":          `let U=datatable(B:long)[2]; let F=(n:long){let Q=toscalar(U | count); n}; T | where A==F(1)`,
		"local shadows global subquery":  `let Q=toscalar(U | count); let F=(n:long){let Q=n; Q}; T | where A==F(1)`,
	} {
		t.Run(name, func(t *testing.T) {
			extract := ExtractConditions(query)
			analyze := AnalyzeQuery(query)
			for api, result := range map[string]struct {
				errors  []string
				sources []string
				flow    *QueryDataflow
			}{
				"extract": {extract.Errors, extract.DataSources, extract.Dataflow},
				"analyze": {analyze.Errors, analyze.DataSources, analyze.Dataflow},
			} {
				if len(result.errors) != 0 || result.flow == nil || !result.flow.Complete {
					t.Errorf("%s should retain a complete dataflow: errors=%q flow=%+v", api, result.errors, result.flow)
				}
				wantSources := []string{"T"}
				if name == "unused subquery let" || name == "scalar formal shadows global" || name == "nested formal shadows global" || name == "local shadows global subquery" || name == "member name not a binding" || strings.Contains(name, "alias is not a read") || name == "rename target is not a read" || name == "project field list role" || name == "nested function captures outer formal" || strings.Contains(name, "nested formal shadows global") || strings.Contains(name, "local shadows global") {
					wantSources = []string{"U", "T"}
				}
				if !reflect.DeepEqual(result.sources, wantSources) {
					t.Errorf("%s sources = %q, want %q", api, result.sources, wantSources)
				}
			}
		})
	}
}

func TestKustoOracleNestedScalarScopes(t *testing.T) {
	type testCase struct {
		Name                 string `json:"name"`
		Query                string `json:"query"`
		WantHiddenDependency bool   `json:"want_hidden_dependency"`
	}
	var fixture struct {
		Cases []testCase `json:"cases"`
	}
	contents, err := os.ReadFile("testdata/kusto_scalar_subquery_scopes.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("nested scalar-scope oracle fixture is empty")
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			if errors := Validate(tc.Query); len(errors) != 0 {
				t.Fatalf("oracle-valid KQL rejected by syntax validator: %v", errors)
			}
			extract := ExtractConditions(tc.Query)
			extractContext := ExtractConditionsContext(context.Background(), tc.Query)
			analyze := AnalyzeQuery(tc.Query)
			analyzeContext := AnalyzeQueryContext(context.Background(), tc.Query)
			for api, result := range map[string]struct {
				errors []string
				flow   *QueryDataflow
			}{
				"extract":         {extract.Errors, extract.Dataflow},
				"extract context": {extractContext.Errors, extractContext.Dataflow},
				"analyze":         {analyze.Errors, analyze.Dataflow},
				"analyze context": {analyzeContext.Errors, analyzeContext.Dataflow},
			} {
				scalarPredicate, constructorControl := map[string]string{
					"scalar table actual without subquery":         "a==G(U,1)",
					"nested scalar table actual without subquery":  "a==Outer(U) or a==Outer(W)",
					"unrelated local does not shadow table actual": "a==G(W)",
					"alias captures table before local shadow":     "a==Outer()",
				}[tc.Name]
				if constructorControl {
					value := map[string]any{"extract": extract, "extract context": extractContext, "analyze": analyze, "analyze context": analyzeContext}[api]
					root := legacyParseResult(t, value)
					body := legacyOwnedBody(t, value, "V")
					if len(result.errors) != 0 || !root.BindingGraph.Complete || len(root.BindingGraph.Invocations) != 1 || result.flow == nil || !result.flow.Complete {
						t.Fatalf("%s constructor lineage was not propagated: %+v", api, root)
					}
					call := root.BindingGraph.Invocations[0]
					var declaration *BindingDeclaration
					for i := range root.BindingGraph.Declarations {
						d := &root.BindingGraph.Declarations[i]
						if d.ID == call.DeclarationID {
							declaration = d
						}
					}
					if declaration == nil || declaration.Name != "V" || declaration.Expression != "datatable(a:long)[1]" || call.Kind != "let" || !call.Complete {
						t.Fatalf("%s expected only V constructor invocation: %+v", api, root.BindingGraph)
					}
					if body.Dataflow == nil || !body.Dataflow.Complete || len(body.Dataflow.Scopes) != 1 || body.Dataflow.Scopes[0].Mode != "closed" || len(body.Dataflow.Stages) != 1 || body.Dataflow.Stages[0].Command != "datatable" || body.Dataflow.Stages[0].Source != "datatable(a:long)[1]" || len(body.Dataflow.Stages[0].Inputs) != 0 || len(body.Dataflow.Diagnostics) != 0 || len(body.Dataflow.Bindings) != 1 || body.Dataflow.Bindings[0].Field != "a" || body.Dataflow.Bindings[0].DeclaredType != "long" || body.Dataflow.Bindings[0].Kind != "generated" || body.Dataflow.Bindings[0].InputScopeID != "" {
						t.Fatalf("%s constructor owner changed: %+v", api, body)
					}
					if len(root.Dataflow.Scopes) != 2 || root.Dataflow.Scopes[0].Mode != "reference" || root.Dataflow.Scopes[0].InvocationID != call.ID || root.Dataflow.Scopes[0].Target == nil || root.Dataflow.Scopes[0].Target.QueryPath != "/binding_graph/invocations/0/body" || root.Dataflow.Scopes[0].Target.ScopeID != body.Dataflow.OutputScopeID {
						t.Fatalf("%s lost V output import: %+v", api, root.Dataflow)
					}
					if root.Expression == nil || root.ExpressionIncomplete || len(root.Conditions) != 0 {
						t.Fatalf("%s scalar lexical predicate changed: %+v", api, root)
					}
					if tc.Name == "nested scalar table actual without subquery" {
						if root.Expression.Operator != "or" || len(root.Expression.Children) != 2 {
							t.Fatalf("%s scalar Boolean composition changed: %+v", api, root.Expression)
						}
						for i, text := range []string{"a==Outer(U)", "a==Outer(W)"} {
							child := root.Expression.Children[i]
							if child == nil || child.Operator != "scalar" || child.Scalar == nil || child.Scalar.Text != text || child.Scalar.EnvironmentID != root.BindingGraph.RootEnvironmentID {
								t.Fatalf("%s scalar Boolean leaf changed: %+v", api, child)
							}
						}
					} else if root.Expression.Operator != "scalar" || root.Expression.Scalar == nil || root.Expression.Scalar.Text != scalarPredicate || root.Expression.Scalar.EnvironmentID != root.BindingGraph.RootEnvironmentID {
						t.Fatalf("%s scalar lexical predicate changed: %+v", api, root.Expression)
					}
					for _, warning := range append(append([]string{}, root.Warnings...), body.Warnings...) {
						if strings.Contains(warning, "scalar subquery dataflow") || strings.Contains(warning, "scalar let reference may resolve") {
							t.Fatalf("%s scalar actual mislabeled: %s", api, warning)
						}
					}
					continue
				}
				if tc.WantHiddenDependency {
					joined := strings.Join(result.errors, " ")
					if !strings.Contains(joined, "scalar subquery dataflow") && !strings.Contains(joined, "scalar let reference may resolve") {
						t.Errorf("%s errors = %q, want hidden scalar-subquery dependency", api, result.errors)
					}
					if result.flow != nil && result.flow.Complete {
						t.Errorf("%s published complete rowset dataflow: %+v", api, result.flow)
					}
				} else if len(result.errors) != 0 || result.flow == nil || !result.flow.Complete {
					t.Errorf("%s should retain a complete dataflow: errors=%q flow=%+v", api, result.errors, result.flow)
				}
			}
		})
	}
}

func TestInlineToScalarKeepsExistingNestedPipelineDataflow(t *testing.T) {
	query := `let a=1; T | extend x=toscalar(U | count)`
	type resultView struct {
		errors  []string
		sources []string
		flow    *QueryDataflow
	}
	queries := map[string]string{
		"extract":                      query,
		"analyze":                      query,
		"extract with scalar function": "let Add=(n:long){n+1}; T | extend x=toscalar(U | count)",
		"analyze with scalar function": "let Add=(n:long){n+1}; T | extend x=toscalar(U | count)",
	}
	for name, input := range queries {
		var result resultView
		if strings.HasPrefix(name, "analyze") {
			parsed := AnalyzeQuery(input)
			result = resultView{parsed.Errors, parsed.DataSources, parsed.Dataflow}
		} else {
			parsed := ExtractConditions(input)
			result = resultView{parsed.Errors, parsed.DataSources, parsed.Dataflow}
		}
		if strings.Contains(strings.Join(result.errors, " "), "scalar subquery dataflow") {
			t.Errorf("%s mislabeled an already represented inline subquery: %v", name, result.errors)
		}
		if result.flow == nil || result.flow.Complete {
			t.Errorf("%s should retain the existing incomplete nested-pipeline model: %+v", name, result.flow)
		}
		if !reflect.DeepEqual(result.sources, []string{"T", "U"}) {
			t.Errorf("%s sources = %q, want [T U]", name, result.sources)
		}
	}
}

func TestLongScalarLetPrefixUsesBoundedLexicalEnvironment(t *testing.T) {
	var query strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&query, "let v%d=1;", i)
	}
	query.WriteString("let U=datatable(v:long)[1]; let F=(n:long){toscalar(U|count)}; T | where A==F(1)")
	limits := defaultParseLimits()
	limits.maxWork = 2000000
	result := extractConditionsContext(context.Background(), query.String(), limits)
	if !strings.Contains(strings.Join(result.Errors, " "), "scalar subquery dataflow") {
		t.Fatalf("long let prefix should exercise bounded reachable-function analysis: errors=%q flow=%+v", result.Errors, result.Dataflow)
	}
}

func TestReachableScalarSourceDiscoveryKeepsCommentChainWithinWorkBudget(t *testing.T) {
	build := func(withScalar bool) string {
		var query strings.Builder
		for i := 0; i < 40; i++ {
			query.WriteString("// ")
			query.WriteString(strings.Repeat("x", 700))
			query.WriteByte('\n')
			query.WriteString("let F")
			query.WriteString(strconv.Itoa(i))
			query.WriteString("=(){")
			if i == 0 && withScalar {
				query.WriteString("toscalar(U|count)")
			} else if i > 0 {
				query.WriteString("F")
				query.WriteString(strconv.Itoa(i - 1))
				query.WriteString("()")
			} else {
				query.WriteByte('1')
			}
			query.WriteString("};\n")
		}
		query.WriteString("T|where A==F39()")
		return query.String()
	}

	withoutScalar := ExtractConditions(build(false))
	if len(withoutScalar.Errors) != 0 {
		t.Fatalf("comment-heavy helper chain without toscalar failed: %v", withoutScalar.Errors)
	}
	withScalar := ExtractConditions(build(true))
	if len(withScalar.Errors) != 1 || !strings.Contains(withScalar.Errors[0], "scalar subquery dataflow") {
		t.Fatalf("comment-heavy reachable scalar chain failed unexpectedly: %v", withScalar.Errors)
	}
	if !reflect.DeepEqual(withScalar.DataSources, []string{"U", "T"}) {
		t.Fatalf("reachable scalar chain sources = %q, want [U T]", withScalar.DataSources)
	}
}

func TestScalarFunctionActualSourcesIndependentOfOperandOrder(t *testing.T) {
	cases := []struct {
		name, prefix string
		expressions  []string
		want         []string
	}{
		{"root siblings", `let F=(n:long){toscalar(T|count)}; let G=(Tab:(v:long),n:long){n}; V | where a==`, []string{`G(U,1)+F(1)`, `F(1)+G(U,1)`}, []string{"T", "V", "U"}},
		{"nested siblings", `let F=(n:long){toscalar(T|count)}; let G=(Tab:(v:long),n:long){n}; let H=(Tab:(v:long)){`, []string{`G(Tab,1)+F(1)`, `F(1)+G(Tab,1)`}, []string{"T", "V", "U"}},
		{"unreachable local", `let F=(n:long){toscalar(T|count)}; let G=(Tab:(v:long),n:long){let Hidden=toscalar(W|count); n}; V | where a==`, []string{`G(U,1)+F(1)`, `F(1)+G(U,1)`}, []string{"T", "V", "U"}},
		{"unrelated local name", `let Hidden=(){let W=1; 0}; let F=(n:long){toscalar(T|count)}; let G=(Tab:(v:long),n:long){n}; V | where a==`, []string{`G(W,1)+F(1)`, `F(1)+G(W,1)`}, []string{"T", "V", "W"}},
		{"called sibling body", `let F=(n:long){toscalar(T|count)}; let G=(n:long){toscalar(U|count)}; V | where a==`, []string{`G(1)+F(1)`, `F(1)+G(1)`}, []string{"T", "U", "V"}},
	}
	for _, tc := range cases {
		for _, expression := range tc.expressions {
			query := tc.prefix + expression
			if tc.name == "nested siblings" {
				query += `}; V | where a==H(U)`
			}
			for name, sources := range map[string][]string{
				"extract": ExtractConditions(query).DataSources,
				"analyze": AnalyzeQuery(query).DataSources,
			} {
				if !reflect.DeepEqual(sources, tc.want) {
					t.Errorf("%s %s %q sources = %q, want %q", tc.name, name, expression, sources, tc.want)
				}
			}
		}
	}
}

func TestScalarFunctionNamedTableActualSources(t *testing.T) {
	var fixture struct {
		Cases []struct {
			Name        string   `json:"name"`
			Query       string   `json:"query"`
			WantSources []string `json:"expected_sources"`
		} `json:"cases"`
	}
	contents, err := os.ReadFile("testdata/kusto_scalar_named_arguments.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("named-argument oracle fixture is empty")
	}
	cases := []struct {
		name, query string
		want        []string
	}{
		{"label shadows function", `let A=(){toscalar(W|count)}; let F=(A:(x:long)){toscalar(A|count)}; T | where F(A=U)>0`, []string{"T", "U"}},
	}
	for _, tc := range fixture.Cases {
		if tc.Name == "" || tc.Query == "" || len(tc.WantSources) == 0 {
			t.Fatalf("oracle fixture case missing name, query, or expected sources: %+v", tc)
		}
		cases = append(cases, struct {
			name, query string
			want        []string
		}{tc.Name, tc.Query, tc.WantSources})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{
				"extract":              ExtractConditions(tc.query),
				"context":              ExtractConditionsContext(context.Background(), tc.query),
				"declarations":         ExtractConditionsWithDeclarations(tc.query),
				"declarations context": ExtractConditionsWithDeclarationsContext(context.Background(), tc.query),
			} {
				if !reflect.DeepEqual(result.DataSources, tc.want) {
					t.Errorf("%s sources=%q errors=%q want %q", name, result.DataSources, result.Errors, tc.want)
				}
			}
			for name, result := range map[string]*SemanticQuery{
				"analyze":              AnalyzeQuery(tc.query),
				"context":              AnalyzeQueryContext(context.Background(), tc.query),
				"declarations":         AnalyzeQueryWithDeclarations(tc.query),
				"declarations context": AnalyzeQueryWithDeclarationsContext(context.Background(), tc.query),
			} {
				if !reflect.DeepEqual(result.DataSources, tc.want) {
					t.Errorf("semantic %s sources=%q errors=%q want %q", name, result.DataSources, result.Errors, tc.want)
				}
			}
		})
	}
}

func TestScalarFunctionInvalidNamedActualMappingFailsClosed(t *testing.T) {
	queries := []string{
		`let F=(A:(x:long), n:long=0){n}; T | where F(unknown=U)>0`,
		`let F=(A:(x:long), n:long=0){n}; T | where F(A=U,A=W)>0`,
		`let F=(A:(x:long), n:long=0){toscalar(A|count)+n}; T | where F(A=U,A=W)>0`,
	}
	for _, query := range queries {
		for name, result := range map[string]*ParseResult{
			"extract": ExtractConditions(query),
			"context": ExtractConditionsContext(context.Background(), query),
		} {
			if !containsString(result.Errors, "incomplete named-argument dataflow: a function call with tabular formals has malformed, duplicate, or unknown named arguments") {
				t.Errorf("%s did not mark invalid argument binding incomplete: errors=%q query=%s", name, result.Errors, query)
			}
			if slices.Contains(result.DataSources, "unknown") || slices.Contains(result.DataSources, "A") || slices.Contains(result.DataSources, "n") {
				t.Errorf("%s leaked a formal/label as a source: %q (errors %q)", name, result.DataSources, result.Errors)
			}
			if slices.Contains(result.DataSources, "U") || slices.Contains(result.DataSources, "W") {
				t.Errorf("%s leaked an actual from an invalid mapping: %q", name, result.DataSources)
			}
		}
	}
}

func TestScalarFunctionOutOfOrderNamedThenPositionalFailsAcrossAPIs(t *testing.T) {
	query := `let F=(A:(x:long), n:long=0){toscalar(A|count)+n}; T | where F(n=1,U)>0`
	want := "incomplete named-argument dataflow: a function call with tabular formals has malformed, duplicate, or unknown named arguments"
	for name, result := range map[string]*ParseResult{
		"extract":              ExtractConditions(query),
		"context":              ExtractConditionsContext(context.Background(), query),
		"declarations":         ExtractConditionsWithDeclarations(query),
		"declarations context": ExtractConditionsWithDeclarationsContext(context.Background(), query),
	} {
		if !containsString(result.Errors, want) || !reflect.DeepEqual(result.DataSources, []string{"T"}) {
			t.Errorf("%s did not fail closed: sources=%q errors=%q", name, result.DataSources, result.Errors)
		}
	}
	for name, result := range map[string]*SemanticQuery{
		"analyze":              AnalyzeQuery(query),
		"context":              AnalyzeQueryContext(context.Background(), query),
		"declarations":         AnalyzeQueryWithDeclarations(query),
		"declarations context": AnalyzeQueryWithDeclarationsContext(context.Background(), query),
	} {
		if !containsString(result.Errors, want) || !reflect.DeepEqual(result.DataSources, []string{"T"}) {
			t.Errorf("semantic %s did not fail closed: sources=%q errors=%q", name, result.DataSources, result.Errors)
		}
	}
}

func TestScalarFunctionTabularActualWithoutScalarSubquery(t *testing.T) {
	cases := []struct {
		name, query       string
		sources, patterns []string
	}{
		{"simple", `let G=(Tab:(v:long),n:long){n}; V | where a==G(U,1)`, []string{"V", "U"}, nil},
		{"nested alias and calls", `let G=(Tab:(v:long),n:long){n}; let Outer=(A:(v:long)){let Alias=A; G(Alias,1)}; V | where a==Outer(U) or a==Outer(W)`, []string{"V", "U", "W"}, nil},
		{"unused function", `let G=(Tab:(v:long),n:long){n}; V | where a==1`, []string{"V"}, nil},
		{"wildcard", `let G=(Tab:(v:long),n:long){n}; V | where a==G((union K*,Other),1)`, []string{"V", "Other"}, []string{"K*"}},
	}
	for _, tc := range cases {
		for name, result := range map[string]struct{ sources, patterns []string }{
			"extract": {ExtractConditions(tc.query).DataSources, ExtractConditions(tc.query).DataSourcePatterns},
			"analyze": {AnalyzeQuery(tc.query).DataSources, AnalyzeQuery(tc.query).DataSourcePatterns},
		} {
			if !reflect.DeepEqual(result.sources, tc.sources) || !reflect.DeepEqual(result.patterns, tc.patterns) {
				t.Errorf("%s %s sources=%q patterns=%q, want %q %q", tc.name, name, result.sources, result.patterns, tc.sources, tc.patterns)
			}
		}
	}
}

func TestScalarFunctionActualNotHiddenByUnrelatedLocalLet(t *testing.T) {
	queries := []string{
		`let F=(){let W=1; 0}; let G=(Tab:(v:long)){1}; V | where a==G(W)`,
		`let F=(){let W=1; 0}; let G=(Tab:(v:long)){toscalar(T|count)}; V | where a==G(W)`,
		`let G=(Tab:(v:long)){1}; let Outer=(){let Alias=W; let W=datatable(v:long)[1]; G(Alias)}; V | where a==Outer()`,
	}
	wants := [][]string{{"V", "W"}, {"T", "V", "W"}, {"V", "W"}}
	for i, query := range queries {
		for name, got := range map[string][]string{
			"extract": ExtractConditions(query).DataSources,
			"analyze": AnalyzeQuery(query).DataSources,
		} {
			if !reflect.DeepEqual(got, wants[i]) {
				t.Errorf("%s query %d sources=%q, want %q", name, i, got, wants[i])
			}
		}
	}
}
