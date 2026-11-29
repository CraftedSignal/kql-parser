package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPortableFallbackDoesNotPromoteUnusedLetFilters(t *testing.T) {
	query := `let A = (T | where X == 1 | project X); B | extend Z=1 | where Z == 2`

	result := ExtractConditions(query)
	if len(result.Conditions) != 1 || result.Conditions[0].Field != "Z" || !result.Conditions[0].IsComputed {
		t.Fatalf("conditions include out-of-scope let predicate: %+v", result.Conditions)
	}
	if result.Expression == nil || len(scalarLeaves(result.Expression)) != 0 {
		t.Fatalf("expression should retain only the root computed condition: %+v", result.Expression)
	}
	if strings.Contains(strings.Join(result.Errors, " "), portablePredicateExtractionNote) {
		t.Fatalf("unused let predicate should not be reported as a root fallback: %v", result.Errors)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Conditions) != 1 || decoded.Conditions[0].Field != "Z" {
		t.Fatalf("JSON introduced a let predicate: %+v", decoded.Conditions)
	}

	semantic := AnalyzeQuery(query)
	if len(semantic.Conditions) != 1 || semantic.Conditions[0].Field != "Z" || !semantic.Conditions[0].IsComputed {
		t.Fatalf("semantic conditions include out-of-scope let predicate: %+v", semantic.Conditions)
	}
	if semantic.Expression == nil || len(semantic.Expression.Children) != 0 && len(semantic.Expression.Children) != 1 {
		t.Fatalf("semantic expression contains non-root let condition: %+v", semantic.Expression)
	}
	if semantic.Conditions[0].StageID == "" || semantic.Conditions[0].InputScopeID == "" {
		t.Fatalf("root computed condition lost provenance: %+v", semantic.Conditions[0])
	}
}

func TestPortableFallbackKeepsRootJoinUnionAndDynamicListPredicates(t *testing.T) {
	tests := []struct {
		name  string
		query string
		field string
		value string
		scope string
	}{
		{"root filter with dynamic list", `let IOC = dynamic(["a", "b"]); B | where X in (IOC)`, "X", "a", "root"},
		{"join child filter", `let A = (T | where X == 1); B | join (C | where Y == 2) on Id`, "Y", "2", "join"},
		{"union root filter", `let A = (T | where X == 1); union A, B | where Z == 3`, "Z", "3", "root"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			found := false
			conditions := result.Conditions
			if tc.scope == "join" {
				if len(result.Joins) == 0 || result.Joins[0].Subsearch == nil {
					t.Fatalf("join child scope missing: %+v", result.Joins)
				}
				conditions = result.Joins[0].Subsearch.Conditions
			}
			for _, condition := range conditions {
				if condition.Field == tc.field && (condition.Value == tc.value || containsString(condition.Alternatives, tc.value)) {
					found = true
				}
			}
			if !found {
				t.Fatalf("root/join/union predicate was dropped: %+v errors=%v", result.Conditions, result.Errors)
			}
		})
	}
}

func TestPortableFallbackKeepsNestedJoinFiltersOutOfRootExpression(t *testing.T) {
	query := `B | extend Z=1 | where Z == 2 | join (T | where X == 1 | project K) on K`
	result := ExtractConditions(query)
	if len(result.Conditions) != 1 || result.Conditions[0].Field != "Z" || !result.Conditions[0].IsComputed {
		t.Fatalf("nested join predicate leaked into root conditions: %+v", result.Conditions)
	}
	if len(result.Joins) != 1 || result.Joins[0].Subsearch == nil || len(result.Joins[0].Subsearch.Conditions) != 1 || result.Joins[0].Subsearch.Conditions[0].Field != "X" {
		t.Fatalf("nested join predicate lost its child scope: %+v", result.Joins)
	}

	semantic := AnalyzeQuery(query)
	if len(semantic.Conditions) != 1 || semantic.Conditions[0].Field != "Z" || len(semantic.Joins) != 1 || semantic.Joins[0].Subquery == nil || len(semantic.Joins[0].Subquery.Conditions) != 1 || semantic.Joins[0].Subquery.Conditions[0].Field != "X" {
		t.Fatalf("semantic join/root scoping changed: %+v", semantic)
	}
}

func TestPortableFallbackPreservesNativeUnionBranchOwnership(t *testing.T) {
	query := `union (T | where X == 1), (U | where Y == 2) | extend Z=1 | where Z == 3`
	result := ExtractConditions(query)
	if len(result.Conditions) != 3 {
		t.Fatalf("native union predicates changed: %+v", result.Conditions)
	}
	for _, field := range []string{"X", "Y", "Z"} {
		found := false
		for _, condition := range result.Conditions {
			if condition.Field == field && condition.StageID != "" && condition.InputScopeID != "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("union field %s lost native provenance: %+v", field, result.Conditions)
		}
	}
}

func TestReferencedLetFallbackIsUnownedAndDiagnosed(t *testing.T) {
	query := `let A = (T | where X == 1 | project X); A | extend Z=1 | where Z == 2`
	result := ExtractConditions(query)
	if len(result.Conditions) != 2 || result.Conditions[0].Field != "Z" || result.Conditions[1].Field != "X" {
		t.Fatalf("expected root filter plus scoped let candidate: %+v", result.Conditions)
	}
	letPredicate := result.Conditions[1]
	if letPredicate.Pipeline != -1 || letPredicate.StageID != "" || letPredicate.InputScopeID != "" {
		t.Fatalf("let predicate was assigned invented root ownership: %+v", letPredicate)
	}
	if result.Expression == nil || !containsString(result.Errors, portableLetPredicateScopeNote) {
		t.Fatalf("missing scoped uncertainty for let predicate: expression=%+v errors=%v", result.Expression, result.Errors)
	}
	if len(scalarLeaves(result.Expression)) != 0 {
		t.Fatalf("fallback let predicate was fabricated as scalar root expression: %+v", result.Expression)
	}
	if referencedConditionIndexes(result.Expression)[1] {
		t.Fatalf("root expression references unowned let candidate: %+v", result.Expression)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !containsString(decoded.Errors, portableLetPredicateScopeNote) || decoded.Conditions[1].Pipeline != -1 {
		t.Fatalf("JSON dropped scope uncertainty or unowned marker: %+v", decoded)
	}

	semantic := AnalyzeQuery(query)
	semanticFields := semanticExpressionFields(semantic.Expression)
	if !containsString(semantic.Errors, portableLetPredicateScopeNote) || len(semantic.Conditions) != 2 || !semanticFields["Z"] || semanticFields["X"] {
		t.Fatalf("semantic API did not preserve explicit uncertainty: %+v", semantic)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(canceled, query); len(got.Errors) == 0 {
		t.Fatalf("canceled fallback continued without a diagnostic: %+v", got)
	}
}

func TestPortableFallbackTracksReferencedLetsThroughJoinAndChains(t *testing.T) {
	tests := []struct {
		name   string
		query  string
		fields []string
	}{
		{
			name:   "join source",
			query:  `let A=(T|where X==1|project K); B|extend Z=1|where Z==2|join (A) on K`,
			fields: []string{"X"},
		},
		{
			name:   "transitive let chain",
			query:  `let A=(T|where X==1|project K); let C=(A|where Y==2|project K); C|extend Z=1|where Z==3`,
			fields: []string{"X", "Y"},
		},
		{
			name:   "union branch source",
			query:  `let A=(T|where X==1|project K); union A, B|extend Z=1|where Z==3`,
			fields: []string{"X"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			got := make(map[string]Condition)
			for _, condition := range result.Conditions {
				got[condition.Field] = condition
			}
			for _, field := range tc.fields {
				condition, ok := got[field]
				if !ok || condition.Pipeline != -1 || condition.StageID != "" || condition.InputScopeID != "" {
					t.Fatalf("reachable let predicate %s missing or falsely owned: %+v errors=%v", field, result.Conditions, result.Errors)
				}
			}
			if !containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("reachable let predicates need explicit scope uncertainty: %+v", result.Errors)
			}
			if root, ok := got["Z"]; !ok || root.Pipeline != 0 || root.StageID == "" || root.InputScopeID == "" {
				t.Fatalf("native root predicate lost its authored provenance: %+v", result.Conditions)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var decoded ParseResult
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if !containsString(decoded.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("JSON dropped let ownership uncertainty: %+v", decoded)
			}
			semantic := AnalyzeQuery(tc.query)
			if !containsString(semantic.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("semantic API dropped let ownership uncertainty: %+v", semantic)
			}
			if _, hasRootLetLeaf := got[tc.fields[0]]; !hasRootLetLeaf {
				t.Fatalf("expected reachable candidate to remain visible: %+v", result.Conditions)
			}
		})
	}
}

func TestPortableFallbackMatchesQuotedLetNamesExactly(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"single quoted identifier", `let ['A']=(T|where X==1|project X); ['A']|extend Z=1|where Z==2`},
		{"quoted identifier with space", `let ['my A']=(T|where X==1|project X); ['my A']|extend Z=1|where Z==2`},
		{"double quoted identifier with unicode", `let ["mí A"]=(T|where X==1|project X); ["mí A"]|extend Z=1|where Z==2`},
		{"escaped quoted identifier", `let ['A''B']=(T|where X==1|project X); ['A''B']|extend Z=1|where Z==2`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			if !containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("quoted reachable let was silently lost: conditions=%+v errors=%v", result.Conditions, result.Errors)
			}
			found := false
			for _, condition := range result.Conditions {
				if condition.Field == "X" && condition.Pipeline == -1 {
					found = true
				}
			}
			if !found {
				t.Fatalf("quoted reachable predicate missing: %+v", result.Conditions)
			}
		})
	}
}

func TestPortableFallbackDoesNotFoldCaseDistinctLetNames(t *testing.T) {
	query := `let A=(T|where X==1|project X); let a=(T|where Y==2|project Y); A|extend Z=1|where Z==3`
	result := ExtractConditions(query)
	fields := make(map[string]bool)
	for _, condition := range result.Conditions {
		fields[condition.Field] = true
	}
	if !fields["X"] || fields["Y"] {
		t.Fatalf("KQL case-sensitive let references were conflated: %+v errors=%v", result.Conditions, result.Errors)
	}
	if !containsString(result.Errors, portableLetPredicateScopeNote) {
		t.Fatalf("reachable let condition needs an ownership diagnostic: %v", result.Errors)
	}
}

func TestPortableFallbackDoesNotTreatScalarReferencesAsLetSources(t *testing.T) {
	query := `let A=(T|where X==1|project X); let Names=dynamic(["a"]); B|where Y in (Names)`
	result := ExtractConditions(query)
	for _, condition := range result.Conditions {
		if condition.Field == "X" {
			t.Fatalf("scalar let reference incorrectly made tabular let reachable: %+v errors=%v", result.Conditions, result.Errors)
		}
	}
	if !containsConditionField(result.Conditions, "Y") {
		t.Fatalf("root scalar-list predicate was lost: %+v errors=%v", result.Conditions, result.Errors)
	}
}

func TestPortableFallbackTracksLookupLetSources(t *testing.T) {
	for _, query := range []string{
		`let A=(T|where X==1|project K); B|extend Z=1|where Z==2|lookup A on K`,
		`let A=(T|where X==1|project K); B|lookup (A|where Y==2) on K`,
	} {
		result := ExtractConditions(query)
		if !containsConditionField(result.Conditions, "X") || !containsString(result.Errors, portableLetPredicateScopeNote) {
			t.Fatalf("lookup RHS let predicate was silently omitted: query=%q conditions=%+v errors=%v", query, result.Conditions, result.Errors)
		}
		for _, condition := range result.Conditions {
			if condition.Field == "X" && (condition.Pipeline != -1 || condition.StageID != "" || condition.InputScopeID != "") {
				t.Fatalf("lookup let predicate got invented root ownership: %+v", condition)
			}
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var decoded ParseResult
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if !containsString(decoded.Errors, portableLetPredicateScopeNote) || !containsConditionField(decoded.Conditions, "X") {
			t.Fatalf("lookup ownership uncertainty or candidate dropped by JSON: %+v", decoded)
		}
		semantic := AnalyzeQuery(query)
		if !containsString(semantic.Errors, portableLetPredicateScopeNote) {
			t.Fatalf("lookup ownership uncertainty dropped by AnalyzeQuery: %+v", semantic)
		}
	}
}

func TestPortableFallbackScansFullyWrappedLetPredicates(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"single wrapper", `let A=(T | where X == 1); A`},
		{"nested wrappers", `let A=(((T | where X == 1))); A`},
		{"wrapped quoted source", `let ['my A']=((T | where X == "(literal)")); ['my A']`},
		{"wrapped union", `let A=((union T, U | where X == 1)); A`},
		{"wrapped source with comment and string decoy", "let A=((T | where X == \"(literal) where Y == 99\" /* | where Z == 3 */)); A"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			if !containsConditionField(result.Conditions, "X") || !containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("fully wrapped let predicate was omitted: conditions=%+v errors=%v", result.Conditions, result.Errors)
			}
			for _, condition := range result.Conditions {
				if condition.Field == "Y" || condition.Field == "Z" {
					t.Fatalf("wrapper/comment/string text fabricated a predicate: %+v", result.Conditions)
				}
			}
		})
	}
}

func TestStripFullyWrappedLetExpressionUsesSharedBudget(t *testing.T) {
	limits := defaultParseLimits()
	limits.maxWork = 8
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	func() {
		defer func() {
			value := recover()
			abort, ok := value.(budgetAbort)
			if !ok || !strings.Contains(abort.err.Error(), "work budget") {
				t.Fatalf("wrapper scanner did not honor shared budget: %v", value)
			}
		}()
		stripFullyWrappedTabularExpression(`(((T | where X == 1)))`, budget)
	}()
	cancel()

	canceled, stop := newParseBudget(context.Background(), defaultParseLimits())
	stop()
	defer func() {
		if value := recover(); value == nil {
			t.Fatal("wrapper scanner ignored cancellation")
		}
	}()
	stripFullyWrappedTabularExpression(`((T | where X == 1))`, canceled)
}

func TestStripFullyWrappedLetExpressionLeavesMalformedInputUnchanged(t *testing.T) {
	query := `((T | where X == 1)`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	if got := stripFullyWrappedTabularExpression(query, budget); got != query {
		t.Fatalf("malformed wrapper was partially stripped: %q", got)
	}
}

func containsConditionField(conditions []Condition, field string) bool {
	for _, condition := range conditions {
		if condition.Field == field {
			return true
		}
	}
	return false
}

func TestPortableLetPredicateScanUsesSharedWorkBudget(t *testing.T) {
	binding := LetStatement{Name: "A", Expression: `T | where X == 1`}
	budget, cancel := newParseBudget(context.Background(), parseLimits{maxWork: 2})
	defer cancel()
	defer func() {
		value := recover()
		abort, ok := value.(budgetAbort)
		if !ok || !strings.Contains(abort.err.Error(), "work budget") {
			t.Fatalf("let predicate scan did not honor shared work budget: %v", value)
		}
	}()
	portableLetPredicates([]LetStatement{binding}, `let A = T | where X == 1; A`, map[string]bool{"a": true}, budget)
}

func semanticExpressionFields(expression *SemanticExpression) map[string]bool {
	fields := make(map[string]bool)
	var visit func(*SemanticExpression)
	visit = func(current *SemanticExpression) {
		if current == nil {
			return
		}
		if current.Condition != nil {
			fields[current.Condition.Field] = true
		}
		for _, child := range current.Children {
			visit(child)
		}
	}
	visit(expression)
	return fields
}

func referencedConditionIndexes(expression *ConditionExpression) map[int]bool {
	indexes := make(map[int]bool)
	var visit func(*ConditionExpression)
	visit = func(current *ConditionExpression) {
		if current == nil {
			return
		}
		if current.Operator == BooleanCondition {
			indexes[current.ConditionIndex] = true
		}
		for _, child := range current.Children {
			visit(child)
		}
	}
	visit(expression)
	return indexes
}
