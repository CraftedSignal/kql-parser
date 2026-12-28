package kql

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type rootSourceExpectationFixture struct {
	Cases []struct {
		ID         string      `json:"id"`
		Query      string      `json:"query"`
		RootSource *RootSource `json:"root_source"`
	} `json:"cases"`
}

func loadRootSourceExpectations(t *testing.T) rootSourceExpectationFixture {
	t.Helper()
	data, err := os.ReadFile("testdata/root_source_identity_expectations.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture rootSourceExpectationFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("root source expectation fixture is empty")
	}
	return fixture
}

func TestRootSourceIdentityPublicAPIs(t *testing.T) {
	fixture := loadRootSourceExpectations(t)
	extractors := []struct {
		name string
		call func(string) *ParseResult
	}{
		{"extract", ExtractConditions},
		{"extract-context", func(query string) *ParseResult { return ExtractConditionsContext(context.Background(), query) }},
		{"extract-declarations", ExtractConditionsWithDeclarations},
		{"extract-declarations-context", func(query string) *ParseResult {
			return ExtractConditionsWithDeclarationsContext(context.Background(), query)
		}},
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			for _, api := range extractors {
				t.Run(api.name, func(t *testing.T) {
					result := api.call(tc.Query)
					if !reflect.DeepEqual(result.RootSource, tc.RootSource) {
						t.Fatalf("RootSource = %#v, want %#v; errors=%v", result.RootSource, tc.RootSource, result.Errors)
					}
					if tc.RootSource == nil {
						return
					}
					if result.Dataflow == nil || !result.Dataflow.Complete {
						t.Fatalf("root identity published without complete dataflow: %#v", result.Dataflow)
					}
					matches := 0
					for _, scope := range result.Dataflow.Scopes {
						if scope.ID == result.RootSource.ScopeID {
							matches++
							if scope.Mode != "input" || scope.Pipeline != result.RootSource.Pipeline {
								t.Fatalf("root scope = %#v, want root pipeline input", scope)
							}
						}
					}
					if matches != 1 {
						t.Fatalf("root scope %q resolved %d times", result.RootSource.ScopeID, matches)
					}
					var restored ParseResult
					encoded, err := json.Marshal(result)
					if err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(encoded, &restored); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(restored.RootSource, tc.RootSource) {
						t.Fatalf("JSON RootSource = %#v, want %#v", restored.RootSource, tc.RootSource)
					}
				})
			}
			for name, analyze := range map[string]func(string) *SemanticQuery{
				"analyze":         AnalyzeQuery,
				"analyze-context": func(query string) *SemanticQuery { return AnalyzeQueryContext(context.Background(), query) },
			} {
				t.Run(name, func(t *testing.T) {
					semantic := analyze(tc.Query)
					if !reflect.DeepEqual(semantic.RootSource, tc.RootSource) {
						t.Fatalf("semantic RootSource = %#v, want %#v; errors=%v", semantic.RootSource, tc.RootSource, semantic.Errors)
					}
					var restored SemanticQuery
					encoded, err := json.Marshal(semantic)
					if err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(encoded, &restored); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(restored.RootSource, tc.RootSource) {
						t.Fatalf("semantic JSON RootSource = %#v, want %#v", restored.RootSource, tc.RootSource)
					}
				})
			}
		})
	}
}

func TestSemanticRootSourceOwnsIndependentCopy(t *testing.T) {
	parsed := ExtractConditions("DummyTable | where A == 1")
	if parsed.RootSource == nil {
		t.Fatal("missing parsed root source")
	}
	semantic := semanticFromExtraction(parsed, nil)
	if semantic == nil || semantic.RootSource == nil {
		t.Fatal("missing semantic root source")
	}
	parsed.RootSource.Name = "changed"
	if semantic.RootSource.Name != "DummyTable" {
		t.Fatalf("semantic root source changed with extraction result: %#v", semantic.RootSource)
	}
}
