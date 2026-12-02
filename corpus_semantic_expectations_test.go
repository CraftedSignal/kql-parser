package kql

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

type corpusConditionExpectation struct {
	Field        string
	Operator     string
	Value        string
	Negated      bool
	LogicalOp    string
	Alternatives []string
}

func corpusConditionsMatch(actual []Condition, expected []corpusConditionExpectation) bool {
	if len(actual) != len(expected) {
		return false
	}
	for i, want := range expected {
		got := actual[i]
		if got.Field != want.Field || got.Operator != want.Operator || got.Value != want.Value || got.Negated != want.Negated || got.LogicalOp != want.LogicalOp {
			return false
		}
		gotAlternatives := append([]string(nil), got.Alternatives...)
		wantAlternatives := append([]string(nil), want.Alternatives...)
		sort.Strings(gotAlternatives)
		sort.Strings(wantAlternatives)
		if !reflect.DeepEqual(gotAlternatives, wantAlternatives) {
			return false
		}
	}
	return true
}

func TestCorpusSemanticExpectationComparatorDetectsMutations(t *testing.T) {
	expected := []corpusConditionExpectation{
		{Field: "Status", Operator: "!=", Value: "Succeeded", LogicalOp: "AND"},
		{Field: "ResultType", Operator: "==", Value: "Failure", LogicalOp: "OR"},
	}
	actual := []Condition{
		{Field: "Status", Operator: "!=", Value: "Succeeded", LogicalOp: "AND"},
		{Field: "ResultType", Operator: "==", Value: "Failure", LogicalOp: "OR"},
	}
	if !corpusConditionsMatch(actual, expected) {
		t.Fatal("equivalent condition set did not match")
	}
	if corpusConditionsMatch(actual[:1], expected) {
		t.Fatal("dropping a condition still matched")
	}
	changed := append([]Condition(nil), actual...)
	changed[0].Operator = "=="
	if corpusConditionsMatch(changed, expected) {
		t.Fatal("changing a condition operator still matched")
	}
	reorderedMixedConnectors := []Condition{
		{Field: "ResultType", Operator: "==", Value: "Failure", LogicalOp: "OR"},
		{Field: "Status", Operator: "!=", Value: "Succeeded", LogicalOp: "AND"},
	}
	if corpusConditionsMatch(reorderedMixedConnectors, expected) {
		t.Fatal("reordering conditions across mixed connectors still matched")
	}
}

func TestRealWorldCorpusSemanticExpectations(t *testing.T) {
	data, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []QueryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	entries = collectedCorpusQueries(entries)

	tests := []struct {
		source, name, queryFragment string
		conditions                  []corpusConditionExpectation
		scalarText                  string
		mixedExpression             bool
	}{
		{
			source: "AzureMonitor", name: "Get failed requests due to issues not related to the backend",
			queryFragment:   "isnull(BackendResponseCode) or BackendResponseCode < 400",
			mixedExpression: true,
			conditions: []corpusConditionExpectation{
				{Field: "IsRequestSuccess", Operator: "==", Value: "false", LogicalOp: "AND"},
				{Field: "BackendResponseCode", Operator: "isnull", LogicalOp: "AND"},
				{Field: "BackendResponseCode", Operator: "<", Value: "400", LogicalOp: "OR"},
				{Field: "ResponseCode", Operator: ">=", Value: "400", LogicalOp: "AND"},
			},
		},
		{
			source: "AzureMonitor", name: "Error and exception count",
			queryFragment: `Level == "Warning" or Level == "Error"`,
			conditions: []corpusConditionExpectation{{
				Field: "Level", Operator: "==", Value: "Warning", LogicalOp: "AND",
				Alternatives: []string{"Warning", "Error"},
			}},
		},
		{
			source: "AzureMonitor", name: "Audit Logs relating to unexpected users",
			queryFragment: `UserDisplayName != "user@company.com"`,
			conditions:    []corpusConditionExpectation{{Field: "UserDisplayName", Operator: "!=", Value: "user@company.com", LogicalOp: "AND"}},
		},
		{
			source: "AzureMonitor", name: "Kubernetes events",
			queryFragment: "not(isempty(Namespace))",
			conditions:    []corpusConditionExpectation{{Field: "Namespace", Operator: "isempty", Negated: true, LogicalOp: "AND"}},
		},
		{
			source: "AzureMonitor", name: "Pie chart of HTTP response codes",
			queryFragment: `MetricName in ("Http2xx", "Http3xx", "Http4xx", "Http5xx")`,
			conditions: []corpusConditionExpectation{{
				Field: "MetricName", Operator: "in", Value: "Http2xx", LogicalOp: "AND",
				Alternatives: []string{"Http2xx", "Http3xx", "Http4xx", "Http5xx"},
			}},
		},
		{
			source: "AzureMonitor", name: "Missing critical security updates",
			queryFragment: `Classification == "Security Updates" or Classification == "Critical Updates"`,
			conditions: []corpusConditionExpectation{
				{Field: "OSType", Operator: "!=", Value: "Linux", LogicalOp: "AND"},
				{Field: "UpdateState", Operator: "==", Value: "Needed", LogicalOp: "AND"},
				{Field: "Optional", Operator: "==", Value: "false", LogicalOp: "AND"},
				{Field: "Classification", Operator: "==", Value: "Security Updates", LogicalOp: "AND", Alternatives: []string{"Security Updates", "Critical Updates"}},
			},
		},
		{
			source: "AzureMonitor", name: "Find console logs relating to application startup",
			queryFragment: `tolower(ResultDescription) contains "starting"`,
			scalarText:    `tolower(ResultDescription) contains "starting"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var selected *QueryEntry
			for i := range entries {
				entry := &entries[i]
				if entry.Source == tc.source && entry.Name == tc.name && strings.Contains(entry.Query, tc.queryFragment) {
					if selected != nil {
						t.Fatalf("corpus selector is ambiguous for source=%q name=%q fragment=%q", tc.source, tc.name, tc.queryFragment)
					}
					selected = entry
				}
			}
			if selected == nil {
				t.Fatalf("corpus entry not found: source=%q name=%q fragment=%q", tc.source, tc.name, tc.queryFragment)
			}
			result := ExtractConditions(selected.Query)
			if len(result.Errors) != 0 {
				t.Fatalf("unexpected extraction diagnostics: %v", result.Errors)
			}
			if !corpusConditionsMatch(result.Conditions, tc.conditions) {
				t.Errorf("conditions differ from manually specified expectation:\n got:  %+v\n want: %+v", result.Conditions, tc.conditions)
			}
			if tc.mixedExpression && !hasExpectedMixedBackendExpression(result.Expression) {
				t.Errorf("mixed AND/OR expression shape differs from authored predicate order: %+v", result.Expression)
			}
			if tc.scalarText != "" {
				if len(result.Conditions) != 0 || result.Expression == nil || result.Expression.Operator != BooleanScalar || result.Expression.Scalar == nil || result.Expression.Scalar.Text != tc.scalarText || result.Expression.Scalar.Negated || result.Expression.Scalar.PipeStage != 0 || result.Expression.Scalar.Pipeline != 0 {
					t.Errorf("opaque scalar predicate was not preserved as expected: %+v", result.Expression)
				}
			}
		})
	}
}

func hasExpectedMixedBackendExpression(expression *ConditionExpression) bool {
	if expression == nil || expression.Operator != BooleanAnd || len(expression.Children) != 4 {
		return false
	}
	timeFilter := expression.Children[0]
	if timeFilter.Operator != BooleanScalar || timeFilter.Scalar == nil || timeFilter.Scalar.Text != "TimeGenerated > ago(1d)" {
		return false
	}
	requestSuccess := expression.Children[1]
	if requestSuccess.Operator != BooleanCondition || requestSuccess.ConditionIndex != 0 {
		return false
	}
	backendStatus := expression.Children[2]
	if backendStatus.Operator != BooleanOr || len(backendStatus.Children) != 2 || backendStatus.Children[0].Operator != BooleanCondition || backendStatus.Children[0].ConditionIndex != 1 || backendStatus.Children[1].Operator != BooleanCondition || backendStatus.Children[1].ConditionIndex != 2 {
		return false
	}
	responseStatus := expression.Children[3]
	return responseStatus.Operator == BooleanCondition && responseStatus.ConditionIndex == 3
}
