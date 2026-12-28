package kql

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// These public fixtures freeze graph-integrity expectations independently of
// parser completeness: accepted graphs are structurally sound, not executable.
func TestValidateDataflowPublicFixtures(t *testing.T) {
	const tabularLet = `let x = DeviceNetworkEvents | extend Foo = "a"; x | where Foo == "a"`
	const function = `let F=(T:(Foo:string)){T | extend Bar="a"}; F(T) | where Bar=="a"`
	const join = `T | join (U | where X == 1) on K`

	fixtures := []struct {
		name  string
		query string
	}{
		{"direct table", `T | where X == 1`},
		{"tabular let reference", tabularLet},
		{"function invocation", function},
		{"join child", join},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			result := ExtractConditions(fixture.query)
			if len(result.Errors) != 0 || result.Dataflow == nil {
				t.Fatalf("frozen query did not yield root flow: errors=%v result=%+v", result.Errors, result)
			}
			before, err := json.Marshal(result)
			if err != nil {
				t.Fatalf("snapshot valid fixture: %v", err)
			}
			if err := ValidateDataflow(result); err != nil {
				t.Fatalf("valid public result rejected: %v", err)
			}
			after, err := json.Marshal(result)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("validation mutated the supplied parse result")
			}
		})
	}

	publicExtractors := map[string]func() *ParseResult{
		"ordinary":             func() *ParseResult { return ExtractConditions(tabularLet) },
		"ordinary context":     func() *ParseResult { return ExtractConditionsContext(context.Background(), tabularLet) },
		"with declarations":    func() *ParseResult { return ExtractConditionsWithDeclarations(tabularLet) },
		"declarations context": func() *ParseResult { return ExtractConditionsWithDeclarationsContext(context.Background(), tabularLet) },
	}
	for name, extract := range publicExtractors {
		t.Run("public tabular let/"+name, func(t *testing.T) {
			result := extract()
			if len(result.Errors) != 0 || result.BindingGraph == nil || len(result.BindingGraph.Invocations) != 1 || result.Dataflow == nil || len(result.Dataflow.Scopes) == 0 {
				t.Fatalf("tabular-let fixture lacks its expected owned call: errors=%v result=%+v", result.Errors, result)
			}
			invocation := result.BindingGraph.Invocations[0]
			if invocation.Kind != "let" || invocation.Body == nil || invocation.Body.Dataflow == nil {
				t.Fatalf("tabular-let invocation owner: %+v", invocation)
			}
			foundReference := false
			for _, scope := range result.Dataflow.Scopes {
				if scope.Mode == "reference" {
					foundReference = scope.InvocationID == invocation.ID && scope.Target != nil && scope.Target.QueryPath == "/binding_graph/invocations/0/body" && scope.Target.ScopeID == invocation.Body.Dataflow.OutputScopeID
				}
			}
			if !foundReference {
				t.Fatalf("tabular-let output reference shape: scopes=%+v invocation=%+v", result.Dataflow.Scopes, invocation)
			}
			if err := ValidateDataflow(result); err != nil {
				t.Fatalf("public projected result rejected: %v", err)
			}
		})
	}

	t.Run("sourceAbort text remains stable", func(t *testing.T) {
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			sourceAbort("fixture reason")
		}()
		if got := parseFailure(recovered).Error(); got != "dataflow source unavailable: fixture reason" {
			t.Fatalf("sourceAbort diagnostic changed: %q", got)
		}
	})
}

func TestValidateDataflowIncompleteGraphIsIntegrityOnly(t *testing.T) {
	result := ExtractConditions(`T | where X == 1`)
	if result.Dataflow == nil {
		t.Fatal("missing fixture flow")
	}
	result.Dataflow.Complete = false
	if err := ValidateDataflow(result); err != nil {
		t.Fatalf("consistent incomplete graph is valid for integrity: %v", err)
	}
}

func TestValidateDataflowRejectsMissingRootFlow(t *testing.T) {
	for name, result := range map[string]*ParseResult{
		"nil result":         nil,
		"missing root flow":  {Conditions: []Condition{}},
		"binding graph only": {BindingGraph: &QueryBindingGraph{}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateDataflow(result); !errors.Is(err, ErrInvalidDataflow) {
				t.Fatalf("got %v, want ErrInvalidDataflow", err)
			}
		})
	}
}

func TestValidateDataflowRejectsIndependentMalformedInvocationMutations(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ParseResult)
	}{
		{"missing target", func(r *ParseResult) { r.Dataflow.Scopes[1].Target = nil }},
		{"target on non-reference", func(r *ParseResult) { r.Dataflow.Scopes[0].Target = &ScopeReference{QueryPath: "/", ScopeID: "s0"} }},
		{"bad canonical path", func(r *ParseResult) { r.Dataflow.Scopes[1].Target.QueryPath = "/binding_graph/invocations/00/body" }},
		{"missing target scope", func(r *ParseResult) { r.Dataflow.Scopes[1].Target.ScopeID = "missing" }},
		{"non-output target scope", func(r *ParseResult) {
			body := r.BindingGraph.Invocations[0].Body
			body.Dataflow.Scopes = append(body.Dataflow.Scopes, FieldScope{ID: "s1", Mode: "input"})
			r.Dataflow.Scopes[1].Target.ScopeID = "s1"
		}},
		{"unknown invocation", func(r *ParseResult) { r.Dataflow.Scopes[1].InvocationID = "missing" }},
		{"wrong parent owner", func(r *ParseResult) { r.BindingGraph.Invocations[0].ParentID = "missing" }},
		{"wrong body owner with colliding local scope ID", func(r *ParseResult) {
			r.Dataflow.Scopes[1].Target.QueryPath = "/binding_graph/invocations/0/arguments/0/query"
		}},
		{"reused result pointer", func(r *ParseResult) {
			r.BindingGraph.Invocations[0].Arguments[0].Query = r.BindingGraph.Invocations[0].Body
		}},
		{"cyclic result pointer", func(r *ParseResult) { r.BindingGraph.Invocations[0].Body = r }},
		{"duplicate declaration identity", func(r *ParseResult) {
			r.BindingGraph.Declarations = append(r.BindingGraph.Declarations, r.BindingGraph.Declarations[0])
		}},
		{"duplicate environment identity", func(r *ParseResult) {
			r.BindingGraph.Environments = append(r.BindingGraph.Environments, r.BindingGraph.Environments[0])
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := constructedInvocationGraph()
			test.mutate(result)
			before, snapshotErr := json.Marshal(result)
			if snapshotErr != nil && test.name != "cyclic result pointer" {
				t.Fatalf("snapshot malformed fixture: %v", snapshotErr)
			}
			if err := ValidateDataflow(result); !errors.Is(err, ErrInvalidDataflow) {
				t.Fatalf("got %v, want ErrInvalidDataflow", err)
			}
			if test.name == "cyclic result pointer" {
				if result.BindingGraph.Invocations[0].Body != result {
					t.Fatal("failed validation changed the cyclic body pointer")
				}
				return
			}
			after, err := json.Marshal(result)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("failed validation mutated the supplied parse result")
			}
		})
	}
}

func TestValidateDataflowContextAndBudgetFailuresAreNotInvalid(t *testing.T) {
	result := ExtractConditions(`T | where X == 1`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ValidateDataflowContext(ctx, result); !errors.Is(err, context.Canceled) || errors.Is(err, ErrInvalidDataflow) {
		t.Fatalf("canceled context classification: %v", err)
	}

	budget, stop := newParseBudget(context.Background(), parseLimits{maxWork: 1})
	defer stop()
	if err := validateDataflowWithBudget(result, budget); err == nil || errors.Is(err, ErrInvalidDataflow) || err.Error() != "parser limit exceeded: work budget" {
		t.Fatalf("low-work classification: %v", err)
	}
}
