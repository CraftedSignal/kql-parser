package kql

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Microsoft 12.4.1 binds this query without diagnostics. Identical stage text
// cannot identify a partition: the union leg and root have different inputs.
func TestPartitionScopeUsesAuthoredOccurrence(t *testing.T) {
	const stage = `partition hint.strategy=native by K (where X==1)`
	query := `T | union (U | ` + stage + `) | ` + stage
	for _, api := range mvApplyScopeAPIs(query) {
		encoded, err := json.Marshal(api.result)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Errors   []string
			Dataflow *QueryDataflow
			Scopes   []PartitionPredicateScope `json:"partition_predicate_scopes"`
		}
		if err := json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) != 0 || view.Dataflow == nil || len(view.Scopes) != 1 {
			t.Fatalf("%s: %s", api.name, encoded)
		}
		owner := view.Dataflow.Stages[2]
		scope := view.Scopes[0]
		if owner.Pipeline != 0 || scope.StageID != owner.ID || query[scope.SourceSpan.StartByte:scope.SourceSpan.EndByte] != owner.Source {
			t.Fatalf("%s outer span attached to wrong stage: scope=%+v owner=%+v", api.name, scope, owner)
		}
	}
}

func TestPartitionScopeReferenceOwnership(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_partition_ownership.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name, Query    string
			Scopes         int
			RootPartitions int `json:"root_partitions"`
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var baseline *QueryDataflow
			for _, api := range mvApplyScopeAPIs(tc.Query) {
				encoded, err := json.Marshal(api.result)
				if err != nil {
					t.Fatal(err)
				}
				var view struct {
					Errors               []string
					Conditions           []Condition
					ExpressionIncomplete bool `json:"expression_incomplete"`
					Dataflow             *QueryDataflow
					Scopes               []PartitionPredicateScope `json:"partition_predicate_scopes"`
				}
				if err := json.Unmarshal(encoded, &view); err != nil {
					t.Fatal(err)
				}
				if len(view.Errors) != 0 || view.Dataflow == nil || view.Dataflow.Complete || len(view.Conditions) != 0 || !view.ExpressionIncomplete || len(view.Scopes) != tc.Scopes {
					t.Fatalf("%s scope/root contract: %s", api.name, encoded)
				}
				if baseline == nil {
					baseline = view.Dataflow
				} else if !reflect.DeepEqual(baseline, view.Dataflow) {
					t.Fatalf("%s changed graph", api.name)
				}
				var owners []DataflowStage
				for _, stage := range view.Dataflow.Stages {
					if stage.Pipeline == 0 && stage.Command == "partition" {
						owners = append(owners, stage)
					}
				}
				if len(owners) != tc.RootPartitions {
					t.Fatalf("unexpected root owner inventory: %+v", owners)
				}
				previousEnd := 0
				for i, scope := range view.Scopes {
					if scope.StageID != owners[i].ID || scope.SourceSpan.StartByte < previousEnd || scope.SourceSpan.EndByte > len(tc.Query) || tc.Query[scope.SourceSpan.StartByte:scope.SourceSpan.EndByte] != owners[i].Source || !strings.Contains(tc.Query[scope.BodySpan.StartByte:scope.BodySpan.EndByte], "where X==1") {
						t.Fatalf("%s scope %d lost authored owner/span: %+v owner=%+v", api.name, i, scope, owners[i])
					}
					previousEnd = scope.SourceSpan.EndByte
					if scope.ExpressionIncomplete || len(scope.Conditions) != 1 || len(scope.Pipelines) != 1 || scope.Pipelines[0].Source != "" {
						t.Fatalf("%s local scope changed: %+v", api.name, scope)
					}
					c := scope.Conditions[0]
					if c.Field != "X" || c.Operator != "==" || c.Value != "1" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.StageID != "" || c.InputScopeID != "" || c.FieldBinding != nil || c.RHS.FieldBinding != nil {
						t.Fatalf("%s local predicate/provenance: %+v", api.name, c)
					}
				}
			}
			parsed, semantic := ExtractConditions(tc.Query), AnalyzeQuery(tc.Query)
			for i, scope := range parsed.PartitionPredicateScopes {
				if scope.Expression == nil || scope.Expression.Operator != BooleanCondition || scope.Expression.ConditionIndex != 0 || semantic.PartitionPredicateScopes[i].Expression == nil || semantic.PartitionPredicateScopes[i].Expression.Condition == nil || semantic.PartitionPredicateScopes[i].Expression.Condition.RHS.Value != "1" {
					t.Fatal("local Boolean leaf changed")
				}
			}
		})
	}
}

func TestPartitionScopeOccurrenceBoundaries(t *testing.T) {
	for _, query := range []string{`T | union (U | partition by K (where X==1))`, `T | partition by K (mv-apply x=Arr on (where x>1))`} {
		for _, api := range mvApplyScopeAPIs(query) {
			encoded, err := json.Marshal(api.result)
			if err != nil {
				t.Fatal(err)
			}
			var view struct {
				Scopes []PartitionPredicateScope `json:"partition_predicate_scopes"`
			}
			if err := json.Unmarshal(encoded, &view); err != nil {
				t.Fatal(err)
			}
			if len(view.Scopes) != 0 {
				t.Fatalf("%s widened direct-root/supported-body scope: %s", api.name, encoded)
			}
		}
	}
	query := `T | partition by K (where X==1) | partition by K (where X==1)`
	parsed := ExtractConditions(query)
	if len(parsed.PartitionPredicateScopes) != 2 {
		t.Fatal(parsed.Errors)
	}
	parsed.PartitionPredicateScopes[0].Conditions[0].RHS.Value = "changed"
	if parsed.PartitionPredicateScopes[1].Conditions[0].RHS.Value != "1" {
		t.Fatal("distinct occurrences share mutable predicate data")
	}
}

func TestPartitionTriviaOwnershipDoesNotConsumeTokens(t *testing.T) {
	for _, suffix := range []string{` unexpected`, ` /* closed */ unexpected`, ` 'not trivia'`, ` // comment` + "\n unexpected"} {
		query := `T | partition by K (where X==1)` + suffix
		for _, api := range mvApplyScopeAPIs(query) {
			encoded, err := json.Marshal(api.result)
			if err != nil {
				t.Fatal(err)
			}
			var view struct {
				Scopes []PartitionPredicateScope `json:"partition_predicate_scopes"`
			}
			if err := json.Unmarshal(encoded, &view); err != nil {
				t.Fatal(err)
			}
			if len(view.Scopes) != 0 {
				t.Fatalf("%s certified nontrivia suffix: %s", api.name, encoded)
			}
		}
	}
	for _, query := range []string{`T | extend Message="| partition by K (where Bad==9)"`, "T | // | partition by K (where Bad==9) )\n where X==1"} {
		parsed := ExtractConditions(query)
		if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 0 || len(parsed.Aggregations) != 0 {
			t.Fatalf("fake partition was rewritten: %+v", parsed)
		}
		for _, stage := range parsed.Dataflow.Stages {
			if stage.Command == "partition" {
				t.Fatal("fabricated partition stage")
			}
		}
	}
}

func TestPartitionTriviaBoundaryScanner(t *testing.T) {
	for _, text := range []string{" \t\r\n", " // ) | partition fake\n ", ` /* ) | partition fake */ `} {
		if got := partitionScopeTriviaEnd(text, 0, len(text), nil); got != len(text) {
			t.Fatalf("valid trivia ended at %d: %q", got, text)
		}
	}
	for _, text := range []string{`/*`, ` /* unclosed`, ` "quoted"`, ` /* closed */ actual`} {
		if partitionScopeTriviaEnd(text, 0, len(text), nil) == len(text) {
			t.Fatalf("nontrivia accepted: %q", text)
		}
	}
}
