package kql

import (
	"reflect"
	"testing"
)

// A table followed by a pipe starts the query: the documentation-preamble
// heuristic must not skip that line for its word count, its operators or the
// casing of the table name, and so drop its filters.
func TestQueryFirstLineIsNotDocumentation(t *testing.T) {
	type condition struct{ field, operator, value string }
	for _, tc := range []struct {
		name, query string
		want        []condition
	}{
		{"relational operators", "SecurityEvent | where EventID > 4000 and Level < 3\n| where Computer has \"dc\"",
			[]condition{{"EventID", ">", "4000"}, {"Level", "<", "3"}, {"Computer", "has", "dc"}}},
		{"has and =~", "DeviceProcessEvents | where FileName =~ \"powershell.exe\" and ProcessCommandLine has \"-enc\"\n| where InitiatingProcessFileName =~ \"winword.exe\"",
			[]condition{{"FileName", "=~", "powershell.exe"}, {"ProcessCommandLine", "has", "-enc"}, {"InitiatingProcessFileName", "=~", "winword.exe"}}},
		{"lower-case table", "requests | where success == false\n| where resultCode == 500",
			[]condition{{"success", "==", "false"}, {"resultCode", "==", "500"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			var got []condition
			for _, c := range result.Conditions {
				got = append(got, condition{c.Field, c.Operator, c.Value})
			}
			if len(result.Errors) != 0 || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("conditions = %v errors=%q, want %v", got, result.Errors, tc.want)
			}
			if e := result.Expression; e == nil || e.Operator != BooleanAnd || len(e.Children) != len(tc.want) {
				t.Fatalf("expression = %+v, want an AND of all %d conditions", e, len(tc.want))
			}
		})
	}

	// A lower-case table alone on its line, before the first pipe, is kept too.
	if got, want := NormalizeQueryForDebug("requests\n| where success == false"), "requests\n| where success == false"; got != want {
		t.Fatalf("NormalizeQueryForDebug() = %q, want %q", got, want)
	}
}

// Frozen supplemental public cases: a real datatable root must survive prose
// selection without losing source, project assignments, or predicate ownership.
func TestDatatableRootPreamblePublicAndJSON(t *testing.T) {
	cases := []struct {
		name, query, constructor string
		sources                  []string
		inventoryUnproved        bool
	}{
		{"compact-root", "datatable(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", "datatable(X:long)[1]", []string{}, false},
		{"block-trivia-root", "datatable/* ctor */(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", "datatable/* ctor */(X:long)[1]", []string{}, false},
		{"leading-trivia-root", "/* root */ datatable(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", "datatable(X:long)[1]", []string{}, false},
		{"line-trivia-root", "datatable // ctor\n(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", "datatable // ctor\n(X:long)[1]", []string{}, false},
		{"explicit-documentation", "Description: Demonstrates generated columns.\nQuery:\ndatatable(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", "datatable(X:long)[1]", []string{}, true},
		{"identifier-prefix-control", "datatableCatalog | project One=X, Two=X, Three=X\n| where One == 1", "", []string{"datatableCatalog"}, false},
	}
	if len(cases) != 6 {
		t.Fatal("supplemental population changed")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) {
				v := o.root
				if len(v.errors) != 0 || v.flow == nil || !v.flow.Complete || len(v.flow.Diagnostics) != 0 {
					t.Fatal("datatable root lost complete public ownership")
				}
				// Wrapper inventory remains independently unproved; desired [] and observed failure are retained.
				if !tc.inventoryUnproved {
					if len(o.sources) != len(tc.sources) {
						t.Fatalf("physical source inventory: %v", o.sources)
					}
					for i, n := range tc.sources {
						if o.sources[i] != n {
							t.Fatalf("source%d: %q", i, o.sources[i])
						}
					}
				}
				constructor, project := DataflowStage{}, DataflowStage{}
				preceding := ""
				for _, stage := range v.flow.Stages {
					if stage.Command == "datatable" {
						constructor = stage
					}
					if stage.Source == "project One=X, Two=X, Three=X" {
						project = stage
						if len(stage.Inputs) != 1 || preceding != "" && stage.Inputs[0].ScopeID != preceding {
							t.Fatal("project bypassed actual source")
						}
					}
					preceding = stage.OutputScopeID
				}
				if tc.constructor != "" {
					if constructor.Source != tc.constructor || constructor.Effect != "generate" || len(constructor.Inputs) != 0 || len(constructor.BindingIDs) != 1 {
						t.Fatalf("constructor source/owner: %+v", constructor)
					}
					found := false
					for _, b := range v.flow.Bindings {
						if b.ID == constructor.BindingIDs[0] {
							found = b.Kind == "generated" && b.Field == "X" && b.InputScopeID == ""
						}
					}
					if !found {
						t.Fatal("constructor generated column lost")
					}
				} else if constructor.ID != "" {
					t.Fatal("identifier prefix invented constructor")
				}
				if project.ID == "" || project.Effect != "project" || len(project.BindingIDs) != 3 {
					t.Fatal("project inventory lost")
				}
				for i, name := range []string{"One", "Two", "Three"} {
					found := false
					for _, b := range v.flow.Bindings {
						if b.ID == project.BindingIDs[i] {
							found = b.Ordinal == i && b.Kind == "assignment" && b.Field == name && b.Expression == "X" && b.InputScopeID == project.Inputs[0].ScopeID
						}
					}
					if !found {
						t.Fatal("ordered authored project assignment lost")
					}
				}
				if len(v.conditions) != 1 {
					t.Fatal("preamble added/lost predicate")
				}
				c := v.conditions[0]
				if c.Field != "One" || c.Operator != "==" || c.Value != "1" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Source != "1" || c.RHS.Value != "1" || c.SourceField != "X" || !c.IsComputed || c.InputScopeID != project.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != project.BindingIDs[0] || c.FieldBinding.ScopeID != project.OutputScopeID || c.FieldBinding.BindingQueryPath != "" {
					t.Fatalf("project-owned positive predicate: %+v", c)
				}
			})
		})
	}
}
