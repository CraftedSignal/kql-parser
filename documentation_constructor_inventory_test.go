package kql

import "testing"

// Independently authored source facts frozen before product edits in
// root-independent-expectations-v1.json. Inventories do not certify row, type,
// URI, merge completeness or backend execution semantics.
func TestDocumentationConstructorInventoryPublicAndJSON(t *testing.T) {
	cases := []struct {
		name, query          string
		sources              []string
		constructor, command string
		noGenerated          bool
	}{
		{"datatable-standalone-generated", "Description: Demonstrates generated columns.\nQuery:\ndatatable(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", []string{}, "datatable(X:long)[1]", "datatable", false},
		{"datatable-standalone-physical-first", "Description: Demonstrates generated columns.\nQuery:\nDatatableResult | union (datatable(X:long)[1])", []string{"DatatableResult"}, "", "", false},
		{"datatable-standalone-generated-first", "Description: Demonstrates generated columns.\nQuery:\ndatatable(X:long)[1] | union DatatableResult", []string{"DatatableResult"}, "", "", false},
		{"datatable-standalone-physical-only", "Description: Demonstrates generated columns.\nQuery:\nDatatableResult | where X == 1", []string{"DatatableResult"}, "", "", false},
		{"datatable-inline-generated", "Description: Demonstrates generated columns.\nQuery: datatable(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", []string{}, "datatable(X:long)[1]", "datatable", false},
		{"datatable-inline-physical-first", "Description: Demonstrates generated columns.\nQuery: DatatableResult | union (datatable(X:long)[1])", []string{"DatatableResult"}, "", "", false},
		{"datatable-inline-generated-first", "Description: Demonstrates generated columns.\nQuery: datatable(X:long)[1] | union DatatableResult", []string{"DatatableResult"}, "", "", false},
		{"datatable-inline-physical-only", "Description: Demonstrates generated columns.\nQuery: DatatableResult | where X == 1", []string{"DatatableResult"}, "", "", false},
		{"datatable-unicode-crlf-generated", "Description: Généré 源.\r\nQuery:\r\ndatatable(X:long)[1] | project One=X, Two=X, Three=X\n| where One == 1", []string{}, "datatable(X:long)[1]", "datatable", false},
		{"datatable-unicode-crlf-physical-first", "Description: Généré 源.\r\nQuery:\r\nDatatableResult | union (datatable(X:long)[1])", []string{"DatatableResult"}, "", "", false},
		{"datatable-unicode-crlf-generated-first", "Description: Généré 源.\r\nQuery:\r\ndatatable(X:long)[1] | union DatatableResult", []string{"DatatableResult"}, "", "", false},
		{"datatable-unicode-crlf-physical-only", "Description: Généré 源.\r\nQuery:\r\nDatatableResult | where X == 1", []string{"DatatableResult"}, "", "", false},
		{"datatable-unwrapped", "datatable(X:long)[1] | where X == 1", []string{}, "", "", false},
		{"datatable-leading-let", "let unusedScalar=7;\nDescription: Demonstrates generated columns.\nQuery:\ndatatable(X:long)[1] | where X == 1", []string{}, "", "", false},
		{"datatable-join-child", "Description: Demonstrates generated columns.\nQuery:\nLogs | join (datatable(X:long)[1] | where X == 1) on X", []string{"Logs"}, "", "", false},
		{"datatable-unused-function", "let unused=(){Shadow | count};\nDescription: Demonstrates generated columns.\nQuery:\ndatatable(X:long)[1] | where X == 1", []string{}, "", "", false},
		{"externaldata-standalone-generated", "Description: Demonstrates generated columns.\nQuery:\nexternaldata(X:long)['https://example.invalid/x'] | project One=X, Two=X, Three=X\n| where One == 1", []string{}, "externaldata(X:long)['https://example.invalid/x']", "externaldata", false},
		{"externaldata-standalone-physical-first", "Description: Demonstrates generated columns.\nQuery:\nExtDataResult | union (externaldata(X:long)['https://example.invalid/x'])", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-standalone-generated-first", "Description: Demonstrates generated columns.\nQuery:\nexternaldata(X:long)['https://example.invalid/x'] | union ExtDataResult", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-standalone-physical-only", "Description: Demonstrates generated columns.\nQuery:\nExtDataResult | where X == 1", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-inline-generated", "Description: Demonstrates generated columns.\nQuery: externaldata(X:long)['https://example.invalid/x'] | project One=X, Two=X, Three=X\n| where One == 1", []string{}, "externaldata(X:long)['https://example.invalid/x']", "externaldata", false},
		{"externaldata-inline-physical-first", "Description: Demonstrates generated columns.\nQuery: ExtDataResult | union (externaldata(X:long)['https://example.invalid/x'])", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-inline-generated-first", "Description: Demonstrates generated columns.\nQuery: externaldata(X:long)['https://example.invalid/x'] | union ExtDataResult", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-inline-physical-only", "Description: Demonstrates generated columns.\nQuery: ExtDataResult | where X == 1", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-unicode-crlf-generated", "Description: Généré 源.\r\nQuery:\r\nexternaldata(X:long)['https://example.invalid/x'] | project One=X, Two=X, Three=X\n| where One == 1", []string{}, "externaldata(X:long)['https://example.invalid/x']", "externaldata", false},
		{"externaldata-unicode-crlf-physical-first", "Description: Généré 源.\r\nQuery:\r\nExtDataResult | union (externaldata(X:long)['https://example.invalid/x'])", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-unicode-crlf-generated-first", "Description: Généré 源.\r\nQuery:\r\nexternaldata(X:long)['https://example.invalid/x'] | union ExtDataResult", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-unicode-crlf-physical-only", "Description: Généré 源.\r\nQuery:\r\nExtDataResult | where X == 1", []string{"ExtDataResult"}, "", "", false},
		{"externaldata-unwrapped", "externaldata(X:long)['https://example.invalid/x'] | where X == 1", []string{}, "", "", false},
		{"externaldata-leading-let", "let unusedScalar=7;\nDescription: Demonstrates generated columns.\nQuery:\nexternaldata(X:long)['https://example.invalid/x'] | where X == 1", []string{}, "", "", false},
		{"externaldata-join-child", "Description: Demonstrates generated columns.\nQuery:\nLogs | join (externaldata(X:long)['https://example.invalid/x'] | where X == 1) on X", []string{"Logs"}, "", "", false},
		{"externaldata-unused-function", "let unused=(){Shadow | count};\nDescription: Demonstrates generated columns.\nQuery:\nexternaldata(X:long)['https://example.invalid/x'] | where X == 1", []string{}, "", "", false},
		{"datatable-opaque-arity", "Description: Demonstrates generated columns.\nQuery:\ndatatable(X:long,Y:long)[1]", []string{}, "", "", true},
		{"externaldata-opaque-type", "Description: Demonstrates generated columns.\nQuery:\nexternaldata(X:unknown)['u']", []string{}, "", "", true},
	}
	if len(cases) != 34 {
		t.Fatal("frozen population changed")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) {
				if len(o.sources) != len(tc.sources) {
					t.Errorf("physical inventory = %v, want %v", o.sources, tc.sources)
				} else {
					for i, name := range tc.sources {
						if o.sources[i] != name {
							t.Errorf("physical source %d = %q, want %q", i, o.sources[i], name)
						}
					}
				}
				if tc.noGenerated && o.root.flow != nil {
					for _, binding := range o.root.flow.Bindings {
						if binding.Kind == "generated" {
							t.Errorf("unsupported schema published generated binding: %+v", binding)
						}
					}
				}
				if tc.constructor != "" {
					assertDocumentationGeneratedProject(t, o.root, tc.constructor, tc.command)
				}
			})
		})
	}
}

func assertDocumentationGeneratedProject(t *testing.T, v makeSeriesPublicView, source, command string) {
	t.Helper()
	if len(v.errors) != 0 || v.flow == nil || !v.flow.Complete || len(v.flow.Diagnostics) != 0 {
		t.Fatal("generated project lost complete source ownership")
	}
	constructor, project := DataflowStage{}, DataflowStage{}
	for _, stage := range v.flow.Stages {
		if stage.Command == command {
			if constructor.ID != "" {
				t.Fatal("duplicate constructor")
			}
			constructor = stage
		}
		if stage.Source == "project One=X, Two=X, Three=X" {
			project = stage
		}
	}
	if constructor.ID == "" || constructor.Source != source || constructor.Effect != "generate" || len(constructor.Inputs) != 0 || len(constructor.BindingIDs) != 1 {
		t.Fatalf("constructor owner: %+v", constructor)
	}
	column := false
	for _, b := range v.flow.Bindings {
		if b.ID == constructor.BindingIDs[0] {
			column = b.Field == "X" && b.DeclaredType == "long" && b.Kind == "generated" && b.Ordinal == 0 && b.StageID == constructor.ID && b.InputScopeID == ""
		}
	}
	if !column {
		t.Fatal("ordered generated X:long lost")
	}
	closed := false
	for _, scope := range v.flow.Scopes {
		if scope.ID == constructor.OutputScopeID {
			closed = scope.Mode == "closed" && scope.ParentID == "" && scope.Source == "" && scope.Target == nil && len(scope.BindingIDs) == 1 && scope.BindingIDs[0] == constructor.BindingIDs[0]
		}
	}
	if !closed {
		t.Fatal("constructor closed zero-input scope lost")
	}
	if project.ID == "" || project.Effect != "project" || len(project.Inputs) != 1 || project.Inputs[0].ScopeID != constructor.OutputScopeID || len(project.BindingIDs) != 3 {
		t.Fatalf("project actual input/output: %+v", project)
	}
	for i, name := range []string{"One", "Two", "Three"} {
		found := false
		for _, b := range v.flow.Bindings {
			if b.ID == project.BindingIDs[i] {
				found = b.Ordinal == i && b.Kind == "assignment" && b.Field == name && b.Expression == "X" && b.StageID == project.ID && b.InputScopeID == constructor.OutputScopeID
			}
		}
		if !found {
			t.Fatalf("ordered project assignment %d lost", i)
		}
	}
	if len(v.conditions) != 1 {
		t.Fatal("added/lost positive predicate")
	}
	c := v.conditions[0]
	if c.Field != "One" || c.Operator != "==" || c.Value != "1" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Source != "1" || c.RHS.Value != "1" || c.SourceField != "X" || !c.IsComputed || c.InputScopeID != project.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != project.BindingIDs[0] || c.FieldBinding.ScopeID != project.OutputScopeID || c.FieldBinding.BindingQueryPath != "" {
		t.Fatalf("project positive predicate owner/RHS/hint: %+v", c)
	}
}
