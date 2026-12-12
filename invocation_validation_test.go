package kql

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// This fixture intentionally gives every query the same local scope ID. Paths,
// rather than coincidentally different local IDs, must establish ownership.
func constructedInvocationGraph() *ParseResult {
	leaf := func() *ParseResult {
		return &ParseResult{Dataflow: &QueryDataflow{Complete: true, OutputScopeID: "s0", Scopes: []FieldScope{{ID: "s0", Mode: "input"}}}}
	}
	root := leaf()
	body := leaf()
	actual := leaf()
	ordinal := 0
	root.BindingGraph = &QueryBindingGraph{Complete: true, RootEnvironmentID: "e0", Declarations: []BindingDeclaration{{ID: "d", Name: "F", Kind: "function", Tabular: true, EnvironmentID: "e0", Formals: []BindingFormal{{Name: "T", Ordinal: 0, Kind: "tabular", Columns: []BindingColumn{{Name: "x", Type: "long"}}}}}}, Environments: []BindingEnvironment{{ID: "e0"}, {ID: "e1", ParentID: "e0", DeclarationID: "d", InvocationID: "i", FormalOrdinal: &ordinal}}, Invocations: []BindingInvocation{{ID: "i", DeclarationID: "d", EnvironmentID: "e1", Kind: "function", Complete: true, Body: body, Arguments: []InvocationArgument{{Ordinal: 0, Name: "T", Kind: "tabular", Origin: "explicit", EnvironmentID: "e0", Query: actual, Input: &ScopeReference{QueryPath: "/binding_graph/invocations/0/arguments/0/query", ScopeID: "s0"}}}}}}
	body.Dataflow.Scopes[0] = FieldScope{ID: "s0", Mode: "parameter", InvocationID: "i", FormalOrdinal: &ordinal, ParameterFields: []BindingColumn{{Name: "x", Type: "long"}}, Target: &ScopeReference{QueryPath: "/binding_graph/invocations/0/arguments/0/query", ScopeID: "s0"}}
	root.Dataflow.Scopes = append(root.Dataflow.Scopes, FieldScope{ID: "s1", Mode: "reference", InvocationID: "i", Target: &ScopeReference{QueryPath: "/binding_graph/invocations/0/body", ScopeID: "s0"}})
	root.Dataflow.OutputScopeID = "s1"
	return root
}
func TestInvocationConstructedStructuralCorruption(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ParseResult)
	}{
		{"wrong body with equal scope ID", func(r *ParseResult) {
			r.Dataflow.Scopes[1].Target.QueryPath = "/binding_graph/invocations/0/arguments/0/query"
		}},
		{"wrong argument output", func(r *ParseResult) {
			r.BindingGraph.Invocations[0].Arguments[0].Input.QueryPath = "/binding_graph/invocations/0/body"
		}},
		{"illegal path", func(r *ParseResult) { r.Dataflow.Scopes[1].Target.QueryPath = "/binding_graph/invocations/00/body" }},
		{"dangling environment", func(r *ParseResult) { r.BindingGraph.Invocations[0].EnvironmentID = "missing" }},
		{"invalid formal", func(r *ParseResult) { n := 1; r.BindingGraph.Environments[1].FormalOrdinal = &n }},
		{"scope target cycle", func(r *ParseResult) {
			r.BindingGraph.Invocations[0].Arguments[0].Query.Dataflow.Scopes[0] = FieldScope{ID: "s0", Mode: "reference", Target: &ScopeReference{QueryPath: "/", ScopeID: "s1"}}
		}},
		{"reused body pointer", func(r *ParseResult) {
			r.BindingGraph.Invocations[0].Arguments[0].Query = r.BindingGraph.Invocations[0].Body
		}},
		{"parent cycle", func(r *ParseResult) { r.BindingGraph.Invocations[0].ParentID = "i" }},
		{"environment cycle", func(r *ParseResult) { r.BindingGraph.Environments[0].ParentID = "e1" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := constructedInvocationGraph()
			tt.mutate(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				value := recover()
				abort, ok := value.(budgetAbort)
				if !ok || !strings.Contains(abort.err.Error(), "dataflow source unavailable") {
					t.Fatalf("wanted deliberate structural rejection, got %T %v", value, value)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}
func TestInvocationConstructedValidationAndSemanticIsolation(t *testing.T) {
	r := constructedInvocationGraph()
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	finalizeDataflow(r, budget)
	semantic := semanticFromExtraction(r, budget)
	semantic.BindingGraph.Declarations[0].Formals[0].Columns[0].Name = "changed"
	*semantic.BindingGraph.Environments[1].FormalOrdinal = 7
	semantic.BindingGraph.Invocations[0].Arguments[0].Input.ScopeID = "changed"
	semantic.BindingGraph.Invocations[0].Body.Dataflow.Scopes[0].Target.ScopeID = "changed"
	semantic.BindingGraph.Invocations[0].Body.Dataflow.Scopes[0].ParameterFields[0].Name = "changed"
	if r.BindingGraph.Declarations[0].Formals[0].Columns[0].Name != "x" || *r.BindingGraph.Environments[1].FormalOrdinal != 0 || r.BindingGraph.Invocations[0].Arguments[0].Input.ScopeID != "s0" || r.BindingGraph.Invocations[0].Body.Dataflow.Scopes[0].Target.ScopeID != "s0" || r.BindingGraph.Invocations[0].Body.Dataflow.Scopes[0].ParameterFields[0].Name != "x" {
		t.Fatal("semantic mutation reached extraction graph")
	}
}

func TestInvocationConstructedRejectsSiblingBindingIdentity(t *testing.T) {
	r := constructedInvocationGraph()
	// The second body deliberately owns a binding with a plausible local ID;
	// it is absent from the first body's carried rowset ancestry.
	sibling := &ParseResult{Dataflow: &QueryDataflow{OutputScopeID: "s1", Scopes: []FieldScope{{ID: "s0", Mode: "input"}, {ID: "s1", Mode: "closed", BindingIDs: []string{"b0"}}}, Stages: []DataflowStage{{ID: "t0", Inputs: []ScopeReference{{ScopeID: "s0"}}, OutputScopeID: "s1", BindingIDs: []string{"b0"}}}, Bindings: []FieldBinding{{ID: "b0", StageID: "t0", Field: "x", InputScopeID: "s0", Kind: "project"}}}}
	r.BindingGraph.Invocations = append(r.BindingGraph.Invocations, BindingInvocation{ID: "sibling", DeclarationID: "d", EnvironmentID: "e0", Kind: "function", Body: sibling})
	r.Conditions = []Condition{{FieldBinding: &FieldBindingRef{ScopeID: "s1", Kind: "binding", BindingID: "b0", BindingQueryPath: "/binding_graph/invocations/1/body"}}}
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	defer func() {
		value := recover()
		abort, ok := value.(budgetAbort)
		if !ok || !strings.Contains(abort.err.Error(), "dataflow source unavailable") {
			t.Fatalf("wanted sibling binding structural rejection, got %T %v", value, value)
		}
	}()
	finalizeDataflow(r, budget)
}

func TestInvocationNestedActualOwnership(t *testing.T) {
	r := ExtractConditions("let F=(X:(v:long)){X}; F(F(T))")
	if len(r.Errors) != 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 2 {
		t.Fatalf("nested actual ownership failed: %+v", r)
	}
	for _, invocation := range r.BindingGraph.Invocations {
		if invocation.ParentID != "" {
			t.Fatalf("root actual acquired pending callee parent: %+v", invocation)
		}
	}
	if r.BindingGraph.Invocations[0].Arguments[0].Query == nil {
		t.Fatal("outer actual query ownership missing")
	}
}

func TestInvocationConstructedNilDataflowPolicy(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ParseResult)
		reject bool
	}{
		{"unreferenced unsupported frames", func(r *ParseResult) {
			r.BindingGraph.Complete = false
			r.Dataflow = nil
			v := &r.BindingGraph.Invocations[0]
			v.Complete = false
			v.Body.Dataflow = nil
			v.Arguments[0].Query.Dataflow = nil
			v.Arguments[0].Input = nil
		}, false},
		{"complete root missing flow", func(r *ParseResult) { r.Dataflow = nil }, true},
		{"complete body missing flow", func(r *ParseResult) { r.BindingGraph.Invocations[0].Body.Dataflow = nil }, true},
		{"referenced incomplete body missing flow", func(r *ParseResult) {
			r.BindingGraph.Complete = false
			r.BindingGraph.Invocations[0].Complete = false
			r.BindingGraph.Invocations[0].Body.Dataflow = nil
		}, true},
		{"referenced incomplete actual missing flow", func(r *ParseResult) {
			r.BindingGraph.Complete = false
			r.BindingGraph.Invocations[0].Complete = false
			r.BindingGraph.Invocations[0].Arguments[0].Query.Dataflow = nil
		}, true},
		{"nil root still validates metadata", func(r *ParseResult) {
			r.BindingGraph.Complete = false
			r.Dataflow = nil
			r.BindingGraph.Invocations[0].EnvironmentID = "missing"
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := constructedInvocationGraph()
			tt.mutate(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				v := recover()
				if tt.reject {
					abort, ok := v.(budgetAbort)
					if !ok || !strings.Contains(abort.err.Error(), "dataflow source unavailable") {
						t.Fatalf("wanted structural failure, got %T %v", v, v)
					}
				} else if v != nil {
					t.Fatalf("unsupported graph panicked: %T %v", v, v)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}

type invocationValidationCancelContext struct {
	context.Context
	remaining int
}

func (c *invocationValidationCancelContext) Err() error {
	c.remaining--
	if c.remaining <= 0 {
		return context.Canceled
	}
	return nil
}

func TestInvocationConstructedValidationBudgetAndCancellation(t *testing.T) {
	formals := make([]BindingFormal, 10000)
	for i := range formals {
		formals[i] = BindingFormal{Name: "p", Ordinal: i, Kind: "scalar"}
	}
	makeGraph := func() *ParseResult {
		return &ParseResult{Dataflow: &QueryDataflow{OutputScopeID: "s0", Scopes: []FieldScope{{ID: "s0", Mode: "input"}}}, BindingGraph: &QueryBindingGraph{Complete: true, RootEnvironmentID: "e0", Environments: []BindingEnvironment{{ID: "e0"}}, Declarations: []BindingDeclaration{{ID: "d", Name: "F", Kind: "function", EnvironmentID: "e0", Formals: formals}}}}
	}
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprintf("formal scan canceled=%v", canceled), func(t *testing.T) {
			limits := defaultParseLimits()
			limits.maxWork = 100
			budget, cancel := newParseBudget(context.Background(), limits)
			defer cancel()
			if canceled {
				budget.limits.maxWork = 1000000
				budget.ctx = &invocationValidationCancelContext{Context: context.Background(), remaining: 100}
			}
			defer func() {
				v := recover()
				abort, ok := v.(budgetAbort)
				if !ok {
					t.Fatalf("validation scan did not stop deliberately: %T %v", v, v)
				}
				if canceled {
					if !errors.Is(abort.err, context.Canceled) {
						t.Fatalf("wanted cancellation, got %v", abort.err)
					}
				} else if !strings.Contains(abort.err.Error(), "work budget") {
					t.Fatalf("wanted work budget, got %v", abort.err)
				}
			}()
			finalizeDataflow(makeGraph(), budget)
		})
	}
	t.Run("shared deep environment scan", func(t *testing.T) {
		r := makeGraph()
		r.BindingGraph.Complete = false
		r.BindingGraph.Declarations[0].Formals = nil
		for i := 1; i < 1000; i++ {
			r.BindingGraph.Environments = append(r.BindingGraph.Environments, BindingEnvironment{ID: fmt.Sprintf("e%d", i), ParentID: fmt.Sprintf("e%d", i-1)})
		}
		for i := 0; i < 1000; i++ {
			r.BindingGraph.Invocations = append(r.BindingGraph.Invocations, BindingInvocation{ID: fmt.Sprintf("i%d", i), DeclarationID: "d", EnvironmentID: "e999", Kind: "function"})
		}
		limits := defaultParseLimits()
		limits.maxWork = 16000
		budget, cancel := newParseBudget(context.Background(), limits)
		defer cancel()
		defer func() {
			v := recover()
			abort, ok := v.(budgetAbort)
			if !ok || !strings.Contains(abort.err.Error(), "work budget") {
				t.Fatalf("environment ancestry scan escaped budget: %T %v", v, v)
			}
		}()
		finalizeDataflow(r, budget)
	})
	t.Run("binding reachability stage scan", func(t *testing.T) {
		r := &ParseResult{Dataflow: &QueryDataflow{Scopes: []FieldScope{{ID: "s0", Mode: "input"}}, Stages: make([]DataflowStage, 10000)}}
		limits := defaultParseLimits()
		limits.maxWork = 100
		budget, cancel := newParseBudget(context.Background(), limits)
		defer cancel()
		x := &invocationDataflowIndex{root: r, paths: map[string]*ParseResult{"/": r}, owners: map[*ParseResult]string{r: "/"}, budget: budget}
		defer func() {
			v := recover()
			abort, ok := v.(budgetAbort)
			if !ok || !strings.Contains(abort.err.Error(), "work budget") {
				t.Fatalf("reachability scan escaped budget: %T %v", v, v)
			}
		}()
		x.bindingReachable(r, &FieldBindingRef{ScopeID: "s0", Kind: "binding", BindingID: "missing", BindingQueryPath: "/"})
	})
}

func constructedSiblingEnvironments() *ParseResult {
	r := constructedInvocationGraph()
	sibling := constructedInvocationGraph().BindingGraph.Invocations[0]
	sibling.ID = "j"
	sibling.EnvironmentID = "e2"
	sibling.Arguments[0].Input.QueryPath = "/binding_graph/invocations/1/arguments/0/query"
	sibling.Body.Dataflow.Scopes[0].InvocationID = "j"
	sibling.Body.Dataflow.Scopes[0].Target.QueryPath = sibling.Arguments[0].Input.QueryPath
	ordinal := 0
	r.BindingGraph.Environments = append(r.BindingGraph.Environments, BindingEnvironment{ID: "e2", ParentID: "e0", DeclarationID: "d", InvocationID: "j", FormalOrdinal: &ordinal})
	r.BindingGraph.Invocations = append(r.BindingGraph.Invocations, sibling)
	for i := range r.BindingGraph.Invocations {
		v := &r.BindingGraph.Invocations[i]
		v.Body.Dataflow.Scopes = append(v.Body.Dataflow.Scopes, FieldScope{ID: "s1", Mode: "inherit", ParentID: "s0"})
		v.Body.Dataflow.OutputScopeID = "s1"
		v.Body.Dataflow.Stages = []DataflowStage{{ID: "t0", Command: "where", Inputs: []ScopeReference{{ScopeID: "s0"}}, OutputScopeID: "s1"}}
		v.Body.Expression = &ConditionExpression{Scalar: &ScalarPredicate{Text: "true", StageID: "t0", InputScopeID: "s0", EnvironmentID: v.EnvironmentID}}
	}
	r.Dataflow.Scopes[1].Target.ScopeID = "s1"
	return r
}
func TestInvocationConstructedRejectsSiblingEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*ParseResult)
	}{
		{"scalar sibling environment", func(r *ParseResult) { r.BindingGraph.Invocations[0].Body.Expression.Scalar.EnvironmentID = "e2" }},
		{"invocation sibling environment", func(r *ParseResult) { r.BindingGraph.Invocations[0].EnvironmentID = "e2" }},
		{"actual pending callee environment", func(r *ParseResult) { r.BindingGraph.Invocations[0].Arguments[0].EnvironmentID = "e1" }},
		{"actual sibling environment", func(r *ParseResult) { r.BindingGraph.Invocations[0].Arguments[0].EnvironmentID = "e2" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := constructedSiblingEnvironments()
			tc.mutate(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				value := recover()
				abort, ok := value.(budgetAbort)
				if !ok || !strings.Contains(abort.err.Error(), "outside active invocation ancestry") {
					t.Fatalf("wanted lexical owner rejection, got %T %v", value, value)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}
func TestInvocationConstructedAllowsCaptureAncestry(t *testing.T) {
	r := constructedSiblingEnvironments()
	r.BindingGraph.Invocations[1].ParentID = "i"
	// A nested frame can resolve captured outer formals through local lexical
	// nodes; its actual evaluates in that caller, before its own formals exist.
	r.BindingGraph.Environments[2].ParentID = "e1"
	r.BindingGraph.Environments = append(r.BindingGraph.Environments, BindingEnvironment{ID: "local", ParentID: "e1", Name: "local"})
	r.BindingGraph.Invocations[1].Body.Expression.Scalar.EnvironmentID = "local"
	r.BindingGraph.Invocations[1].Arguments[0].EnvironmentID = "local"
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	finalizeDataflow(r, budget)
}

func TestInvocationConstructedRejectsWrongValidCallParent(t *testing.T) {
	r := constructedSiblingEnvironments()
	r.BindingGraph.Invocations[0].ParentID = "j"
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	defer func() {
		value := recover()
		abort, ok := value.(budgetAbort)
		if !ok || !strings.Contains(abort.err.Error(), "call parent does not match evaluation owner") {
			t.Fatalf("wanted evaluation parent rejection, got %T %v", value, value)
		}
	}()
	finalizeDataflow(r, budget)
}

func constructedFailedInvoke() *ParseResult {
	return &ParseResult{Dataflow: &QueryDataflow{OutputScopeID: "s1", Scopes: []FieldScope{{ID: "s0", Mode: "input"}, {ID: "s1", Mode: "opaque"}}, Stages: []DataflowStage{{ID: "t0", Command: "invoke", InvocationID: "i", Inputs: []ScopeReference{{ScopeID: "s0"}}, OutputScopeID: "s1"}}}, BindingGraph: &QueryBindingGraph{RootEnvironmentID: "e0", Declarations: []BindingDeclaration{{ID: "d", Name: "F", Kind: "function", Tabular: true, EnvironmentID: "e0", Formals: []BindingFormal{{Name: "n", Ordinal: 0, Kind: "scalar", Type: "long"}}}}, Environments: []BindingEnvironment{{ID: "e0"}}, Invocations: []BindingInvocation{{ID: "i", DeclarationID: "d", EnvironmentID: "e0", Kind: "function", Diagnostics: []DataflowDiagnostic{{Code: "unsupported_binding_dataflow", Message: "missing required formal n"}}}}}}
}
func TestInvocationConstructedFailedInvokePolicy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*ParseResult)
		reject bool
	}{
		{"ordinary missing actual", func(*ParseResult) {}, false},
		{"claimed complete frame", func(r *ParseResult) { r.BindingGraph.Invocations[0].Complete = true }, true},
		{"claimed complete graph", func(r *ParseResult) { r.BindingGraph.Complete = true }, true},
		{"claimed complete flow", func(r *ParseResult) { r.Dataflow.Complete = true }, true},
		{"no failure diagnostic", func(r *ParseResult) { r.BindingGraph.Invocations[0].Diagnostics = nil }, true},
		{"fabricated output owner", func(r *ParseResult) { r.Dataflow.Scopes[1].InvocationID = "i" }, true},
		{"fabricated output target", func(r *ParseResult) { r.Dataflow.Scopes[1].Target = &ScopeReference{ScopeID: "s0"} }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := constructedFailedInvoke()
			tc.mutate(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				value := recover()
				if !tc.reject {
					if value != nil {
						t.Fatalf("ordinary unsupported invoke panicked: %T %v", value, value)
					}
					return
				}
				abort, ok := value.(budgetAbort)
				if !ok || !strings.Contains(abort.err.Error(), "dataflow source unavailable") {
					t.Fatalf("wanted structural failure, got %T %v", value, value)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}
