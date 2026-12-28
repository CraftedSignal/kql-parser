package kql

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
)

type rootSourceValidationFixture struct {
	Positives []struct {
		ID         string      `json:"id"`
		Query      string      `json:"query"`
		RootSource *RootSource `json:"root_source"`
	} `json:"positives"`
	Unavailable []struct {
		ID    string `json:"id"`
		Query string `json:"query"`
	} `json:"unavailable"`
	Mutations []struct {
		ID    string `json:"id"`
		Field string `json:"field"`
		Value string `json:"value"`
		Start int    `json:"start"`
		End   int    `json:"end"`
		Query string `json:"query"`
		Want  string `json:"want"`
	} `json:"mutations"`
}

func loadRootSourceValidationFixture(t *testing.T) rootSourceValidationFixture {
	t.Helper()
	data, err := os.ReadFile("testdata/root_source_validation_expectations.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture rootSourceValidationFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Positives) != 5 || len(fixture.Unavailable) != 5 || len(fixture.Mutations) < 10 {
		t.Fatalf("unexpected independent fixture dimensions: positives=%d unavailable=%d mutations=%d", len(fixture.Positives), len(fixture.Unavailable), len(fixture.Mutations))
	}
	return fixture
}

type rootSourceValidationCall struct {
	name string
	call func(context.Context, string, *ParseResult) error
}

func rootSourceValidationCalls() []rootSourceValidationCall {
	return []rootSourceValidationCall{
		{"background", func(_ context.Context, query string, result *ParseResult) error {
			return ValidateRootSource(query, result)
		}},
		{"context", ValidateRootSourceContext},
	}
}

func TestValidateRootSourceIndependentLiteralExpectations(t *testing.T) {
	fixture := loadRootSourceValidationFixture(t)
	for _, tc := range fixture.Positives {
		t.Run(tc.ID, func(t *testing.T) {
			result := ExtractConditions(tc.Query)
			if !reflect.DeepEqual(result.RootSource, tc.RootSource) {
				t.Fatalf("fixture source identity = %#v, want %#v", result.RootSource, tc.RootSource)
			}
			for _, api := range rootSourceValidationCalls() {
				t.Run(api.name, func(t *testing.T) {
					before, err := json.Marshal(result)
					if err != nil {
						t.Fatal(err)
					}
					if err := api.call(context.Background(), tc.Query, result); err != nil {
						t.Fatalf("validation: %v", err)
					}
					after, err := json.Marshal(result)
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(before, after) {
						t.Fatal("validation mutated supplied result")
					}
				})
			}
		})
	}
	for _, tc := range fixture.Unavailable {
		t.Run("unavailable/"+tc.ID, func(t *testing.T) {
			result := ExtractConditions(tc.Query)
			if result.RootSource != nil {
				t.Fatalf("unexpected native root source: %#v", result.RootSource)
			}
			for _, api := range rootSourceValidationCalls() {
				if err := api.call(context.Background(), tc.Query, result); !errors.Is(err, ErrRootSourceUnavailable) {
					t.Fatalf("%s: got %v, want ErrRootSourceUnavailable", api.name, err)
				}
			}
		})
	}
}

func TestValidateRootSourceRejectsIndependentMutations(t *testing.T) {
	fixture := loadRootSourceValidationFixture(t)
	for _, tc := range fixture.Mutations {
		t.Run(tc.ID, func(t *testing.T) {
			query := tc.Query
			if query == "" {
				query = "DummyTable | where EventID == 4625"
			}
			sourceQuery := query
			if tc.Field == "query" {
				sourceQuery = "DummyTable | where EventID == 4625"
			}
			result := ExtractConditions(sourceQuery)
			switch tc.Field {
			case "name":
				result.RootSource.Name = tc.Value
			case "span-start":
				result.RootSource.SourceSpan.StartByte = tc.Start
			case "span-end":
				result.RootSource.SourceSpan.EndByte = tc.End
			case "span-both":
				result.RootSource.SourceSpan = AuthoredSourceSpan{StartByte: tc.Start, EndByte: tc.End}
			case "pipeline":
				result.RootSource.Pipeline++
			case "scope-id":
				result.RootSource.ScopeID = "s99"
			case "query":
				query = "OtherTable | where EventID == 4625"
			case "graph-source":
				result.Dataflow.Scopes[0].Source = "OtherTable"
			case "graph-kind":
				result.Dataflow.Scopes[0].SourceKind = "lexical"
			case "graph-duplicate-root":
				result.Dataflow.Scopes = append(result.Dataflow.Scopes, FieldScope{ID: "s-duplicate", Pipeline: 0, Mode: "input"})
			case "graph-first-edge":
				result.Dataflow.Stages[0].Inputs[0].ScopeID = "s99"
			case "graph-reference":
				result.Dataflow.OutputScopeID = "missing"
			default:
				t.Fatalf("unknown mutation field %q", tc.Field)
			}
			for _, api := range rootSourceValidationCalls() {
				err := api.call(context.Background(), query, result)
				switch tc.Want {
				case "invalid-root-source":
					if !errors.Is(err, ErrInvalidRootSource) {
						t.Fatalf("%s: got %v, want ErrInvalidRootSource", api.name, err)
					}
				case "invalid-dataflow":
					if !errors.Is(err, ErrInvalidDataflow) {
						t.Fatalf("%s: got %v, want ErrInvalidDataflow", api.name, err)
					}
				default:
					t.Fatalf("unknown expected category %q", tc.Want)
				}
			}
		})
	}
}

func TestValidateRootSourceErrorOwnership(t *testing.T) {
	query := "DummyTable | where EventID == 4625"
	if err := ValidateRootSource(query, nil); !errors.Is(err, ErrInvalidDataflow) {
		t.Fatalf("nil result: got %v, want ErrInvalidDataflow", err)
	}
	result := ExtractConditions(query)
	result.RootSource = nil
	if err := ValidateRootSource(query, result); !errors.Is(err, ErrRootSourceUnavailable) {
		t.Fatalf("missing supplied fact: got %v", err)
	}
	result = ExtractConditions(query)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ValidateRootSourceContext(ctx, query, result); !errors.Is(err, context.Canceled) || errors.Is(err, ErrInvalidRootSource) {
		t.Fatalf("canceled context category: %v", err)
	}
}
