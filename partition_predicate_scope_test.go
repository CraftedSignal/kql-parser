package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPartitionPredicatesAreRetainedInTheirStageScope(t *testing.T) {
	query := "T | where Pre == 1 | partition hint.strategy=native by K (where X == 1 or not (Y == 2) | summarize count()) | where Post == 3"
	parsed := ExtractConditions(query)
	if len(parsed.Errors) != 0 || !parsed.ExpressionIncomplete || parsed.Expression != nil {
		t.Fatalf("root extraction errors=%v incomplete=%t expression=%+v", parsed.Errors, parsed.ExpressionIncomplete, parsed.Expression)
	}
	if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, []string{"Pre", "Post"}) {
		t.Fatalf("root conditions=%q; partition-local predicates must not leak", got)
	}
	if parsed.Dataflow == nil || parsed.Dataflow.Complete {
		t.Fatalf("partition should keep dataflow opaque: %+v", parsed.Dataflow)
	}
	var stage *DataflowStage
	for i := range parsed.Dataflow.Stages {
		if parsed.Dataflow.Stages[i].Command == "partition" {
			stage = &parsed.Dataflow.Stages[i]
		}
	}
	if stage == nil || stage.Effect != "opaque" {
		t.Fatalf("partition stage = %+v", stage)
	}
	if len(parsed.PartitionPredicateScopes) != 1 {
		t.Fatalf("partition predicate scopes = %+v", parsed.PartitionPredicateScopes)
	}
	scope := parsed.PartitionPredicateScopes[0]
	if scope.StageID != stage.ID || !reflect.DeepEqual(conditionFields(scope.Conditions), []string{"X", "Y"}) || scope.Expression == nil || scope.ExpressionIncomplete {
		t.Fatalf("partition scope = %+v", scope)
	}
	if !scope.Conditions[1].Negated || scope.Expression.Operator != BooleanOr {
		t.Fatalf("partition scope lost Boolean structure: conditions=%+v expression=%+v", scope.Conditions, scope.Expression)
	}
	if scope.SourceSpan.EndByte <= scope.SourceSpan.StartByte || scope.BodySpan.EndByte <= scope.BodySpan.StartByte || query[scope.SourceSpan.StartByte:scope.SourceSpan.EndByte] != stage.Source {
		t.Fatalf("partition authored spans do not match the parent stage: scope=%+v stage=%+v", scope, stage)
	}
	if !strings.Contains(query[scope.BodySpan.StartByte:scope.BodySpan.EndByte], "where X == 1") {
		t.Fatalf("body span does not identify the authored body: %q", query[scope.BodySpan.StartByte:scope.BodySpan.EndByte])
	}
	if len(scope.Pipelines) != 1 || scope.Pipelines[0].Source != "" {
		t.Fatalf("local pipeline must hide the synthetic parser source: %+v", scope.Pipelines)
	}
	for _, condition := range scope.Conditions {
		if condition.StageID != "" || condition.InputScopeID != "" || condition.FieldBinding != nil {
			t.Fatalf("child field provenance leaked into public scope: %+v", condition)
		}
	}

	semantic := AnalyzeQuery(query)
	if len(semantic.PartitionPredicateScopes) != 1 || semantic.PartitionPredicateScopes[0].StageID != scope.StageID || semantic.PartitionPredicateScopes[0].Expression == nil {
		t.Fatalf("semantic partition scopes = %+v", semantic.PartitionPredicateScopes)
	}
	parsedJSON, err := json.Marshal(parsed)
	if err != nil || !strings.Contains(string(parsedJSON), `"partition_predicate_scopes"`) || strings.Contains(string(parsedJSON), `__kql_partition_scope_source__`) {
		t.Fatalf("parse JSON leaked/missed scope: %s err=%v", parsedJSON, err)
	}
	semanticJSON, err := json.Marshal(semantic)
	if err != nil || !strings.Contains(string(semanticJSON), `"partition_predicate_scopes"`) || strings.Contains(string(semanticJSON), `__kql_partition_scope_source__`) {
		t.Fatalf("semantic JSON leaked/missed scope: %s err=%v", semanticJSON, err)
	}
}

func TestPartitionPredicateScopesKeepLocalOrderAndDistinctStages(t *testing.T) {
	queries := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "filters around summarize", query: "T | partition by K (where A == 1 | summarize count() | where count_ > 2)", want: []string{"A", "count_"}},
		{name: "search body", query: "T | partition by K (search \"needle\")", want: []string{}},
		{name: "unicode and comments", query: "T | partition by K (// before\n where X == \"é\" /* after */)", want: []string{"X"}},
	}
	for _, tt := range queries {
		t.Run(tt.name, func(t *testing.T) {
			parsed := ExtractConditions(tt.query)
			if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 1 {
				t.Fatalf("scopes=%+v errors=%v", parsed.PartitionPredicateScopes, parsed.Errors)
			}
			scope := parsed.PartitionPredicateScopes[0]
			if got := conditionFields(scope.Conditions); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("local fields=%q want=%q scope=%+v", got, tt.want, scope)
			}
			if tt.name == "search body" && (!scope.ExpressionIncomplete || len(scope.Warnings) == 0) {
				t.Fatalf("partially represented search must be explicitly incomplete: %+v", scope)
			}
			if tt.name == "filters around summarize" && (scope.Conditions[0].PipeStage >= scope.Conditions[1].PipeStage || len(scope.Pipelines) != 1) {
				t.Fatalf("local filter ordering was lost: %+v", scope)
			}
			if tt.name == "unicode and comments" && tt.query[scope.BodySpan.StartByte:scope.BodySpan.EndByte] != "// before\n where X == \"é\" /* after */" {
				t.Fatalf("unicode body span = %q", tt.query[scope.BodySpan.StartByte:scope.BodySpan.EndByte])
			}
		})
	}

	query := "T | partition by K (where X == 1) | partition by Q (where X == 1)"
	parsed := ExtractConditions(query)
	if len(parsed.PartitionPredicateScopes) != 2 {
		t.Fatalf("same predicates in separate scopes were merged: %+v", parsed.PartitionPredicateScopes)
	}
	left, right := parsed.PartitionPredicateScopes[0], parsed.PartitionPredicateScopes[1]
	if left.StageID == right.StageID || conditionFields(left.Conditions)[0] != conditionFields(right.Conditions)[0] || left.SourceSpan == right.SourceSpan {
		t.Fatalf("partition scopes do not retain distinct ownership: %+v", parsed.PartitionPredicateScopes)
	}
}

func TestPartitionSearchIsPreservedAsAnIncompleteLocalFragment(t *testing.T) {
	queries := []struct {
		query       string
		rootFields  []string
		localFields []string
	}{
		{query: `T | partition by K (search "needle")`, rootFields: []string{}, localFields: []string{}},
		{
			query:       `T | where Pre == 1 | partition by K (where X == 1 | search "needle" | where Y == 2) | where Post == 3`,
			rootFields:  []string{"Pre", "Post"},
			localFields: []string{"X", "Y"},
		},
	}
	for _, tt := range queries {
		t.Run(tt.query, func(t *testing.T) {
			parsed := ExtractConditions(tt.query)
			if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 1 {
				t.Fatalf("parsed errors=%v scopes=%+v", parsed.Errors, parsed.PartitionPredicateScopes)
			}
			if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, tt.rootFields) {
				t.Fatalf("root fields=%q want=%q", got, tt.rootFields)
			}
			scope := parsed.PartitionPredicateScopes[0]
			if !scope.ExpressionIncomplete || len(scope.ExpressionFragments) == 0 {
				t.Fatalf("search scope needs incomplete local fragments: %+v", scope)
			}
			if got := conditionFields(scope.Conditions); !reflect.DeepEqual(got, tt.localFields) {
				t.Fatalf("local fields=%q want=%q", got, tt.localFields)
			}
			var searches int
			for _, fragment := range scope.ExpressionFragments {
				searches += len(searchLeaves(fragment))
			}
			if searches != 1 {
				t.Fatalf("local search predicate count=%d fragments=%+v", searches, scope.ExpressionFragments)
			}

			semantic := AnalyzeQuery(tt.query)
			if len(semantic.Errors) != 0 || len(semantic.PartitionPredicateScopes) != 1 || !semantic.PartitionPredicateScopes[0].ExpressionIncomplete {
				t.Fatalf("semantic errors=%v scopes=%+v", semantic.Errors, semantic.PartitionPredicateScopes)
			}
			var semanticSearches int
			for _, fragment := range semantic.PartitionPredicateScopes[0].ExpressionFragments {
				semanticSearches += len(semanticSearchLeaves(fragment))
			}
			if semanticSearches != 1 {
				t.Fatalf("semantic local search predicate count=%d fragments=%+v", semanticSearches, semantic.PartitionPredicateScopes[0].ExpressionFragments)
			}
			for name, model := range map[string]any{"parse": parsed, "semantic": semantic} {
				data, err := json.Marshal(model)
				if err != nil || !strings.Contains(string(data), `"operator":"search"`) || strings.Contains(string(data), `__kql_partition_scope_source__`) {
					t.Fatalf("%s search JSON=%s err=%v", name, data, err)
				}
			}
		})
	}
}

func TestPartitionScopesScrubChildBindingsAndKeepLiteralMembership(t *testing.T) {
	queries := []string{
		"T | partition by K (where X == Y)",
		"T | partition by K (where X in (\"A\", \"B\"))",
		"T | partition by K (where X in~ (\"A\", \"B\"))",
		"T | partition by K (where X == dynamic({\"A\": 1}))",
		"T | partition by K (where tobool(X))",
		"T | partition by K (where long(1 + 2) == X)",
	}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			parsed := ExtractConditions(query)
			if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 1 {
				t.Fatalf("parsed errors=%v scopes=%+v", parsed.Errors, parsed.PartitionPredicateScopes)
			}
			scope := parsed.PartitionPredicateScopes[0]
			for _, condition := range scope.Conditions {
				if condition.StageID != "" || condition.InputScopeID != "" || condition.FieldBinding != nil {
					t.Errorf("condition leaked child provenance: %+v", condition)
				}
				assertOperandHasNoFieldBinding(t, condition.RHS)
			}
			assertExpressionHasNoChildProvenance(t, scope.Expression)
			for _, fragment := range scope.ExpressionFragments {
				assertExpressionHasNoChildProvenance(t, fragment)
			}
			semantic := AnalyzeQuery(query)
			if len(semantic.Errors) != 0 || len(semantic.PartitionPredicateScopes) != 1 {
				t.Fatalf("semantic errors=%v scopes=%+v", semantic.Errors, semantic.PartitionPredicateScopes)
			}
			assertSemanticExpressionHasNoChildProvenance(t, semantic.PartitionPredicateScopes[0].Expression)
			for _, fragment := range semantic.PartitionPredicateScopes[0].ExpressionFragments {
				assertSemanticExpressionHasNoChildProvenance(t, fragment)
			}
		})
	}

	unsupported := ExtractConditions("T | partition by K (where X in (U | where Y == 1))")
	if len(unsupported.PartitionPredicateScopes) != 0 || !unsupported.ExpressionIncomplete {
		t.Fatalf("tabular membership subquery must remain unsupported: %+v", unsupported)
	}
	semantic := AnalyzeQuery("T | partition by K (where X in (U | where Y == 1))")
	if len(semantic.Errors) != 0 || len(semantic.PartitionPredicateScopes) != 0 || !semantic.ExpressionIncomplete {
		t.Fatalf("semantic tabular membership subquery should be incomplete without a fatal error: %+v", semantic)
	}
}

func assertOperandHasNoFieldBinding(t *testing.T, operand *Operand) {
	t.Helper()
	if operand == nil {
		return
	}
	if operand.FieldBinding != nil {
		t.Errorf("operand leaked child field binding: %+v", operand.FieldBinding)
	}
	for i := range operand.Items {
		assertOperandHasNoFieldBinding(t, &operand.Items[i])
	}
}

func assertExpressionHasNoChildProvenance(t *testing.T, expression *ConditionExpression) {
	t.Helper()
	if expression == nil {
		return
	}
	if expression.Search != nil && (expression.Search.StageID != "" || expression.Search.InputScopeID != "") {
		t.Errorf("search expression leaked child provenance: %+v", expression.Search)
	}
	if expression.Scalar != nil && (expression.Scalar.StageID != "" || expression.Scalar.InputScopeID != "") {
		t.Errorf("scalar expression leaked child provenance: %+v", expression.Scalar)
	}
	for _, child := range expression.Children {
		assertExpressionHasNoChildProvenance(t, child)
	}
}

func assertSemanticExpressionHasNoChildProvenance(t *testing.T, expression *SemanticExpression) {
	t.Helper()
	if expression == nil {
		return
	}
	if expression.Search != nil && (expression.Search.StageID != "" || expression.Search.InputScopeID != "") {
		t.Errorf("semantic search leaked child provenance: %+v", expression.Search)
	}
	if expression.Scalar != nil && (expression.Scalar.StageID != "" || expression.Scalar.InputScopeID != "") {
		t.Errorf("semantic scalar leaked child provenance: %+v", expression.Scalar)
	}
	if expression.Condition != nil {
		if expression.Condition.StageID != "" || expression.Condition.InputScopeID != "" || expression.Condition.FieldBinding != nil {
			t.Errorf("semantic condition leaked child provenance: %+v", expression.Condition)
		}
		assertOperandHasNoFieldBinding(t, expression.Condition.RHS)
	}
	for _, child := range expression.Children {
		assertSemanticExpressionHasNoChildProvenance(t, child)
	}
}

func TestPartitionScopesWhitespaceDoNotExhaustSharedWork(t *testing.T) {
	query := "T | partition by K (where X == 1" + strings.Repeat(" ", 40_000) + ")"
	parsed := ExtractConditions(query)
	if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 1 {
		t.Fatalf("large whitespace query errors=%v scopes=%+v", parsed.Errors, parsed.PartitionPredicateScopes)
	}
}

func TestPartitionMembershipAllowsOnlyDocumentedScalarStringCalls(t *testing.T) {
	valid := []string{
		`T | partition by K (where X in (tolower("A")))`,
		`T | partition by K (where X in~ (toupper("A"), tolower(toupper("B"))))`,
		`T | partition by K (where X in ("A", tolower("B")))`,
	}
	for _, query := range valid {
		t.Run(query, func(t *testing.T) {
			parsed := ExtractConditions(query)
			if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 1 {
				t.Fatalf("parse errors=%v scopes=%+v", parsed.Errors, parsed.PartitionPredicateScopes)
			}
			if !parsed.ExpressionIncomplete || parsed.Expression != nil || parsed.Dataflow == nil || parsed.Dataflow.Complete {
				t.Fatalf("partition root must remain incomplete and opaque: %+v", parsed)
			}
			scope := parsed.PartitionPredicateScopes[0]
			parseScalars := scalarLeaves(scope.Expression)
			if scope.ExpressionIncomplete || len(parseScalars) == 0 {
				t.Fatalf("scalar membership should be retained as a complete local opaque scalar: %+v", scope)
			}
			for _, scalar := range parseScalars {
				if !strings.Contains(scalar.Text, "tolower") && !strings.Contains(scalar.Text, "toupper") {
					t.Errorf("scalar source text was lost: %+v", scalar)
				}
				if scalar.StageID != "" || scalar.InputScopeID != "" {
					t.Errorf("scalar leaked child stage/scope: %+v", scalar)
				}
			}
			semantic := AnalyzeQuery(query)
			if len(semantic.Errors) != 0 || len(semantic.PartitionPredicateScopes) != 1 || semantic.PartitionPredicateScopes[0].ExpressionIncomplete {
				t.Fatalf("semantic errors=%v scopes=%+v", semantic.Errors, semantic.PartitionPredicateScopes)
			}
			semanticScalars := semanticScalarLeaves(semantic.PartitionPredicateScopes[0].Expression)
			if len(scalarLeaves(scope.Expression)) != len(semanticScalars) {
				t.Fatalf("semantic scalar predicates differ: parse=%+v semantic=%+v", scope.Expression, semantic.PartitionPredicateScopes[0].Expression)
			}
			for _, scalar := range semanticScalars {
				if !strings.Contains(scalar.Text, "tolower") && !strings.Contains(scalar.Text, "toupper") {
					t.Errorf("semantic scalar source text was lost: %+v", scalar)
				}
				if scalar.StageID != "" || scalar.InputScopeID != "" {
					t.Errorf("semantic scalar leaked child stage/scope: %+v", scalar)
				}
			}
			for name, model := range map[string]any{"parse": parsed, "semantic": semantic} {
				data, err := json.Marshal(model)
				if err != nil || strings.Contains(string(data), `__kql_partition_scope_source__`) {
					t.Fatalf("%s JSON=%s err=%v", name, data, err)
				}
				if !strings.Contains(string(data), "tolower") && !strings.Contains(string(data), "toupper") {
					t.Fatalf("%s JSON lost scalar function text: %s", name, data)
				}
			}
		})
	}

	unsupported := []string{
		`T | partition by K (where X in (mystery("A")))`,
		`T | partition by K (where X in (ToLower("A")))`,
		`T | partition by K (where X in (obj.tolower("A")))`,
		`T | partition by K (where X in (tolower(Y)))`,
		`T | partition by K (where X in (tolower(-1)))`,
		`T | partition by K (where X in (tolower(1)))`,
		`T | partition by K (where X in (tolower("A" + "B")))`,
		`T | partition by K (where X in (tolower(U | project Y)))`,
	}
	for _, query := range unsupported {
		t.Run("unsupported/"+query, func(t *testing.T) {
			parsed := ExtractConditions(query)
			if len(parsed.Errors) != 0 || len(parsed.PartitionPredicateScopes) != 0 || !parsed.ExpressionIncomplete || parsed.Expression != nil {
				t.Fatalf("unsupported scalar shape must fail closed: %+v", parsed)
			}
			semantic := AnalyzeQuery(query)
			if len(semantic.Errors) != 0 || len(semantic.PartitionPredicateScopes) != 0 || !semantic.ExpressionIncomplete || semantic.Expression != nil {
				t.Fatalf("semantic unsupported scalar shape must fail closed: %+v", semantic)
			}
		})
	}

	shadowed := `let tolower = (s:string) { s }; T | partition by K (where X in (tolower("A")))`
	parsed := ExtractConditions(shadowed)
	if len(parsed.Errors) != 0 || !parsed.ExpressionIncomplete || parsed.Expression != nil {
		t.Fatalf("same-name let binding must conservatively disable builtin recognition: %+v", parsed)
	}
	for _, scope := range parsed.PartitionPredicateScopes {
		if !scope.LetContextIncomplete || len(scope.Conditions) != 0 || scope.Expression != nil {
			t.Fatalf("shadowed builtin must not produce interpreted predicates: %+v", scope)
		}
	}
	semantic := AnalyzeQuery(shadowed)
	if len(semantic.Errors) != 0 || !semantic.ExpressionIncomplete || semantic.Expression != nil {
		t.Fatalf("semantic same-name binding must remain incomplete: %+v", semantic)
	}
	for _, scope := range semantic.PartitionPredicateScopes {
		if !scope.LetContextIncomplete || len(scope.Conditions) != 0 || scope.Expression != nil {
			t.Fatalf("semantic shadowed builtin must not produce interpreted predicates: %+v", scope)
		}
	}
}

func semanticScalarLeaves(expression *SemanticExpression) []*ScalarPredicate {
	if expression == nil {
		return nil
	}
	if expression.Operator == BooleanScalar {
		return []*ScalarPredicate{expression.Scalar}
	}
	var result []*ScalarPredicate
	for _, child := range expression.Children {
		result = append(result, semanticScalarLeaves(child)...)
	}
	return result
}

func semanticSearchLeaves(expression *SemanticExpression) []*SearchPredicate {
	if expression == nil {
		return nil
	}
	if expression.Operator == BooleanSearch {
		return []*SearchPredicate{expression.Search}
	}
	var result []*SearchPredicate
	for _, child := range expression.Children {
		result = append(result, semanticSearchLeaves(child)...)
	}
	return result
}

func TestPartitionPredicateScopeSkipsUnsupportedAndUnusedBodies(t *testing.T) {
	for _, query := range []string{
		"T | partition by K (summarize count())",
		"T | partition by K (where X == 1",
		"T | partition by K (union (T | where X == 1), U)",
		"T | partition by K ((T | where X == 1))",
		"let A = T | partition by K (where X == 1); Events",
		"let A = T | partition by K (where X == 1); A",
	} {
		parsed := ExtractConditions(query)
		semantic := AnalyzeQuery(query)
		if len(parsed.PartitionPredicateScopes) != 0 || len(semantic.PartitionPredicateScopes) != 0 {
			t.Errorf("unsupported or unused body produced candidates for %q: parsed=%+v semantic=%+v", query, parsed.PartitionPredicateScopes, semantic.PartitionPredicateScopes)
		}
	}
}

func TestPartitionPredicateScopeHonorsSharedBudgetAndCancellation(t *testing.T) {
	query := `T | partition by K (where X in (tolower("A")))`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(ctx, query); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("canceled extraction = %+v", got)
	}
	if got := AnalyzeQueryContext(ctx, query); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("canceled analysis = %+v", got)
	}
	limits := defaultParseLimits()
	limits.maxWork = 800
	if got := extractConditionsContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("budgeted extraction = %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("budgeted analysis = %+v", got)
	}
	limits = defaultParseLimits()
	limits.maxOutputItems = 1
	if got := extractConditionsContext(context.Background(), query, limits); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("output-capped extraction = %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); len(got.Errors) == 0 || len(got.PartitionPredicateScopes) != 0 {
		t.Fatalf("output-capped analysis = %+v", got)
	}
}
