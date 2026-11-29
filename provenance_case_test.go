package kql

import (
	"context"
	"reflect"
	"testing"
)

// Kusto column identifiers are case-sensitive, including when assigning source
// ownership across a join: https://learn.microsoft.com/kusto/query/schema-entities/columns
func TestFieldProvenancePreservesColumnCase(t *testing.T) {
	result := ExtractConditions(`LeftTable
| where Main == "left"
| extend Computed = Main
| project Key, Main, Computed
| join (RightTable | project Key, main, computed, Joined) on Key`)
	if len(result.Joins) != 1 {
		t.Fatalf("joins = %v", result.Joins)
	}
	for _, tc := range []struct {
		field string
		want  FieldProvenance
	}{
		{"Key", ProvenanceJoinKey}, {"key", ProvenanceAmbiguous},
		{"Main", ProvenanceMain}, {"main", ProvenanceJoined}, {"MAIN", ProvenanceAmbiguous},
		{"Computed", ProvenanceMain}, {"computed", ProvenanceJoined}, {"COMPUTED", ProvenanceAmbiguous},
		{"Joined", ProvenanceJoined}, {"joined", ProvenanceAmbiguous},
	} {
		t.Run(tc.field, func(t *testing.T) {
			if got := ClassifyFieldProvenance(result, tc.field); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFieldProvenancePreservesQualifiedJoinKeyCase(t *testing.T) {
	result := ExtractConditions(`LeftTable | project LeftKey | join (RightTable | project RightKey, leftkey, rightkey) on $left.LeftKey == $right.RightKey`)
	if len(result.Joins) != 1 {
		t.Fatalf("joins = %v", result.Joins)
	}
	for _, tc := range []struct {
		field string
		want  FieldProvenance
	}{
		{"LeftKey", ProvenanceJoinKey}, {"RightKey", ProvenanceJoinKey},
		{"leftkey", ProvenanceJoined}, {"rightkey", ProvenanceJoined},
		{"LEFTKEY", ProvenanceAmbiguous}, {"RIGHTKEY", ProvenanceAmbiguous},
	} {
		t.Run(tc.field, func(t *testing.T) {
			if got := ClassifyFieldProvenance(result, tc.field); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Other public metadata must retain both column identities rather than masking
// a provenance correction with a case-folded assignment or projection.
func TestCaseDistinctColumnMetadata(t *testing.T) {
	const query = `T | extend User=Source, user=Other | where User == "A" or user == "B" | project User, user`
	for name, result := range map[string]*ParseResult{
		"extract": ExtractConditions(query),
		"context": ExtractConditionsContext(context.Background(), query),
	} {
		t.Run(name, func(t *testing.T) {
			assertCaseDistinctColumnMetadata(t, result.Conditions, result.ComputedFields, result.ProjectedFields, result.Dataflow, result.Errors)
		})
	}
	for name, result := range map[string]*SemanticQuery{
		"analyze":         AnalyzeQuery(query),
		"analyze_context": AnalyzeQueryContext(context.Background(), query),
	} {
		t.Run(name, func(t *testing.T) {
			assertCaseDistinctColumnMetadata(t, result.Conditions, result.ComputedFields, result.ProjectedFields, result.Dataflow, result.Errors)
		})
	}
}

func assertCaseDistinctColumnMetadata(t *testing.T, conditions []Condition, computed map[string]string, projected []string, flow *QueryDataflow, errors []string) {
	t.Helper()
	if len(errors) != 0 || len(conditions) != 2 || computed["User"] != "Source" || computed["user"] != "Other" || !reflect.DeepEqual(projected, []string{"User", "user"}) {
		t.Fatalf("lost case identity: conditions=%+v computed=%v projected=%v errors=%v", conditions, computed, projected, errors)
	}
	if flow == nil || !flow.Complete {
		t.Fatalf("incomplete dataflow: %+v", flow)
	}
	var refs []string
	for _, condition := range conditions {
		if condition.FieldBinding == nil || condition.FieldBinding.Kind != "binding" {
			t.Fatalf("missing binding: %+v", condition)
		}
		refs = append(refs, condition.FieldBinding.BindingID)
	}
	if refs[0] == refs[1] {
		t.Fatal("case-distinct fields share binding")
	}
}

func TestFieldProvenanceNestedJoinCase(t *testing.T) {
	result := ExtractConditions(`T | join (U | where Inner == "x" | project Key, Inner | join (V | project Key, inner) on Key) on Key`)
	if len(result.Joins) != 1 || result.Joins[0].Subsearch == nil {
		t.Fatalf("missing nested query: %+v", result)
	}
	child := result.Joins[0].Subsearch
	if got := ClassifyFieldProvenance(child, "Inner"); got != ProvenanceMain {
		t.Fatalf("Inner = %q", got)
	}
	if got := ClassifyFieldProvenance(child, "inner"); got != ProvenanceJoined {
		t.Fatalf("inner = %q", got)
	}
}
