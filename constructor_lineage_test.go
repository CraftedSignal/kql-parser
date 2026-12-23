package kql

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestConstructorOwnedSourceRegression(t *testing.T) {
	const source = `datatable(['EventID']:long, ['名']:string)[4624,"x",4625,"y"]`
	result := ExtractConditions(source + ` | where EventID == 4624`)
	if len(result.Errors) != 0 {
		t.Fatal(result.Errors)
	}
	flow := result.Dataflow
	if flow == nil || !flow.Complete || len(flow.Stages) != 2 || len(flow.Bindings) != 2 {
		t.Fatalf("missing constructor lineage: %+v", flow)
	}
	stage := flow.Stages[0]
	if stage.Command != "datatable" || stage.Source != source || stage.Effect != "generate" || stage.PipeStage != -1 || len(stage.Inputs) != 0 {
		t.Fatalf("source stage: %+v", stage)
	}
	if flow.Bindings[0].Field != "EventID" || flow.Bindings[1].Field != "名" || flow.Bindings[0].Kind != "generated" || flow.Bindings[0].InputScopeID != "" {
		t.Fatalf("bindings: %+v", flow.Bindings)
	}
	condition := result.Conditions[0]
	if condition.FieldBinding == nil || condition.FieldBinding.Kind != "binding" || condition.FieldBinding.BindingID != flow.Bindings[0].ID || !condition.IsComputed || condition.SourceField != "" {
		t.Fatalf("condition: %+v", condition)
	}
	if GetEventTypeFromConditions(result) != "" {
		t.Fatal("generated EventID is not physical event provenance")
	}
}

func TestConstructorUnsupportedShapesRemainOpaque(t *testing.T) {
	for _, query := range []string{`print x=1,x=2`, `datatable(x:long,x:string)[1,"x"]`, `datatable(x:long,y:string)[1]`, `datatable(x:unknown)[1]`} {
		t.Run(query, func(t *testing.T) {
			r := ExtractConditions(query)
			if r.Dataflow == nil || r.Dataflow.Complete || len(r.Dataflow.Bindings) != 0 || len(r.Dataflow.Diagnostics) == 0 {
				t.Fatalf("unsupported constructor published schema: %+v", r)
			}
		})
	}
}

func TestUnnamedPrintPreservesSingleGeneratedOutput(t *testing.T) {
	const source = `print 1`
	r := ExtractConditions(source + ` | where print_0 == 1`)
	if len(r.Errors) != 0 {
		t.Fatalf("unexpected parse errors: %v", r.Errors)
	}
	flow := r.Dataflow
	if flow == nil || !flow.Complete || len(flow.Stages) != 2 || len(flow.Bindings) != 1 {
		t.Fatalf("single unnamed print should publish one complete generated output: %+v", flow)
	}
	stage, binding := flow.Stages[0], flow.Bindings[0]
	if stage.Command != "print" || stage.Source != source || stage.Effect != "generate" || stage.PipeStage != -1 || len(stage.Inputs) != 0 || len(stage.BindingIDs) != 1 || stage.BindingIDs[0] != binding.ID {
		t.Fatalf("print source ownership: stage=%+v binding=%+v", stage, binding)
	}
	if binding.Field != "print_0" || binding.Kind != "generated" || binding.Expression != "1" || binding.DeclaredType != "" || binding.InputScopeID != "" || binding.Ordinal != 0 {
		t.Fatalf("unnamed print binding: %+v", binding)
	}
	condition := r.Conditions[0]
	if condition.Field != "print_0" || condition.FieldBinding == nil || condition.FieldBinding.Kind != "binding" || condition.FieldBinding.BindingID != binding.ID || condition.SourceField != "" {
		t.Fatalf("downstream condition did not retain generated output ownership: %+v", condition)
	}
}

func TestMixedPrintPreservesOrderedGeneratedOutputs(t *testing.T) {
	const source = `print 0 + 1 + 2 + 3 + 4 + 5, x = "Wow!"`
	const query = source + ` | where print_0 == 15 and x == "Wow!"`
	for i, value := range allQueryAPIs(query) {
		t.Run(string(rune('0'+i)), func(t *testing.T) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 2 {
				t.Fatalf("mixed print should expose complete outputs and both predicates: %+v", r)
			}
			flow := r.Dataflow
			if len(flow.Stages) != 2 || len(flow.Bindings) != 2 {
				t.Fatalf("mixed print graph: %+v", flow)
			}
			stage := flow.Stages[0]
			if stage.Command != "print" || stage.Source != source || stage.Effect != "generate" || stage.PipeStage != -1 || len(stage.Inputs) != 0 || len(stage.BindingIDs) != 2 {
				t.Fatalf("print source ownership: %+v", stage)
			}
			for i, want := range []struct {
				field, expression, value string
				kind                     OperandKind
			}{{"print_0", "0 + 1 + 2 + 3 + 4 + 5", "15", OperandNumber}, {"x", `"Wow!"`, "Wow!", OperandString}} {
				binding := flow.Bindings[i]
				if binding.Field != want.field || binding.Expression != want.expression || binding.Kind != "generated" || binding.InputScopeID != "" || binding.StageID != stage.ID || binding.Ordinal != i || i >= len(stage.BindingIDs) || stage.BindingIDs[i] != binding.ID {
					t.Fatalf("generated output %d: %+v", i, binding)
				}
				condition := r.Conditions[i]
				if condition.Field != want.field || condition.RHS == nil || condition.RHS.Kind != want.kind || condition.RHS.Value != want.value || condition.FieldBinding == nil || condition.FieldBinding.Kind != "binding" || condition.FieldBinding.BindingID != binding.ID || condition.SourceField != "" {
					t.Fatalf("condition lost generated output owner: %+v", condition)
				}
			}
		})
	}
	for _, query := range []string{`print 1, 2, x = 3`, `print x = 1, 2`, `print x = 1, x = 2`} {
		r := ExtractConditions(query)
		if r.Dataflow == nil || r.Dataflow.Complete || len(r.Dataflow.Bindings) != 0 || len(r.Dataflow.Diagnostics) == 0 {
			t.Fatalf("unsupported print shape published partial output ownership: %s: %+v", query, r.Dataflow)
		}
	}
}

func TestMultipleUnnamedPrintPreservesOrderedGeneratedOutputs(t *testing.T) {
	const source = `print 1, 2, 3, 4`
	const query = source + ` | where print_0 == 1 and print_1 == 2 and print_2 == 3 and print_3 == 4`
	for i, value := range allQueryAPIs(query) {
		t.Run(string(rune('0'+i)), func(t *testing.T) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.ExpressionIncomplete || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 4 {
				t.Fatalf("multiple unnamed print should retain complete outputs and predicates: %+v", r)
			}
			flow := r.Dataflow
			if len(flow.Stages) != 2 || len(flow.Bindings) != 4 {
				t.Fatalf("multiple unnamed print graph: %+v", flow)
			}
			stage := flow.Stages[0]
			if stage.Command != "print" || stage.Source != source || stage.Effect != "generate" || stage.PipeStage != -1 || len(stage.Inputs) != 0 || len(stage.BindingIDs) != 4 {
				t.Fatalf("print source ownership: %+v", stage)
			}
			for ordinal, binding := range flow.Bindings {
				name := fmt.Sprintf("print_%d", ordinal)
				if binding.Field != name || binding.Expression != fmt.Sprint(ordinal+1) || binding.Kind != "generated" || binding.InputScopeID != "" || binding.StageID != stage.ID || binding.Ordinal != ordinal || stage.BindingIDs[ordinal] != binding.ID {
					t.Fatalf("generated output %d: %+v", ordinal, binding)
				}
				condition := r.Conditions[ordinal]
				if condition.Field != name || condition.Operator != "==" || condition.RHS == nil || condition.RHS.Kind != OperandNumber || condition.RHS.Value != fmt.Sprint(ordinal+1) || condition.FieldBinding == nil || condition.FieldBinding.Kind != "binding" || condition.FieldBinding.BindingID != binding.ID || condition.SourceField != "" {
					t.Fatalf("predicate lost generated output owner %d: %+v", ordinal, condition)
				}
			}
		})
	}
}

func TestConstructorValidatorRejectsFalseSourceOwners(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*QueryDataflow)
	}{
		{"false source", func(f *QueryDataflow) { f.Stages[0].Source = "OrdinaryTable" }},
		{"foreign output owner", func(f *QueryDataflow) { f.Stages[1].OutputScopeID = f.Stages[0].OutputScopeID }},
		{"generated reads input", func(f *QueryDataflow) { f.Bindings[0].InputScopeID = f.Stages[0].OutputScopeID }},
		{"missing source member", func(f *QueryDataflow) { f.Stages[0].BindingIDs = nil }},
		{"false binding ordinal", func(f *QueryDataflow) { f.Bindings[0].Ordinal = 1 }},
		{"ordinary source member", func(f *QueryDataflow) { f.Bindings[0].Kind = "assignment" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ExtractConditions(`datatable(x:long)[1] | where x==1`)
			if len(r.Errors) != 0 {
				t.Fatal(r.Errors)
			}
			tc.change(r.Dataflow)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				value := recover()
				failure, ok := value.(budgetAbort)
				if !ok || !strings.Contains(failure.err.Error(), "dataflow source unavailable") {
					t.Fatalf("expected controlled source rejection, got %T %v", value, value)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}

// Additive schema quoting retains the established generated API.
var _ func(*DatatableColumnContext) IIdentifierContext = (*DatatableColumnContext).Identifier
var _ func(*DatatableColumnContext) ITypeSpecifierContext = (*DatatableColumnContext).TypeSpecifier
var _ func(*DatatableColumnContext) antlr.TerminalNode = (*DatatableColumnContext).QUOTED_IDENTIFIER

func TestConstructorManySourcesPreserveOwnedBindings(t *testing.T) {
	query := `datatable(x:long)[1]` + strings.Repeat(` | union (datatable(x:long)[1])`, 50)
	r := ExtractConditions(query)
	if len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
	if r.Dataflow == nil {
		t.Fatal("missing dataflow")
	}
	count := 0
	for _, stage := range r.Dataflow.Stages {
		if stage.Effect == "generate" {
			count++
		}
	}
	if count != 51 {
		t.Fatalf("generated stages=%d, want 51", count)
	}
}
