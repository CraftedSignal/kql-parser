package kql

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

//go:embed testdata/native_relative_field_binding_expectations.json
var nativeRelativeFieldBindingExpectations embed.FS

type nativeRelativeFieldBindingCase struct {
	ID                  string   `json:"id"`
	Query               string   `json:"query"`
	RelativeLeaves      int      `json:"relative_leaves"`
	Kind                string   `json:"kind"`
	Field               string   `json:"field"`
	ScopeMode           string   `json:"scope_mode"`
	TerminalScopeMode   string   `json:"terminal_scope_mode"`
	ScopeModes          []string `json:"scope_modes"`
	OwnerEffect         string   `json:"owner_effect"`
	OwnerCommand        string   `json:"owner_command"`
	OwnerField          string   `json:"owner_field"`
	OwnerBindingKind    string   `json:"owner_binding_kind"`
	OwnerExpression     string   `json:"owner_expression"`
	LegacyDuration      string   `json:"legacy_duration"`
	RootOperator        string   `json:"root_operator"`
	DistinctStageOwners bool     `json:"distinct_stage_owners"`
	Complete            bool     `json:"complete"`
	Errors              int      `json:"errors"`
}

type nativeRelativeFieldBindingFixture struct {
	Cases []nativeRelativeFieldBindingCase `json:"cases"`
}

func readNativeRelativeFieldBindingFixture(t *testing.T) nativeRelativeFieldBindingFixture {
	t.Helper()
	data, err := nativeRelativeFieldBindingExpectations.ReadFile("testdata/native_relative_field_binding_expectations.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture nativeRelativeFieldBindingFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestNativeRelativeFieldBindingPublicOracle(t *testing.T) {
	for _, tc := range readNativeRelativeFieldBindingFixture(t).Cases {
		t.Run(tc.ID, func(t *testing.T) {
			result := ExtractConditions(tc.Query)
			if result.Dataflow == nil {
				t.Fatal("public result has no dataflow graph")
			}
			if got := result.Dataflow.Complete; got != tc.Complete {
				t.Errorf("dataflow completeness = %t, want %t", got, tc.Complete)
			}
			if len(result.Errors) != tc.Errors {
				t.Errorf("legacy diagnostics count = %d, want %d: %v", len(result.Errors), tc.Errors, result.Errors)
			}
			leaves := nativeRelativeFieldBindingScalars(result)
			if len(leaves) != tc.RelativeLeaves {
				t.Fatalf("relative-time scalar leaves = %d, want %d", len(leaves), tc.RelativeLeaves)
			}
			var durations []string
			stageOwners := map[string]bool{}
			for leafIndex, scalar := range leaves {
				fact := scalar.RelativeTime
				durations = append(durations, fact.Duration.Source)
				stageOwners[scalar.StageID] = true
				if fact.Field != tc.Field {
					t.Errorf("authored relative-time field = %q, want %q", fact.Field, tc.Field)
				}

				// Independently establish expected scope and binding from authored
				// fixture roles plus the already-public graph before reading the new fact.
				scope, ok := nativeRelativeScope(result.Dataflow, scalar.InputScopeID)
				if !ok {
					t.Fatalf("scalar read scope %q is absent from public graph", scalar.InputScopeID)
				}
				wantScopeMode := tc.ScopeMode
				if leafIndex < len(tc.ScopeModes) {
					wantScopeMode = tc.ScopeModes[leafIndex]
				}
				if scope.Mode != wantScopeMode {
					t.Errorf("scalar read scope mode = %q, want %q", scope.Mode, wantScopeMode)
				}
				terminal, chain, chainOK := nativeRelativeScopeTerminal(result.Dataflow, scalar.InputScopeID)
				if !chainOK {
					t.Fatalf("scalar read scope %q has invalid/cyclic ancestry", scalar.InputScopeID)
				}
				if terminal.Mode != tc.TerminalScopeMode {
					t.Errorf("scalar read scope terminal mode = %q, want %q", terminal.Mode, tc.TerminalScopeMode)
				}
				var expectedBinding FieldBinding
				hasExpectedBinding := tc.OwnerBindingKind != ""
				if hasExpectedBinding {
					matches := 0
					for _, binding := range result.Dataflow.Bindings {
						if binding.Kind != tc.OwnerBindingKind || binding.Field != tc.OwnerField || binding.Expression != tc.OwnerExpression {
							continue
						}
						stage, found := nativeRelativeStage(result.Dataflow, binding.StageID)
						if !found || stage.Effect != tc.OwnerEffect || stage.Command != tc.OwnerCommand || stage.OutputScopeID != scalar.InputScopeID {
							continue
						}
						expectedBinding = binding
						matches++
					}
					if matches != 1 {
						t.Fatalf("authored graph roles resolve to %d expected bindings, want one", matches)
					}
				} else {
					for _, candidateScope := range chain {
						for _, bindingID := range candidateScope.BindingIDs {
							binding, found := nativeRelativeBinding(result.Dataflow, bindingID)
							if found && binding.Field == tc.Field {
								t.Errorf("public graph exposes unexpected binding %q for unbound %s case", bindingID, tc.Kind)
							}
						}
					}
				}

				ref := nativeRelativeTimeFieldBinding(t, fact)
				if ref == nil {
					continue
				}
				if ref.Kind != tc.Kind {
					t.Errorf("field reference kind = %q, want %q", ref.Kind, tc.Kind)
				}
				if ref.ScopeID != scalar.InputScopeID {
					t.Errorf("field reference scope %q != scalar read scope %q", ref.ScopeID, scalar.InputScopeID)
				}
				if ref.BindingQueryPath != "" {
					t.Errorf("local fixture reference unexpectedly has foreign query path %q", ref.BindingQueryPath)
				}
				if hasExpectedBinding {
					if ref.BindingID != expectedBinding.ID {
						t.Errorf("field reference binding %q, want independently resolved owner %q", ref.BindingID, expectedBinding.ID)
					}
				} else if ref.BindingID != "" {
					t.Errorf("unbound %s reference has binding ID %q", tc.Kind, ref.BindingID)
				}

				encoded, err := json.Marshal(fact)
				if err != nil {
					t.Fatal(err)
				}
				var publicFact map[string]json.RawMessage
				if err := json.Unmarshal(encoded, &publicFact); err != nil {
					t.Fatal(err)
				}
				var publicRef map[string]any
				if raw, found := publicFact["field_binding"]; !found {
					t.Error("public JSON omitted field_binding")
				} else if err := json.Unmarshal(raw, &publicRef); err != nil {
					t.Errorf("public field_binding JSON is invalid: %v", err)
				} else if publicRef["scope_id"] != ref.ScopeID || publicRef["kind"] != ref.Kind || publicRef["binding_id"] != emptyAsNil(ref.BindingID) || publicRef["binding_query_path"] != emptyAsNil(ref.BindingQueryPath) {
					t.Errorf("public field_binding JSON = %#v, disagrees with typed reference %+v", publicRef, ref)
				}
			}
			if got := fmt.Sprint(durations); got != nativeRelativeExpectedDurations(tc.LegacyDuration) {
				t.Errorf("preserved relative-time duration sources = %s, want %s", got, nativeRelativeExpectedDurations(tc.LegacyDuration))
			}
			if tc.DistinctStageOwners && len(stageOwners) != tc.RelativeLeaves {
				t.Errorf("relative-time leaves share a stage owner: %v", stageOwners)
			}
			if tc.RootOperator != "" && (result.Expression == nil || string(result.Expression.Operator) != tc.RootOperator) {
				t.Errorf("Boolean root = %v, want %q", result.Expression, tc.RootOperator)
			}
		})
	}
}

func emptyAsNil(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nativeRelativeExpectedDurations(value string) string {
	if value == "" {
		return "[]"
	}
	return fmt.Sprintf("%v", splitNativeRelativeDurations(value))
}

func splitNativeRelativeDurations(value string) []string {
	var values []string
	start := 0
	for i := 0; i <= len(value); i++ {
		if i == len(value) || value[i] == ',' {
			values = append(values, value[start:i])
			start = i + 1
		}
	}
	return values
}

func nativeRelativeFieldBindingScalars(result *ParseResult) []*ScalarPredicate {
	var leaves []*ScalarPredicate
	var visit func(*ConditionExpression)
	visit = func(node *ConditionExpression) {
		if node == nil {
			return
		}
		if node.Scalar != nil && node.Scalar.RelativeTime != nil {
			leaves = append(leaves, node.Scalar)
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(result.Expression)
	for _, fragment := range result.ExpressionFragments {
		visit(fragment)
	}
	return leaves
}

func nativeRelativeTimeFieldBinding(t *testing.T, fact *RelativeTimePredicate) *FieldBindingRef {
	t.Helper()
	field := reflect.ValueOf(fact).Elem().FieldByName("FieldBinding")
	if !field.IsValid() {
		t.Errorf("RelativeTimePredicate has no FieldBinding metadata")
		return nil
	}
	if field.IsNil() {
		t.Errorf("relative-time field reference is missing")
		return nil
	}
	ref, ok := field.Interface().(*FieldBindingRef)
	if !ok {
		t.Errorf("relative-time field reference has unexpected reflected type %s", field.Type())
		return nil
	}
	return ref
}

func nativeRelativeScope(flow *QueryDataflow, id string) (FieldScope, bool) {
	for _, scope := range flow.Scopes {
		if scope.ID == id {
			return scope, true
		}
	}
	return FieldScope{}, false
}

func nativeRelativeScopeTerminal(flow *QueryDataflow, id string) (FieldScope, []FieldScope, bool) {
	seen := map[string]bool{}
	var chain []FieldScope
	for id != "" {
		if seen[id] {
			return FieldScope{}, chain, false
		}
		seen[id] = true
		scope, ok := nativeRelativeScope(flow, id)
		if !ok {
			return FieldScope{}, chain, false
		}
		chain = append(chain, scope)
		if scope.Mode != "inherit" {
			return scope, chain, true
		}
		id = scope.ParentID
	}
	return FieldScope{}, chain, false
}

func nativeRelativeBinding(flow *QueryDataflow, id string) (FieldBinding, bool) {
	for _, binding := range flow.Bindings {
		if binding.ID == id {
			return binding, true
		}
	}
	return FieldBinding{}, false
}

func nativeRelativeStage(flow *QueryDataflow, id string) (DataflowStage, bool) {
	for _, stage := range flow.Stages {
		if stage.ID == id {
			return stage, true
		}
	}
	return DataflowStage{}, false
}

func TestNativeRelativeFieldBindingCloneAndEquality(t *testing.T) {
	result := ExtractConditions(`T | where TimeGenerated > ago(1h)`)
	source := firstScalarPredicate(result)
	if source == nil || source.RelativeTime == nil {
		t.Fatal("missing relative-time scalar")
	}
	sourceRef := nativeRelativeTimeFieldBinding(t, source.RelativeTime)
	if sourceRef == nil {
		return
	}
	snapshot := *sourceRef
	clone := cloneScalarPredicate(source)
	if !equalScalarPredicate(source, clone, nil) {
		t.Fatal("cloned relative-time scalar is not initially equal")
	}
	cloneRef := nativeRelativeTimeFieldBinding(t, clone.RelativeTime)
	if cloneRef == nil {
		return
	}
	if sourceRef == cloneRef {
		t.Fatal("clone aliases source FieldBindingRef")
	}
	fields := []struct {
		name   string
		mutate func(*FieldBindingRef)
	}{
		{"ScopeID", func(ref *FieldBindingRef) { ref.ScopeID += "/mutated" }},
		{"Kind", func(ref *FieldBindingRef) { ref.Kind = "unknown" }},
		{"BindingID", func(ref *FieldBindingRef) { ref.BindingID += "/mutated" }},
		{"BindingQueryPath", func(ref *FieldBindingRef) { ref.BindingQueryPath = "joins/999" }},
	}
	for _, field := range fields {
		t.Run(field.name, func(t *testing.T) {
			clonedScalar := cloneScalarPredicate(source)
			ref := nativeRelativeTimeFieldBinding(t, clonedScalar.RelativeTime)
			if ref == nil {
				return
			}
			field.mutate(ref)
			if equalScalarPredicate(source, clonedScalar, nil) {
				t.Errorf("relative-time equality ignored mutated %s", field.name)
			}
			if *sourceRef != snapshot {
				t.Errorf("mutating cloned %s changed source: got %+v want snapshot %+v", field.name, *sourceRef, snapshot)
			}
		})
	}
}

func TestNativeRelativeFieldBindingStructuralValidation(t *testing.T) {
	cases := []struct {
		name   string
		query  string
		mutate func(*FieldBindingRef, *ParseResult)
	}{
		{"read-scope-mismatch", `T | where TimeGenerated > ago(1h) | project Level`, func(ref *FieldBindingRef, result *ParseResult) { ref.ScopeID = result.Dataflow.OutputScopeID }},
		{"invalid-kind", `T | where TimeGenerated > ago(1h)`, func(ref *FieldBindingRef, _ *ParseResult) { ref.Kind = "invented" }},
		{"missing-binding-id", `datatable(TimeGenerated:datetime)[] | where TimeGenerated > ago(1h)`, func(ref *FieldBindingRef, _ *ParseResult) { ref.Kind = "binding"; ref.BindingID = "" }},
		{"missing-binding", `datatable(TimeGenerated:datetime)[] | where TimeGenerated > ago(1h)`, func(ref *FieldBindingRef, _ *ParseResult) {
			ref.Kind = "binding"
			ref.BindingID = "nonexistent-binding"
		}},
		{"unreachable-foreign-binding", `datatable(TimeGenerated:datetime)[] | where TimeGenerated > ago(1h)`, func(ref *FieldBindingRef, _ *ParseResult) { ref.BindingQueryPath = "joins/999" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			control := ExtractConditions(tc.query)
			if err := ValidateDataflow(control); err != nil {
				t.Fatalf("unmodified public control failed ValidateDataflow: %v", err)
			}
			leaves := nativeRelativeFieldBindingScalars(control)
			if len(leaves) != 1 || leaves[0].RelativeTime == nil {
				t.Fatalf("test query did not retain one relative-time leaf")
			}
			result := ExtractConditions(tc.query)
			leaves = nativeRelativeFieldBindingScalars(result)
			if len(leaves) != 1 || leaves[0].RelativeTime == nil {
				t.Fatalf("mutated query did not retain one relative-time leaf")
			}
			ref := nativeRelativeTimeFieldBinding(t, leaves[0].RelativeTime)
			if ref == nil {
				return
			}
			readScope := leaves[0].InputScopeID
			originalScope := ref.ScopeID
			tc.mutate(ref, result)
			if tc.name == "read-scope-mismatch" && (ref.ScopeID == originalScope || ref.ScopeID == readScope) {
				t.Fatalf("scope mutation did not produce a distinct valid output scope")
			}
			if err := ValidateDataflow(result); !errors.Is(err, ErrInvalidDataflow) {
				t.Errorf("ValidateDataflow error = %v, want ErrInvalidDataflow", err)
			}
		})
	}
}

func TestNativeRelativeFieldBindingPartitionMembershipControls(t *testing.T) {
	const query = `T | partition by K (where TimeGenerated > ago(1h))`
	parsed := ExtractConditions(query)
	semantic := AnalyzeQuery(query)
	if len(parsed.PartitionPredicateScopes) != 1 || len(semantic.PartitionPredicateScopes) != 1 {
		t.Fatalf("partition scopes missing: parse=%d semantic=%d", len(parsed.PartitionPredicateScopes), len(semantic.PartitionPredicateScopes))
	}
	parseScalar := nativeRelativeScalarInParseExpression(parsed.PartitionPredicateScopes[0].Expression)
	semanticScalar := nativeRelativeScalarInSemanticExpression(semantic.PartitionPredicateScopes[0].Expression)
	for name, scalar := range map[string]*ScalarPredicate{"parse": parseScalar, "semantic": semanticScalar} {
		if scalar == nil {
			t.Fatalf("%s partition scope lost its authored scalar", name)
		}
		if scalar.StageID != "" || scalar.InputScopeID != "" {
			t.Errorf("%s partition scalar retained detached owner IDs: %+v", name, scalar)
		}
		if scalar.RelativeTime != nil {
			t.Errorf("%s partition scope promoted withheld relative-time fact: %+v", name, scalar.RelativeTime)
		}
		binding := reflect.ValueOf(scalar).Elem().FieldByName("FieldBinding")
		if binding.IsValid() && !binding.IsNil() {
			t.Errorf("%s partition scalar leaked field binding outside an owning graph: %+v", name, binding.Interface())
		}
	}
	for name, value := range map[string]any{"parse": parsed, "semantic": semantic} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal %s result: %v", name, err)
		}
		if strings.Contains(string(encoded), `"field_binding"`) || strings.Contains(string(encoded), `__kql_partition_scope_source__`) {
			t.Errorf("%s public JSON leaked synthetic partition metadata: %s", name, encoded)
		}
	}
}

func TestNativeRelativeFieldBindingPartitionCloneRedactsRootReference(t *testing.T) {
	result := ExtractConditions(`T | where TimeGenerated > ago(1h)`)
	root := firstScalarPredicate(result)
	if root == nil || root.RelativeTime == nil {
		t.Fatal("root public expression has no relative-time scalar")
	}
	if root.StageID == "" || root.InputScopeID == "" {
		t.Fatalf("root public scalar lacks real graph ownership: %+v", root)
	}
	var sourceRef *FieldBindingRef
	field := reflect.ValueOf(root.RelativeTime).Elem().FieldByName("FieldBinding")
	if field.IsValid() && !field.IsNil() {
		sourceRef = field.Interface().(*FieldBindingRef)
	}
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	clonedExpression := clonePartitionExpression(&ConditionExpression{Operator: BooleanCondition, Scalar: root}, budget)
	if clonedExpression == nil || clonedExpression.Scalar == nil || clonedExpression.Scalar.RelativeTime == nil {
		t.Fatal("partition ownership clone lost the source relative-time fact")
	}
	clone := clonedExpression.Scalar
	if clone.StageID != "" || clone.InputScopeID != "" {
		t.Errorf("partition ownership clone retained detached graph IDs: %+v", clone)
	}
	if clone.RelativeTime.Field != root.RelativeTime.Field || clone.RelativeTime.Duration.Source != root.RelativeTime.Duration.Source {
		t.Errorf("partition ownership clone changed authored relative-time identity: source=%+v clone=%+v", root.RelativeTime, clone.RelativeTime)
	}
	clonedField := reflect.ValueOf(clone.RelativeTime).Elem().FieldByName("FieldBinding")
	if clonedField.IsValid() && !clonedField.IsNil() {
		t.Errorf("partition ownership clone retained graph reference: %+v", clonedField.Interface())
	}
	if sourceRef != nil && (clonedField.IsValid() && !clonedField.IsNil()) {
		t.Error("partition ownership clone failed to redact a real source reference")
	}
}

func nativeRelativeScalarInParseExpression(expression *ConditionExpression) *ScalarPredicate {
	if expression == nil {
		return nil
	}
	if expression.Scalar != nil {
		return expression.Scalar
	}
	for _, child := range expression.Children {
		if scalar := nativeRelativeScalarInParseExpression(child); scalar != nil {
			return scalar
		}
	}
	return nil
}

func nativeRelativeScalarInSemanticExpression(expression *SemanticExpression) *ScalarPredicate {
	if expression == nil {
		return nil
	}
	if expression.Scalar != nil {
		return expression.Scalar
	}
	for _, child := range expression.Children {
		if scalar := nativeRelativeScalarInSemanticExpression(child); scalar != nil {
			return scalar
		}
	}
	return nil
}
