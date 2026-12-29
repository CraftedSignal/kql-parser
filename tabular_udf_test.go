package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestUsedTabularUDFHasInvocationOwnershipOrExplicitDiagnostic(t *testing.T) {
	queries := map[string]string{
		"alias unicode body":             `let F=(){let x="🙂"; Hidden}; F() | as A | join (A) on K`,
		"body final terminator":          `let F=(){Hidden | where X==1;}; F()`,
		"body local let":                 `let F=(){let x=1; Hidden | where X==x}; F()`,
		"body compact name":              `let F=(){Hidden}; F()`,
		"body spaced name":               `let F=(){ Hidden }; F()`,
		"bare root":                      `let F = () { T | where X == 1 }; F`,
		"empty call":                     `let F = () { T | where X == 1 }; F()`,
		"union bare":                     `let F = () { T | where X == 1 }; union F, Events`,
		"union call":                     `let F = () { T | where X == 1 }; union (F()), Events`,
		"parameter call":                 `let F = (threshold:long) { T | where X >= threshold }; F(1)`,
		"alias bare":                     `let F = () { Hidden | where X == 1 }; let A = F; A`,
		"alias parenthesized":            `let F = () { Hidden | where X == 1 }; let A = (F); A`,
		"alias pipeline":                 `let F = () { Hidden | where X == 1 }; let A = (F | where Y == 2); A`,
		"alias call":                     `let F = () { Hidden | where X == 1 }; let A = F(); A`,
		"alias union":                    `let F = () { Hidden | where X == 1 }; let A = union F, Events; A`,
		"alias union parenthesized":      `let F = () { Hidden | where X == 1 }; let A = union (F), Events; A`,
		"alias union nested parentheses": `let F = () { Hidden | where X == 1 }; let A = union (((F))), Events; A`,
		"alias join source":              `let F = () { Hidden | where X == 1 }; let A = Events | join (F) on K; A`,
		"alias join with options":        `let F = () { Hidden | where X == 1 }; let A = Events | join kind=inner (F) on K; A`,
		"alias lookup source":            `let F = () { Hidden | where X == 1 }; let A = Events | lookup F on K; A`,
		"alias lookup with options":      `let F = () { Hidden | where X == 1 }; let A = Events | lookup kind=leftouter F on K; A`,
		"direct in source":               `let F = () { Hidden | project Id }; Events | where Id in (F)`,
		"direct in nested source":        `let F = () { Hidden | project Id }; Events | where Id in ((F))`,
		"direct in casefold source":      `let F = () { Hidden | project Id }; Events | where Id in~ (F)`,
		"alias in source":                `let F = () { Hidden | project Id }; let A = Events | where Id in (F); A`,
		"alias materialize bare":         `let F = () { Hidden | where X == 1 }; let A = materialize(F); A`,
		"alias materialize call":         `let F = () { Hidden | where X == 1 }; let A = materialize(F()); A`,
		"alias materialize nested bare":  `let F = () { Hidden | where X == 1 }; let A = materialize(((F))); A`,
		"alias materialize nested call":  `let F = () { Hidden | where X == 1 }; let A = materialize(((F()))); A`,
		"direct materialize bare":        `let F = () { Hidden | where X == 1 }; materialize(F)`,
		"direct materialize call":        `let F = () { Hidden | where X == 1 }; materialize(F())`,
		"quoted name":                    `let ['My-F'] = () { Hidden | where X == 1 }; ['My-F']`,
		"final union body":               `let F=(){union Hidden,Other}; F()`,
		"final union local body":         `let F=(){let x=1; union Hidden,Other | where X==x}; F()`,
		"final union view body":          `let F=view(){union Hidden,Other}; F`,
		"quoted final union body":        `let ['My-F']=(){union Hidden,Other}; ['My-F']`,
		"quoted unicode local body":      `let ['F-🙂']=(){let ['local-🙂']=1; Hidden | where X==['local-🙂']}; ['F-🙂']`,
		"quoted definition bare use":     `let ['F']=(){Hidden | where X==1}; F`,
		"bare definition quoted use":     `let F=(){Hidden | where X==1}; ["F"]`,
		"alias quoted spelling":          `let ['F']=(){Hidden | where X==1}; let A=["F"]; A`,
		"quoted spelling equivalent":     `let ['F']=(){Hidden | where X==1}; ["F"]`,
		"quoted local body":              `let ['F']=(){let ['x']=1; Hidden | where X==['x']}; ['F']`,
		"quoted local view":              `let ['F']=view(){let ['x']=1; Hidden | where X==['x']}; ['F']`,
		"view local statements":          `let F=view(){let x=1; Hidden | where X==x}; F`,
		"view local union":               `let F=view(){let t=union Hidden,Other; t}; F`,
		"function local union":           `let F=(){let t=union Hidden,Other; t}; F()`,
		"view compact body":              `let F=view(){Hidden}; F`,
		"view function":                  `let F = view () { Hidden | where X == 1 }; F`,
		"view print body":                `let F = view () { print X=1 }; F`,
		"comment before parameters":      `let F = /* pre */ () { Hidden | where X == 1 }; F`,
	}
	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			parsed := ExtractConditions(query)
			parsedContext := ExtractConditionsContext(context.Background(), query)
			semantic := AnalyzeQuery(query)
			semanticContext := AnalyzeQueryContext(context.Background(), query)
			if parsed.BindingGraph != nil {
				graph := parsed.BindingGraph
				if len(graph.Invocations) == 0 && !strings.HasPrefix(name, "direct in ") {
					t.Fatal("missing tabular invocation ownership")
				}
				declarations := map[string]BindingDeclaration{}
				for _, declaration := range graph.Declarations {
					declarations[declaration.ID] = declaration
				}
				for _, inv := range graph.Invocations {
					declaration, ok := declarations[inv.DeclarationID]
					if !ok || declaration.Kind != inv.Kind || inv.SourceSpan.StartByte >= inv.SourceSpan.EndByte {
						t.Fatalf("broken declaration/occurrence ownership: %+v", inv)
					}
					if inv.Complete && (inv.Body == nil || inv.Body.Dataflow == nil || !inv.Body.Dataflow.Complete) {
						t.Fatalf("complete invocation lacks complete owned body: %+v", inv)
					}
				}
				if !graph.Complete && parsed.Dataflow != nil && parsed.Dataflow.Complete {
					t.Fatal("incomplete child was imported as complete")
				}
				for _, condition := range parsed.Conditions {
					if condition.Field == "X" || condition.Field == "Y" {
						t.Fatalf("body predicate leaked into root candidates: %+v", condition)
					}
				}
			}
			for api, got := range map[string]struct {
				errors  []string
				flow    *QueryDataflow
				sources []string
				graph   bool
			}{
				"extract":         {parsed.Errors, parsed.Dataflow, parsed.DataSources, parsed.BindingGraph != nil && len(parsed.BindingGraph.Invocations) > 0},
				"extract context": {parsedContext.Errors, parsedContext.Dataflow, parsedContext.DataSources, parsedContext.BindingGraph != nil && len(parsedContext.BindingGraph.Invocations) > 0},
				"analyze":         {semantic.Errors, semantic.Dataflow, semantic.DataSources, semantic.BindingGraph != nil && len(semantic.BindingGraph.Invocations) > 0},
				"analyze context": {semanticContext.Errors, semanticContext.Dataflow, semanticContext.DataSources, semanticContext.BindingGraph != nil && len(semanticContext.BindingGraph.Invocations) > 0},
			} {
				unownedRoot := strings.HasPrefix(name, "direct in ")
				if unownedRoot {
					if got.graph || got.flow != nil || !strings.Contains(strings.Join(got.errors, " "), "unsupported tabular user-defined function") {
						t.Errorf("%s unrepresented source must retain explicit ownership diagnostic: errors=%v flow=%+v", api, got.errors, got.flow)
					}
				} else {
					if !got.graph {
						t.Errorf("%s missing invocation graph: %v", api, got.errors)
					}
					for _, message := range got.errors {
						if strings.Contains(message, "parser panic") || strings.Contains(message, "limit exceeded") {
							t.Errorf("%s extraction failure: %s", api, message)
						}
					}
				}

				if containsKQLTestString(got.sources, "F") {
					t.Errorf("%s treated the function name as a physical source: %q", api, got.sources)
				}
				if strings.HasPrefix(name, "alias") && containsKQLTestString(got.sources, "A") {
					t.Errorf("%s treated the reachable alias as a physical source: %q", api, got.sources)
				}
				if name == "quoted name" && containsKQLTestString(got.sources, "['My-F']") {
					t.Errorf("%s treated the quoted function name as a physical source: %q", api, got.sources)
				}
			}
		})
	}
}

func TestTabularUDFResolutionHonorsCaseAndShadowing(t *testing.T) {
	for name, query := range map[string]string{
		"case-sensitive quoted identifier":      `let ['F']=(){Hidden | where X==1}; f`,
		"quoted scalar shadow":                  `let F=(){Hidden | where X==1}; let ["F"]=(n:long){n+1}; Events | where Count==F(1)`,
		"bare scalar shadow":                    `let ['F']=(){Hidden | where X==1}; let F=(n:long){n+1}; Events | where Count==F(1)`,
		"case-sensitive different identifier":   `let F = () { HiddenTable | where Hidden == 1 }; f`,
		"later scalar binding shadows function": `let F = () { HiddenTable | where Hidden == 1 }; let F = (n:long) { n + 1 }; Events | where Count == F(1)`,
	} {
		t.Run(name, func(t *testing.T) {
			for api, errors := range map[string][]string{
				"extract": ExtractConditions(query).Errors,
				"analyze": AnalyzeQuery(query).Errors,
			} {
				if len(errors) != 0 {
					t.Errorf("%s errors = %q", api, errors)
				}
			}
		})
	}
}

func TestUnusedTabularUDFBodyDoesNotLeakIntoQueryResults(t *testing.T) {
	for label, query := range map[string]string{
		"unicode prefix":            `let text="é"; let F=(){let x=1; HiddenTable | where Hidden==x}; Events | where Visible==2`,
		"multiline local table":     "let F=(){\nlet t=HiddenTable | where Hidden==1;\nt\n}; Events | where Visible==2",
		"local scalar body":         `let F=(){let t=HiddenTable | where Hidden==1; 42}; Events | where Visible==2`,
		"local tabular body":        `let F=(){let x=1; HiddenTable | where Hidden==x}; Events | where Visible==2`,
		"terminated body":           `let F=(){HiddenTable | where Hidden==1;}; Events | where Visible==2`,
		"compact body":              `let F=(){HiddenTable}; Events | where Visible==2`,
		"lambda":                    `let F = () { HiddenTable | where Hidden == 1 }; Events | where Visible == 2`,
		"final union body":          `let F=(){union HiddenTable,Other}; Events | where Visible==2`,
		"final union local body":    `let F=(){let x=1; union HiddenTable,Other | where Hidden==x}; Events | where Visible==2`,
		"final union view body":     `let F=view(){union HiddenTable,Other}; Events | where Visible==2`,
		"quoted local body":         `let ['F']=(){let ['local']=HiddenTable | where Hidden==1; ['local']}; Events | where Visible==2`,
		"quoted local view":         `let ['F']=view(){let ['local']=HiddenTable | where Hidden==1; ['local']}; Events | where Visible==2`,
		"view local statements":     `let F=view(){let x=1; HiddenTable | where Hidden==x}; Events | where Visible==2`,
		"view local union":          `let F=view(){let t=union HiddenTable,Other; t}; Events | where Visible==2`,
		"function local union":      `let F=(){let t=union HiddenTable,Other; t}; Events | where Visible==2`,
		"view":                      `let F = view () { HiddenTable | where Hidden == 1 }; Events | where Visible == 2`,
		"unused materialized alias": `let F = () { HiddenTable | where Hidden == 1 }; let A = materialize(F); Events | where Visible == 2`,
	} {
		t.Run(label, func(t *testing.T) {
			parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
			if len(parsed.Errors) != 0 || parsed.Dataflow == nil || !parsed.Dataflow.Complete {
				t.Fatalf("extract result should describe only the selected query: %+v", parsed)
			}
			if len(semantic.Errors) != 0 || semantic.Dataflow == nil || !semantic.Dataflow.Complete {
				t.Fatalf("semantic result should describe only the selected query: %+v", semantic)
			}
			for api, got := range map[string]struct {
				conditions []Condition
				sources    []string
				pipelines  []Pipeline
			}{
				"extract": {parsed.Conditions, parsed.DataSources, parsed.Pipelines},
				"analyze": {semantic.Conditions, semantic.DataSources, semantic.Pipelines},
			} {
				for _, condition := range got.conditions {
					if condition.Field == "Hidden" {
						t.Errorf("%s leaked unused function predicate: %+v", api, condition)
					}
				}
				if !reflect.DeepEqual(got.sources, []string{"Events"}) {
					t.Errorf("%s data sources = %q, want only Events", api, got.sources)
				}
				if len(got.pipelines) != 1 || got.pipelines[0].Source != "Events" {
					t.Errorf("%s pipelines = %+v, want only Events", api, got.pipelines)
				}
			}
		})
	}
}

func TestUnusedDirectScalarFunctionBodyAndOrdinaryScalarLetOwnership(t *testing.T) {
	cases := []struct {
		name  string
		query string
	}{
		{"unused zero-argument scalar function", `let Unused=(){toscalar(Hidden | count)>0}; Root | where X==1`},
		{"ordinary parenthesized scalar let", `let A=(1+2); Root | where X==3`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			type resultShape struct {
				Errors      []string
				Dataflow    *QueryDataflow
				DataSources []string
				Conditions  []Condition
				Pipelines   []Pipeline
			}
			extracted := ExtractConditions(tc.query)
			semantic := AnalyzeQuery(tc.query)
			for api, result := range map[string]resultShape{
				"extract": {extracted.Errors, extracted.Dataflow, extracted.DataSources, extracted.Conditions, extracted.Pipelines},
				"analyze": {semantic.Errors, semantic.Dataflow, semantic.DataSources, semantic.Conditions, semantic.Pipelines},
			} {
				if len(result.Errors) != 0 || result.Dataflow == nil || !result.Dataflow.Complete {
					t.Errorf("%s incomplete selected-root result: errors=%q flow=%+v", api, result.Errors, result.Dataflow)
				}
				if !reflect.DeepEqual(result.DataSources, []string{"Root"}) {
					t.Errorf("%s data sources = %q, want only Root", api, result.DataSources)
				}
				if len(result.Conditions) != 1 || result.Conditions[0].Field != "X" {
					t.Errorf("%s conditions = %+v, want only root field X", api, result.Conditions)
				}
				if len(result.Pipelines) != 1 || result.Pipelines[0].Source != "Root" {
					t.Errorf("%s pipelines = %+v, want only Root", api, result.Pipelines)
				}
			}
		})
	}
}

func TestScalarUDFCallsAreNotTabularSourceDiagnostics(t *testing.T) {
	query := `let Add = (n:long) { n + 1 }; Events | where Count == Add(1)`
	for api, errors := range map[string][]string{
		"extract": ExtractConditions(query).Errors,
		"analyze": AnalyzeQuery(query).Errors,
	} {
		if len(errors) != 0 {
			t.Errorf("%s errors = %q, scalar UDF call should remain supported", api, errors)
		}
	}
	if got := ExtractConditionsContext(context.Background(), query); len(got.Errors) != 0 {
		t.Errorf("context extraction errors = %q", got.Errors)
	}
	if got := AnalyzeQueryContext(context.Background(), query); len(got.Errors) != 0 {
		t.Errorf("context analysis errors = %q", got.Errors)
	}
}

func TestCompactFunctionBodyUsesFormalParameterShape(t *testing.T) {
	for _, query := range []string{
		`let G=(q:long){q}; Events | extend X=G(1)`,
		`let G=(q:long){q}; let U=G(1); Events | extend X=toscalar(U)`,
		`let G=(q:long){ q }; let U=G(1); Events | extend X=toscalar(U)`,
		`let G=(x:string,q:long){q}; let U=G('a',1); Events | extend X=toscalar(U)`,
	} {
		t.Run(query, func(t *testing.T) {
			for api, errors := range map[string][]string{
				"extract": ExtractConditions(query).Errors,
				"analyze": AnalyzeQuery(query).Errors,
			} {
				if len(errors) != 0 {
					t.Errorf("%s scalar parameter return was classified as tabular: %q", api, errors)
				}
			}
		})
	}
	for _, query := range []string{
		`let G=(q:(v:long)){q}; G(datatable(v:long)[1])`,
		`let G=(q:long){Q}; G(1)`,
		`let G=(q:long){ Q }; G(1)`,
	} {
		got := ExtractConditions(query)
		if len(got.Errors) > 0 || got.BindingGraph == nil || len(got.BindingGraph.Invocations) != 1 || got.BindingGraph.Invocations[0].Body == nil {
			t.Errorf("%q: tabular return lost invocation ownership: %+v", query, got)
		}
	}
}

func TestFunctionBodyMaskKeepsUnicodeAliasCoordinates(t *testing.T) {
	for _, value := range []string{"abc", "é", "🙂"} {
		for _, body := range []string{`Hidden`, `union Hidden,Other`} {
			q := `let F=(){let x="` + value + `"; ` + body + `}; Events | as A | join (A) on K`
			t.Run(value+"/"+body, func(t *testing.T) {
				parsed, semantic := ExtractConditions(q), AnalyzeQuery(q)
				for api, sources := range map[string][]string{"extract": parsed.DataSources, "analyze": semantic.DataSources} {
					if !reflect.DeepEqual(sources, []string{"Events"}) {
						t.Errorf("%s sources=%v", api, sources)
					}
				}
				if len(parsed.Errors) > 0 || len(semantic.Errors) > 0 {
					t.Fatalf("unexpected errors: %v %v", parsed.Errors, semantic.Errors)
				}
			})
		}
	}
}

// The pinned SDK reports KS201 for duplicate F declarations in both queries
// (with a declared Hidden table). These exercise conservative parser diagnostics
// and lexical ownership, not accepted Kusto queries.
func TestTabularUDFAliasKeepsDeclarationScope(t *testing.T) {
	for name, query := range map[string]string{
		"later scalar shadow":                    `let F=(){Hidden|where X==1}; let A=F; let F=(n:long){n+1}; A`,
		"reused name is not a declaration cycle": `let F=(){Hidden|where X==1}; let A=F; let F=A; F`,
	} {
		t.Run(name, func(t *testing.T) {
			parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
			for api, result := range map[string]struct {
				errors []string
				flow   *QueryDataflow
			}{
				"extract": {parsed.Errors, parsed.Dataflow},
				"analyze": {semantic.Errors, semantic.Dataflow},
			} {
				found := false
				for _, diagnostic := range result.errors {
					if strings.HasPrefix(diagnostic, "ambiguous duplicate declaration ownership:") {
						found = true
					}
				}
				if !found {
					t.Errorf("%s diagnostics = %q, want conservative duplicate-ownership diagnostic", api, result.errors)
				}
				if result.flow != nil {
					t.Errorf("%s returned dataflow for unsupported captured F: %+v", api, result.flow)
				}
			}
		})
	}
}
