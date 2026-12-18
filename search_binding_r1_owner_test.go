package kql

import (
	"encoding/json"
	"strings"
	"testing"
)

func searchR1RootSearches(r *ParseResult) []*SearchPredicate {
	var out []*SearchPredicate
	seen := map[*SearchPredicate]bool{}
	var visit func(*ConditionExpression)
	visit = func(e *ConditionExpression) {
		if e == nil {
			return
		}
		if e.Search != nil && !seen[e.Search] {
			seen[e.Search] = true
			out = append(out, e.Search)
		}
		for _, c := range e.Children {
			visit(c)
		}
	}
	visit(r.Expression)
	for _, e := range r.ExpressionFragments {
		visit(e)
	}
	return out
}
func searchR1ValidatedResult(t *testing.T, q string) *ParseResult {
	t.Helper()
	r := ExtractConditions(q)
	if r.BindingGraph == nil {
		t.Fatalf("public fixture has no graph: %v", r.Errors)
	}
	for _, e := range r.Errors {
		if e != "portable predicate extraction skipped let-scoped filters because their source pipeline ownership is unavailable" || !r.ExpressionIncomplete {
			t.Fatalf("unexpected public fixture error: %v", r.Errors)
		}
	}
	finalizeDataflow(r, newTestParseBudget(t))
	raw, err := json.Marshal(r)
	t.Logf("unmodified public JSON: %s", raw)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err = json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	finalizeDataflow(&decoded, newTestParseBudget(t))
	return &decoded
}
func searchR1MustReject(t *testing.T, r *ParseResult) {
	t.Helper()
	defer func() {
		v := recover()
		a, ok := v.(budgetAbort)
		if !ok || !strings.Contains(a.err.Error(), "dataflow source unavailable") {
			t.Errorf("expected structural rejection; got %T %v", v, v)
		}
	}()
	finalizeDataflow(r, newTestParseBudget(t))
}
func TestSearchBindingR1RootAncestry(t *testing.T) {
	q := `let IDs=T|where Flag=="bad"|project Key; let F=(x:long){U|where n==x}; F(1)|search Key has_any(IDs)`
	for _, mode := range []string{"foreign-runtime-environment", "missing-environment"} {
		t.Run(mode, func(t *testing.T) {
			r := searchR1ValidatedResult(t, q)
			searches := searchR1RootSearches(r)
			if len(searches) == 0 || len(searches[0].TabularInputs) != 1 {
				t.Fatal("missing fixture search link")
			}
			foreign := ""
			for _, e := range r.BindingGraph.Environments {
				if e.InvocationID != "" && e.Name == "x" {
					foreign = e.ID
					break
				}
			}
			if foreign == "" {
				t.Fatal("missing fixture runtime environment")
			}
			if mode == "missing-environment" {
				foreign = "missing"
			}
			for _, s := range searches {
				t.Logf("search environment %s -> %s", s.EnvironmentID, foreign)
				s.EnvironmentID = foreign
			}
			searchR1MustReject(t, r)
		})
	}
}
func TestSearchBindingR1ScalarAncestryControl(t *testing.T) {
	r := searchR1ValidatedResult(t, `let IDs=T|where Flag=="bad"|project Key; let F=(x:long){U|where n==x}; F(1)|where Key has_any(IDs)`)
	foreign := ""
	for _, e := range r.BindingGraph.Environments {
		if e.InvocationID != "" && e.Name == "x" {
			foreign = e.ID
			break
		}
	}
	if foreign == "" {
		t.Fatal("missing fixture runtime environment")
	}
	var visit func(*ConditionExpression)
	n := 0
	visit = func(e *ConditionExpression) {
		if e == nil {
			return
		}
		if e.Scalar != nil {
			e.Scalar.EnvironmentID = foreign
			n++
		}
		for _, c := range e.Children {
			visit(c)
		}
	}
	visit(r.Expression)
	for _, e := range r.ExpressionFragments {
		visit(e)
	}
	if n == 0 {
		t.Fatal("missing fixture scalar")
	}
	searchR1MustReject(t, r)
}
func TestSearchBindingR1NestedRole(t *testing.T) {
	q := `let IDs=T|where Flag=="bad"|project Key; search in (U) Key has_any(IDs) or Other(Key has_any(IDs))`
	r := searchR1ValidatedResult(t, q)
	searches := searchR1RootSearches(r)
	if len(searches) == 0 || len(searches[0].TabularInputs) != 1 {
		t.Fatalf("missing single direct fixture link: %#v", searches)
	}
	id := searches[0].TabularInputs[0].InvocationID
	start := strings.LastIndex(q, "IDs")
	for i := range r.BindingGraph.Invocations {
		v := &r.BindingGraph.Invocations[i]
		if v.ID == id {
			t.Logf("operand span %+v -> %d:%d", v.SourceSpan, start, start+3)
			v.SourceSpan = AuthoredSourceSpan{StartByte: start, EndByte: start + 3}
		}
	}
	searchR1MustReject(t, r)
}
func TestSearchBindingR1SiblingAncestry(t *testing.T) {
	q := `let IDs=T|where Flag=="bad"|project Key; let F=(x:long){search in (U) Key has_any(IDs)}; union (F(1)), (F(2))`
	r := searchR1ValidatedResult(t, q)
	var children []*ParseResult
	var envs []string
	for _, v := range r.BindingGraph.Invocations {
		if v.Kind == "function" && v.Body != nil && len(searchR1RootSearches(v.Body)) > 0 {
			children = append(children, v.Body)
			envs = append(envs, searchR1RootSearches(v.Body)[0].EnvironmentID)
		}
	}
	if len(children) != 2 || envs[0] == envs[1] {
		t.Fatalf("missing distinct child runtime environments: %v", envs)
	}
	for _, s := range searchR1RootSearches(children[0]) {
		t.Logf("child search environment %s -> sibling %s", s.EnvironmentID, envs[1])
		s.EnvironmentID = envs[1]
	}
	searchR1MustReject(t, r)
}
