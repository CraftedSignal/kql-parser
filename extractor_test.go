package kql

import (
	"strconv"
	"strings"
	"testing"
)

func TestExtractConditions_SimpleComparison(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected []Condition
	}{
		{
			name:  "equality comparison",
			query: "SecurityEvent | where EventID == 4624",
			expected: []Condition{
				{Field: "EventID", Operator: "==", Value: "4624", LogicalOp: "AND", PipeStage: 1},
			},
		},
		{
			name:  "inequality comparison",
			query: "SecurityEvent | where Status != \"Success\"",
			expected: []Condition{
				{Field: "Status", Operator: "!=", Value: "Success", LogicalOp: "AND", PipeStage: 1},
			},
		},
		{
			name:  "case insensitive equality",
			query: "SecurityEvent | where UserName =~ \"admin\"",
			expected: []Condition{
				{Field: "UserName", Operator: "=~", Value: "admin", LogicalOp: "AND", PipeStage: 1},
			},
		},
		{
			name:  "greater than",
			query: "SecurityEvent | where Count > 100",
			expected: []Condition{
				{Field: "Count", Operator: ">", Value: "100", LogicalOp: "AND", PipeStage: 1},
			},
		},
		{
			name:  "less than or equal",
			query: "SecurityEvent | where Level <= 3",
			expected: []Condition{
				{Field: "Level", Operator: "<=", Value: "3", LogicalOp: "AND", PipeStage: 1},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			if len(result.Errors) > 0 {
				t.Logf("Parse errors: %v", result.Errors)
			}
			if len(result.Conditions) != len(tt.expected) {
				t.Errorf("Expected %d conditions, got %d", len(tt.expected), len(result.Conditions))
				return
			}
			for i, exp := range tt.expected {
				got := result.Conditions[i]
				if got.Field != exp.Field {
					t.Errorf("Condition %d: expected field %q, got %q", i, exp.Field, got.Field)
				}
				if got.Operator != exp.Operator {
					t.Errorf("Condition %d: expected operator %q, got %q", i, exp.Operator, got.Operator)
				}
				if got.Value != exp.Value {
					t.Errorf("Condition %d: expected value %q, got %q", i, exp.Value, got.Value)
				}
			}
		})
	}
}

func TestExtractConditions_StringOperators(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected []Condition
	}{
		{
			name:  "contains operator",
			query: "SecurityEvent | where CommandLine contains \"powershell\"",
			expected: []Condition{
				{Field: "CommandLine", Operator: "contains", Value: "powershell"},
			},
		},
		{
			name:  "has operator",
			query: "SecurityEvent | where Message has \"error\"",
			expected: []Condition{
				{Field: "Message", Operator: "has", Value: "error"},
			},
		},
		{
			name:  "startswith operator",
			query: "SecurityEvent | where FilePath startswith \"C:\\\\Windows\"",
			expected: []Condition{
				{Field: "FilePath", Operator: "startswith", Value: "C:\\\\Windows"},
			},
		},
		{
			name:  "endswith operator",
			query: "SecurityEvent | where FileName endswith \".exe\"",
			expected: []Condition{
				{Field: "FileName", Operator: "endswith", Value: ".exe"},
			},
		},
		{
			name:  "case-sensitive contains",
			query: "SecurityEvent | where Message contains_cs \"ERROR\"",
			expected: []Condition{
				{Field: "Message", Operator: "contains_cs", Value: "ERROR"},
			},
		},
		{
			name:  "case-sensitive contains alias",
			query: "SecurityEvent | where Message containscs \"ERROR\"",
			expected: []Condition{
				{Field: "Message", Operator: "contains_cs", Value: "ERROR"},
			},
		},
		{
			name:  "negated contains",
			query: "SecurityEvent | where Message !contains \"test\"",
			expected: []Condition{
				{Field: "Message", Operator: "!contains", Value: "test"},
			},
		},
		{
			name:  "negated case-sensitive contains alias",
			query: "SecurityEvent | where Message !containscs \"test\"",
			expected: []Condition{
				{Field: "Message", Operator: "!contains_cs", Value: "test"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			if len(result.Conditions) != len(tt.expected) {
				t.Errorf("Expected %d conditions, got %d. Errors: %v", len(tt.expected), len(result.Conditions), result.Errors)
				return
			}
			for i, exp := range tt.expected {
				got := result.Conditions[i]
				if got.Field != exp.Field {
					t.Errorf("Condition %d: expected field %q, got %q", i, exp.Field, got.Field)
				}
				if got.Operator != exp.Operator {
					t.Errorf("Condition %d: expected operator %q, got %q", i, exp.Operator, got.Operator)
				}
				if got.Value != exp.Value {
					t.Errorf("Condition %d: expected value %q, got %q", i, exp.Value, got.Value)
				}
			}
		})
	}
}

func TestNormalizeQuery_StringOperatorAliasesPreserveIdentifiersAndStrings(t *testing.T) {
	normalized := NormalizeQueryForDebug(`SecurityEvent | where containscsummary == "containscs" and Message containscs "ERROR"`)
	if !strings.Contains(normalized, `containscsummary == "containscs"`) {
		t.Fatalf("normalization should preserve identifiers and strings, got:\n%s", normalized)
	}
	if !strings.Contains(normalized, `Message contains_cs "ERROR"`) {
		t.Fatalf("normalization should rewrite containscs operator, got:\n%s", normalized)
	}
}

func TestNormalizeQuery_InSubqueriesUsePlaceholderOutsideStrings(t *testing.T) {
	query := `PushSecurity_CL
| where category == "Account"
| where new !in (PushSecurity_CL
                 | where category == "Account"
                 | summarize make_set(tostring(new)))
| where app == "OAuth"`

	normalized := NormalizeQueryForDebug(query)
	if !strings.Contains(normalized, `new !in ("SubqueryResult")`) {
		t.Fatalf("normalization should replace tabular in() subquery, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v\nnormalized query:\n%s", errors, normalized)
	}
	if !containsString(result.DataSources, "PushSecurity_CL") {
		t.Fatalf("expected datasource PushSecurity_CL, got %v", result.DataSources)
	}
}

func TestNormalizeQuery_InSubqueriesPreserveStrings(t *testing.T) {
	normalized := NormalizeQueryForDebug(`SecurityEvent | where Message == "value in (Table | project X)"`)
	if strings.Contains(normalized, "SubqueryResult") {
		t.Fatalf("normalization should preserve string literals, got:\n%s", normalized)
	}
}

func TestNormalizeQuery_TrailingDecimalPreservesIndexedFieldPaths(t *testing.T) {
	query := `SecurityEvent | where AdditionalDetails._idx0.key == "User-Agent" and Severity > 7.`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, "_idx0._0key") || strings.Contains(normalized, "_idx0.0key") {
		t.Fatalf("normalization should preserve indexed field paths, got:\n%s", normalized)
	}
	if !strings.Contains(normalized, "Severity > 7.0") {
		t.Fatalf("normalization should still fix trailing numeric decimals, got:\n%s", normalized)
	}

	result := ExtractConditions(`SecurityEvent | where AdditionalDetails._idx0.key == "User-Agent"`)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	if len(result.Conditions) != 1 {
		t.Fatalf("expected one condition, got %+v", result.Conditions)
	}
	if result.Conditions[0].Field != "AdditionalDetails._idx0.key" {
		t.Fatalf("expected indexed field path to be preserved, got %q", result.Conditions[0].Field)
	}
}

func TestNormalizeQuery_PreservesParametersInsideStrings(t *testing.T) {
	query := `SecurityEvent | where _keyword_ contains "{{StartTimeISO}}"`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, "DummyParam") || strings.Contains(normalized, `"{StartTimeISO}"`) {
		t.Fatalf("normalization should preserve quoted template parameters, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	if len(result.Conditions) != 1 {
		t.Fatalf("expected one condition, got %+v", result.Conditions)
	}
	if result.Conditions[0].Value != "{{StartTimeISO}}" {
		t.Fatalf("expected quoted template parameter value to be preserved, got %q", result.Conditions[0].Value)
	}
}

func TestNormalizeQuery_PreservesExternalDataInsideStrings(t *testing.T) {
	query := `SecurityEvent | where _keyword_ contains "let url = (externaldata(url: string ) [@\"https://urlhaus.abuse.ch/downloads/text_online/\"] with (format=\"txt\")) | project url"`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, "ExtDataResult") {
		t.Fatalf("normalization should preserve quoted externaldata text, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	found := false
	for _, condition := range result.Conditions {
		if strings.Contains(condition.Value, "ExtDataResult") {
			t.Fatalf("extracted value should not rewrite quoted externaldata text, got %+v", result.Conditions)
		}
		if strings.Contains(condition.Value, "externaldata(url: string )") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected quoted externaldata text to be preserved, got %+v", result.Conditions)
	}
}

func TestNormalizeQuery_UnicodeWhitespaceOutsideStrings(t *testing.T) {
	query := "SecurityEvent | where EventID == 4624" + "\u00a0"
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, "\u00a0") {
		t.Fatalf("normalization should rewrite non-breaking spaces outside strings, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	if len(result.Conditions) != 1 {
		t.Fatalf("expected one condition, got %+v", result.Conditions)
	}

	stringQuery := `SecurityEvent | where Message == "alpha` + "\u00a0" + `beta"`
	result = ExtractConditions(stringQuery)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors for string whitespace: %v", errors)
	}
	assertConditionValue(t, result.Conditions, "Message", "==", "alpha"+"\u00a0"+"beta")
}

func TestNormalizeQuery_EscapedUnicodeOutsideStrings(t *testing.T) {
	query := `SecurityEvent\u00a0|\u00a0where EventID == 4624`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, `\u00a0`) || !strings.Contains(normalized, "SecurityEvent | where EventID == 4624") {
		t.Fatalf("escaped NBSP should normalize to KQL whitespace, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	if !containsString(result.DataSources, "SecurityEvent") {
		t.Fatalf("expected SecurityEvent datasource, got %v", result.DataSources)
	}
	assertConditionValue(t, result.Conditions, "EventID", "==", "4624")
}

func TestNormalizeQuery_EscapedUnicodeQuotesAndZeroWidth(t *testing.T) {
	query := `Security\u200bEvent | where Message == \u201chello\u201d`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, `\u200b`) || strings.Contains(normalized, `\u201c`) || strings.Contains(normalized, `\u201d`) {
		t.Fatalf("escaped Unicode formatting should be normalized, got:\n%s", normalized)
	}
	if !strings.Contains(normalized, `SecurityEvent | where Message == "hello"`) {
		t.Fatalf("expected zero-width char removed and smart quotes normalized, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	if !containsString(result.DataSources, "SecurityEvent") {
		t.Fatalf("expected SecurityEvent datasource, got %v", result.DataSources)
	}
	assertConditionValue(t, result.Conditions, "Message", "==", "hello")
}

func TestNormalizeQuery_FindOperatorPreservesConditionsAndProjection(t *testing.T) {
	query := `find in (SecurityEvent, DeviceProcessEvents) where EventID == 4624 project EventID, Account`
	normalized := NormalizeQueryForDebug(query)
	if normalized != `DummyTable | where EventID == 4624 | project EventID, Account` {
		t.Fatalf("unexpected normalized find query:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	assertConditionValue(t, result.Conditions, "EventID", "==", "4624")
	if !containsString(result.ProjectedFields, "EventID") || !containsString(result.ProjectedFields, "Account") {
		t.Fatalf("expected projected fields from find query, got %v", result.ProjectedFields)
	}
}

func TestNormalizeQuery_FindOperatorKeepsExistingProjectPipe(t *testing.T) {
	query := "find in (SecurityEvent)\nwhere Account contains \"admin\" | project Account"
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, "| | project") || !strings.Contains(normalized, `DummyTable | where Account contains "admin" | project Account`) {
		t.Fatalf("unexpected normalized piped find query:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	assertConditionValue(t, result.Conditions, "Account", "contains", "admin")
	if !containsString(result.ProjectedFields, "Account") {
		t.Fatalf("expected Account projected field, got %v", result.ProjectedFields)
	}
}

func TestNormalizeQuery_NamedFunctionParametersAtSource(t *testing.T) {
	query := `parser(pack=true, mode="wide") | where EventID == 4624`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, "pack=true") || !strings.Contains(normalized, `parser | where EventID == 4624`) {
		t.Fatalf("expected named source function parameters stripped, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	assertConditionValue(t, result.Conditions, "EventID", "==", "4624")
	if !containsString(result.DataSources, "parser") {
		t.Fatalf("expected parser datasource after stripping named params, got %v", result.DataSources)
	}
}

func TestNormalizeQuery_NamedFunctionParameterDetectionIgnoresStringEquality(t *testing.T) {
	query := `parser("x=y") | where EventID == 4624`
	normalized := NormalizeQueryForDebug(query)
	if !strings.Contains(normalized, `parser("x=y")`) {
		t.Fatalf("string equality inside positional args should not be stripped, got:\n%s", normalized)
	}
}

func TestNormalizeQuery_ArgFunctionTablePrefix(t *testing.T) {
	query := `arg("11111111-1111-1111-1111-111111111111").Resources | where type == "microsoft.compute/virtualmachines"`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(normalized, "arg(") || !strings.Contains(normalized, `Resources | where type == "microsoft.compute/virtualmachines"`) {
		t.Fatalf("expected arg().Table prefix normalized to table name, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	assertConditionValue(t, result.Conditions, "type", "==", "microsoft.compute/virtualmachines")
	if !containsString(result.DataSources, "Resources") {
		t.Fatalf("expected Resources datasource, got %v", result.DataSources)
	}
}

func TestNormalizeQuery_DeclareQueryParametersPreamble(t *testing.T) {
	query := `declare query_parameters(Account:string = "admin", Threshold:int = 5);
SecurityEvent | where EventID == 4624 and AccountName == Account`
	normalized := NormalizeQueryForDebug(query)
	if strings.Contains(strings.ToLower(normalized), "declare query_parameters") || !strings.HasPrefix(normalized, "SecurityEvent | where") {
		t.Fatalf("expected declare query_parameters preamble stripped, got:\n%s", normalized)
	}

	result := ExtractConditions(query)
	if len(result.Errors) == 0 || !strings.Contains(strings.Join(result.Errors, " "), "query parameter references are unresolved") {
		t.Fatalf("expected explicit unresolved-parameter diagnostic, got %v", result.Errors)
	}
	if len(result.Conditions) != 1 || result.Conditions[0].Field != "EventID" || result.Conditions[0].Value != "4624" {
		t.Fatalf("unrelated condition should remain while parameter condition is withheld: %+v", result.Conditions)
	}
	if result.Dataflow != nil || !result.ExpressionIncomplete {
		t.Fatalf("parameter use must withhold ambiguous dataflow and mark expression incomplete: %+v", result)
	}
	condition := result.Conditions[0]
	if condition.StageID != "" || condition.InputScopeID != "" || condition.FieldBinding != nil || condition.Pipeline < 0 || condition.Pipeline >= len(result.Pipelines) {
		t.Fatalf("retained condition has dangling graph references: %+v, pipelines=%+v", condition, result.Pipelines)
	}
}

func TestExtractConditions_QueryParameterWithholdsNestedScopeOnly(t *testing.T) {
	query := `declare query_parameters(p:long = 1); T | mv-apply v=arr on (where v > p and v < 5)`
	result := ExtractConditions(query)
	if len(result.Errors) == 0 || !strings.Contains(strings.Join(result.Errors, " "), "query parameter references are unresolved") {
		t.Fatalf("expected unresolved-parameter diagnostic, got %v", result.Errors)
	}
	if len(result.MvApplyPredicateScopes) != 0 {
		t.Fatalf("root mv-apply scopes must be withheld with their missing dataflow owners: %+v", result.MvApplyPredicateScopes)
	}
	if result.Dataflow != nil || !result.ExpressionIncomplete {
		t.Fatalf("expected ambiguous root lineage withheld: %+v", result)
	}
}

func TestExtractConditions_QueryParameterUnionKeepsSourceInventoryAligned(t *testing.T) {
	queries := []string{
		`declare query_parameters(p:long=1); union (T | where A==1), (U | where B==p)`,
		`declare query_parameters(p:long=1); find in ((T | where A == 1)) where B == p`,
		`let seed = 1; declare query_parameters(p:long=1); union (T | where A==1), (U | where B==p)`,
	}
	for _, query := range queries {
		if diagnostics := ValidateBatch(query); len(diagnostics) != 0 {
			t.Errorf("valid query-parameter batch rejected: %v; query=%q", diagnostics, query)
			continue
		}
		result := ExtractConditions(query)
		if len(result.Errors) == 0 || !strings.Contains(strings.Join(result.Errors, " "), "query parameter references are unresolved") {
			t.Errorf("expected unresolved parameter diagnostic without source-map failure, got %v; query=%q", result.Errors, query)
		}
	}
	batch := ParseBatch(queries[0])
	if len(batch.Errors) != 0 || len(batch.Results) != 1 || batch.Results[0].Result == nil || !strings.Contains(strings.Join(batch.Results[0].Result.Errors, " "), "query parameter references are unresolved") {
		t.Fatalf("ParseBatch failed to preserve mapped union result: %+v", batch)
	}
}

func TestExtractConditions_QueryParameterRetainsOnlyNecessaryBooleanPredicates(t *testing.T) {
	for _, test := range []struct {
		query string
		want  []string
	}{
		{`declare query_parameters(p:long=1); T | where X == p or Y == 2`, nil},
		{`declare query_parameters(p:long=1); T | where X == 1 and (Y == p or Z == 2)`, []string{"X"}},
		{`declare query_parameters(p:long=1); T | where X == 1 and Y == p`, []string{"X"}},
		{`declare query_parameters(p:long=1); T | where not (X == p or Y == 2)`, nil},
	} {
		result := ExtractConditions(test.query)
		var got []string
		for _, condition := range result.Conditions {
			got = append(got, condition.Field)
		}
		if strings.Join(got, ",") != strings.Join(test.want, ",") {
			t.Errorf("conditions for %q = %v, want only necessary predicates %v", test.query, got, test.want)
		}
	}
}

func TestExtractConditions_QueryParameterBooleanSafetyScalesWithTree(t *testing.T) {
	terms := make([]string, 40)
	for i := range terms {
		terms[i] = "F" + strconv.Itoa(i) + " == 1"
	}
	query := `declare query_parameters(p:long=1); T | where ` + strings.Join(terms, " and ") + " and X == p"
	result := ExtractConditions(query)
	if len(result.Conditions) != len(terms) {
		t.Fatalf("retained %d independent conjunctions, want %d", len(result.Conditions), len(terms))
	}
}

func TestExtractConditions_KeywordConditionSkipsPortableDuplicate(t *testing.T) {
	query := `SecurityEvent | where _keyword_ contains "a\\.b"`
	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	if len(result.Conditions) != 1 {
		t.Fatalf("expected parser-native keyword condition only, got %+v", result.Conditions)
	}
	if result.Conditions[0].Value != `a\\.b` {
		t.Fatalf("expected parser-native escaped value to be preserved, got %q", result.Conditions[0].Value)
	}
}

func TestExtractConditions_KeywordRegexBackslashDotBeforeCharacterClass(t *testing.T) {
	query := `SecurityEvent | where _keyword_ contains "^[a-z]+\\.[a-z]+$"`
	result := ExtractConditions(query)
	if errors := unexpectedParserErrors(result.Errors); len(errors) > 0 {
		t.Fatalf("unexpected parser errors: %v", errors)
	}
	if len(result.Conditions) != 1 {
		t.Fatalf("expected one condition, got %+v", result.Conditions)
	}
	if result.Conditions[0].Value != `^[a-z]+\\.[a-z]+$` {
		t.Fatalf("expected escaped dot before character class to be preserved, got %q", result.Conditions[0].Value)
	}
}

func TestExtractConditions_PortableKeywordExtraction(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		want       string
		wantSource string
	}{
		{
			name:       "search in keyword",
			query:      "search in (OfficeActivity) \"username\"\n| project hash_sha256(\"file.exe\")",
			want:       "username",
			wantSource: "OfficeActivity",
		},
		{
			name:  "prose-like query",
			query: "# Documentation only\n\nThis entry has no query yet.",
			want:  "# Documentation only This entry has no query yet.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			if tt.name == "search in keyword" {
				leaves := searchLeaves(result.Expression)
				if len(result.Errors) != 0 || len(result.Conditions) != 0 || len(leaves) != 1 || leaves[0].Text != `"username"` || leaves[0].Scope != "tables" || len(leaves[0].TableSources) != 1 || leaves[0].TableSources[0] != tt.wantSource || !containsString(result.DataSources, tt.wantSource) {
					t.Fatalf("explicit search was lowered or lost: %#v / %#v", result, leaves)
				}
				return
			}
			if len(result.Conditions) != 1 {
				t.Fatalf("expected one keyword extraction condition, got %d: %+v errors=%v", len(result.Conditions), result.Conditions, result.Errors)
			}
			got := result.Conditions[0]
			if got.Field != "_keyword_" {
				t.Fatalf("expected _keyword_ field, got %q", got.Field)
			}
			if got.Operator != "contains" {
				t.Fatalf("expected contains operator, got %q", got.Operator)
			}
			if got.Value != tt.want {
				t.Fatalf("expected value %q, got %q", tt.want, got.Value)
			}
			if !containsString(result.Errors, portableKeywordExtractionNote) {
				t.Fatalf("expected parser-native keyword extraction note, got %v", result.Errors)
			}
			if tt.wantSource != "" && !containsString(result.DataSources, tt.wantSource) {
				t.Fatalf("expected datasource %q, got %v", tt.wantSource, result.DataSources)
			}
		})
	}
}

func TestExtractConditions_ExternalDataProjectionStructure(t *testing.T) {
	query := `let CFPhishing=externaldata(Url:string)
[h'https://gist.githubusercontent.com/whichbuffer/4dab8a4d4ce4fea0dbfe73b7e3c3f6a7/raw/df8993ea4ebdb069905ec7c4f22531299759e55a/PhishingDomains'];
CFPhishing
| extend Domains = extract(@"https?://([^/]+)", 1, Url)
| project Domains`

	result := ExtractConditions(query)
	if containsString(result.DataSources, "externaldata") {
		t.Fatalf("externaldata operator must not be treated as datasource: %v", result.DataSources)
	}
	for _, condition := range result.Conditions {
		if condition.Field == "_keyword_" && condition.Value == "CFPhishing" {
			t.Fatalf("externaldata alias must not be converted to keyword search: %+v", result.Conditions)
		}
	}
	assertLetStatement(t, result.LetStatements, "CFPhishing", `externaldata(Url:string)
[h'https://gist.githubusercontent.com/whichbuffer/4dab8a4d4ce4fea0dbfe73b7e3c3f6a7/raw/df8993ea4ebdb069905ec7c4f22531299759e55a/PhishingDomains']`)
	if result.ComputedFields["Domains"] != "Url" {
		t.Fatalf("expected Domains source field Url, got %q in %+v", result.ComputedFields["Domains"], result.ComputedFields)
	}
	if result.ComputedExpressions["Domains"] != `extract(@"https?://([^/]+)",1,Url)` {
		t.Fatalf("expected Domains extract expression, got %q", result.ComputedExpressions["Domains"])
	}
	if !containsString(result.ProjectedFields, "Domains") {
		t.Fatalf("expected Domains projected field, got %v", result.ProjectedFields)
	}
}

func TestExtractConditions_PortablePredicateExtraction(t *testing.T) {
	query := `let IOC = dynamic(["hash-one", "hash-two"]);
let DeviceFileHunt = (
    DeviceFileEvents
    | where Timestamp > ago(30d)
    | where MD5 in (IOC) or SHA1 in (IOC)
    | project Timestamp, DeviceName, FileName, MD5, SHA1);
let DeviceProcessHunt = (
    DeviceProcessEvents
    | where Timestamp > ago(30d)
    | where SHA256 in (IOC)
    | project Timestamp, DeviceName, FileName, SHA256);
union isfuzzy=true DeviceFileHunt, DeviceProcessHunt`

	result := ExtractConditions(query)
	if result.BindingGraph == nil || len(result.BindingGraph.Invocations) != 2 || len(result.Conditions) != 0 || !result.ExpressionIncomplete {
		t.Fatalf("missing owned union inputs: %+v", result)
	}
	bodyConditions := invocationOwnedConditions(result)
	assertConditionAlternatives(t, bodyConditions, "MD5", "in", []string{"hash-one", "hash-two"})
	assertConditionAlternatives(t, bodyConditions, "SHA1", "in", []string{"hash-one", "hash-two"})
	assertConditionAlternatives(t, bodyConditions, "SHA256", "in", []string{"hash-one", "hash-two"})
	assertConditionReference(t, bodyConditions, "MD5", "in", "IOC")
	assertConditionReference(t, bodyConditions, "SHA1", "in", "IOC")
	assertConditionReference(t, bodyConditions, "SHA256", "in", "IOC")
	if !containsString(result.DataSources, "DeviceFileEvents") {
		t.Fatalf("expected DeviceFileEvents datasource, got %v", result.DataSources)
	}
	if !containsString(result.DataSources, "DeviceProcessEvents") {
		t.Fatalf("expected DeviceProcessEvents datasource, got %v", result.DataSources)
	}

	assertLetStatement(t, result.LetStatements, "IOC", `dynamic(["hash-one", "hash-two"])`)
	assertLetStatement(t, result.LetStatements, "DeviceFileHunt", `(DeviceFileEvents
| where Timestamp > ago(30d)
| where MD5 in (IOC) or SHA1 in (IOC)
| project Timestamp, DeviceName, FileName, MD5, SHA1)`)
}

func TestExtractConditions_PortablePredicateExtractionHasAny(t *testing.T) {
	query := `let powercfg_hits = DeviceProcessEvents
| where Timestamp > ago(30d)
| where FileName == "powercfg.exe"
| where InitiatingProcessFileName != "tsmanager.exe"
| where ProcessCommandLine has_any ("/hibernate off", "-h off");`

	result := ExtractConditions(query)
	if len(result.Conditions) != 0 {
		t.Fatalf("unused let filters must not be promoted to root conditions: %+v", result.Conditions)
	}
	if !containsString(result.DataSources, "DeviceProcessEvents") {
		t.Fatalf("expected DeviceProcessEvents datasource, got %v", result.DataSources)
	}
	if containsString(result.Errors, portablePredicateExtractionNote) {
		t.Fatalf("unused let filters must not trigger portable root fallback, got %v", result.Errors)
	}
}

func TestExtractConditions_PreservesUnresolvedLetFilter(t *testing.T) {
	query := `let BadDomains = ThreatIntelIndicators
| where TimeGenerated > ago(11d)
and ObservableKey == "domain-name:value"
| extend RemoteUrl = ObservableValue
| summarize arg_max(TimeGenerated, Id) by RemoteUrl;
DeviceNetworkEvents
| extend Domain = tostring(parse_url(RemoteUrl).Host)
| where Domain has_any(BadDomains)`

	result := ExtractConditions(query)
	if leaves := scalarLeaves(result.Expression); len(result.Conditions) != 0 || len(leaves) != 1 || leaves[0].Text != `Domain has_any(BadDomains)` || len(result.LetStatements) != 1 || !strings.Contains(result.LetStatements[0].Expression, `ObservableKey == "domain-name:value"`) {
		t.Fatalf("let predicate or binding lost: %#v", result)
	}
	if !containsString(result.DataSources, "ThreatIntelIndicators") {
		t.Fatalf("expected ThreatIntelIndicators datasource, got %v", result.DataSources)
	}
	if !containsString(result.DataSources, "DeviceNetworkEvents") {
		t.Fatalf("expected DeviceNetworkEvents datasource, got %v", result.DataSources)
	}
	if containsString(result.Errors, portablePredicateExtractionNote) {
		t.Fatalf("unexpected text fallback for preserved let predicate, got %v", result.Errors)
	}
}

func TestExtractConditions_PortablePredicateExtractionComputedWhere(t *testing.T) {
	query := `CopilotActivity
| extend LLM = parse_json(LLMEventData)
| mv-expand AccessedResources = LLM.AccessedResources
| extend XPIADetected = toboolean(AccessedResources.XPIADetected)
| where XPIADetected == true`

	result := ExtractConditions(query)
	assertConditionValue(t, result.Conditions, "XPIADetected", "==", "true")
	if !containsString(result.DataSources, "CopilotActivity") {
		t.Fatalf("expected CopilotActivity datasource, got %v", result.DataSources)
	}
	// The tree walker reports the filter on the computed column, so the text
	// fallback, which cannot tell computed columns from raw ones, adds nothing.
	for _, condition := range result.Conditions {
		if condition.Field == "XPIADetected" && !condition.IsComputed {
			t.Fatalf("filter on computed column XPIADetected reported as a raw column: %+v", result.Conditions)
		}
	}
	if containsString(result.Errors, portablePredicateExtractionNote) {
		t.Fatalf("fallback added no conditions but reported %q", portablePredicateExtractionNote)
	}
}

func TestExtractConditions_PortablePredicateExtractionSetHasElement(t *testing.T) {
	query := `ExposureGraphNodes
| where set_has_element(Categories, "identity")
| extend NumberofRoles = array_length(AdminRoles)
| where NumberofRoles > 0`

	result := ExtractConditions(query)
	if leaves := scalarLeaves(result.Expression); len(leaves) != 1 || leaves[0].Text != `set_has_element(Categories, "identity")` {
		t.Fatalf("scalar function predicate lost: %#v", result)
	}
	assertConditionValue(t, result.Conditions, "NumberofRoles", ">", "0")
	if !containsString(result.DataSources, "ExposureGraphNodes") {
		t.Fatalf("expected ExposureGraphNodes datasource, got %v", result.DataSources)
	}
	if containsString(result.Errors, portablePredicateExtractionNote) {
		t.Fatalf("unexpected text fallback for preserved scalar predicate, got %v", result.Errors)
	}
}

func TestExtractConditions_LogicalOperators(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected []Condition
	}{
		{
			name:  "AND conditions",
			query: "SecurityEvent | where EventID == 4624 and Status == \"Success\"",
			expected: []Condition{
				{Field: "EventID", Operator: "==", Value: "4624", LogicalOp: "AND"},
				{Field: "Status", Operator: "==", Value: "Success", LogicalOp: "AND"},
			},
		},
		{
			name:  "OR conditions",
			query: "SecurityEvent | where EventID == 4624 or EventID == 4625",
			expected: []Condition{
				{Field: "EventID", Operator: "==", Value: "4624", LogicalOp: "AND", Alternatives: []string{"4624", "4625"}},
			},
		},
		{
			name:  "mixed AND OR",
			query: "SecurityEvent | where (EventID == 4624 or EventID == 4625) and Status == \"Success\"",
			expected: []Condition{
				{Field: "EventID", Operator: "==", Value: "4624"},
				{Field: "Status", Operator: "==", Value: "Success"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			if len(result.Errors) > 0 {
				t.Logf("Parse warnings/errors: %v", result.Errors)
			}
			if len(result.Conditions) < 1 {
				t.Errorf("Expected at least 1 condition, got %d", len(result.Conditions))
				return
			}
			// Just verify we got conditions without errors for logical operations
			t.Logf("Extracted conditions: %+v", result.Conditions)
		})
	}
}

func TestExtractConditions_ORAcrossAndBranchesDoesNotMergeAlternatives(t *testing.T) {
	query := `DeviceProcessEvents | where (InitiatingProcessCommandLine contains "whoami" and InitiatingProcessFileName endswith "\\cmd.exe") or (InitiatingProcessFileName endswith "\\powershell.exe" and InitiatingProcessCommandLine contains "hostname")`
	result := ExtractConditions(query)
	if len(result.Errors) > 0 {
		t.Logf("Parse warnings/errors: %v", result.Errors)
	}

	var fileValues []string
	for _, c := range result.Conditions {
		if c.Field == "InitiatingProcessFileName" {
			if len(c.Alternatives) > 0 {
				t.Fatalf("file suffixes from separate OR branches must not be merged: %+v", c)
			}
			fileValues = append(fileValues, c.Value)
		}
	}

	if len(fileValues) != 2 {
		t.Fatalf("expected two separate file suffix conditions, got %v from %+v", fileValues, result.Conditions)
	}
}

func TestExtractConditions_GroupedSameFieldOrAfterAndPreservesAlternatives(t *testing.T) {
	query := `DeviceProcessEvents | where InitiatingProcessCommandLine contains "whoami" and (InitiatingProcessFileName endswith "\\cmd.exe" or InitiatingProcessFileName endswith "\\powershell.exe") and not(AccountName =~ "SYSTEM")`
	result := ExtractConditions(query)
	if len(result.Errors) > 0 {
		t.Logf("Parse warnings/errors: %v", result.Errors)
	}

	found := false
	for _, c := range result.Conditions {
		if c.Field == "InitiatingProcessFileName" {
			found = true
			if len(c.Alternatives) != 2 {
				t.Fatalf("expected grouped same-field OR alternatives, got %+v from %+v", c, result.Conditions)
			}
		}
	}
	if !found {
		t.Fatalf("expected InitiatingProcessFileName condition in %+v", result.Conditions)
	}
}

func TestExtractConditions_InOperator(t *testing.T) {
	tests := []struct {
		name          string
		query         string
		expectedField string
		expectedCount int
	}{
		{
			name:          "IN operator with values",
			query:         "SecurityEvent | where EventID in (4624, 4625, 4626)",
			expectedField: "EventID",
			expectedCount: 1, // grouped as alternatives
		},
		{
			name:          "NOT IN operator",
			query:         "SecurityEvent | where Status !in (\"Failed\", \"Error\")",
			expectedField: "Status",
			expectedCount: 1, // grouped as alternatives, negated
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			if len(result.Conditions) < 1 {
				t.Errorf("Expected at least 1 condition, got %d. Errors: %v", len(result.Conditions), result.Errors)
				return
			}
			// Verify field name
			if result.Conditions[0].Field != tt.expectedField {
				t.Errorf("Expected field %q, got %q", tt.expectedField, result.Conditions[0].Field)
			}
		})
	}
}

func TestExtractConditions_InTildePreservesOperator(t *testing.T) {
	result := ExtractConditions(`SecurityEvent | where User !in~ ("SYSTEM", "LOCAL SERVICE")`)
	if len(result.Conditions) != 1 {
		t.Fatalf("expected one condition, got %#v errors %v", result.Conditions, result.Errors)
	}
	condition := result.Conditions[0]
	if condition.Operator != "in~" {
		t.Fatalf("expected in~ operator, got %#v", condition)
	}
	if !condition.Negated {
		t.Fatalf("expected negated condition, got %#v", condition)
	}
	if len(condition.Alternatives) != 2 {
		t.Fatalf("expected two alternatives, got %#v", condition)
	}
}

func TestExtractConditions_MultipleWheres(t *testing.T) {
	query := `SecurityEvent
		| where EventID == 4624
		| where Status == "Success"
		| where AccountName contains "admin"`

	result := ExtractConditions(query)
	if len(result.Errors) > 0 {
		t.Logf("Parse warnings/errors: %v", result.Errors)
	}

	// Should have conditions from each where clause
	if len(result.Conditions) < 3 {
		t.Errorf("Expected at least 3 conditions, got %d", len(result.Conditions))
	}

	// Verify pipe stages are incrementing
	for i, cond := range result.Conditions {
		t.Logf("Condition %d: %+v", i, cond)
	}
}

func TestExtractConditions_ExtendedFields(t *testing.T) {
	query := `SecurityEvent
		| extend ComputedField = strcat(Field1, Field2)
		| where ComputedField == "test"
		| where OriginalField == "value"`

	result := ExtractConditions(query)

	// ComputedField should be included but marked as IsComputed=true, OriginalField should be included but not marked as computed
	foundComputed := false
	foundComputedMarked := false
	foundOriginal := false
	for _, cond := range result.Conditions {
		if cond.Field == "ComputedField" {
			foundComputed = true
			if cond.IsComputed {
				foundComputedMarked = true
			}
		}
		if cond.Field == "OriginalField" {
			foundOriginal = true
			if cond.IsComputed {
				t.Error("OriginalField should not be marked as IsComputed")
			}
		}
	}

	if !foundComputed {
		t.Error("ComputedField should be included in conditions")
	}
	if !foundComputedMarked {
		t.Error("ComputedField should be marked with IsComputed=true")
	}
	if !foundOriginal {
		t.Error("OriginalField should be included")
	}
}

func TestExtractConditions_NotExpression(t *testing.T) {
	tests := []struct {
		name          string
		query         string
		expectNegated bool
	}{
		{
			name:          "NOT before condition",
			query:         "SecurityEvent | where not(EventID == 4624)",
			expectNegated: true,
		},
		{
			name:          "without NOT",
			query:         "SecurityEvent | where EventID == 4624",
			expectNegated: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			if len(result.Conditions) == 0 {
				t.Errorf("Expected at least 1 condition, got 0. Errors: %v", result.Errors)
				return
			}
			if result.Conditions[0].Negated != tt.expectNegated {
				t.Errorf("Expected negated=%v, got %v", tt.expectNegated, result.Conditions[0].Negated)
			}
		})
	}
}

func TestExtractConditions_ComplexQuery(t *testing.T) {
	query := `let timeframe = 1d;
SecurityEvent
| where TimeGenerated > ago(timeframe)
| where EventID == 4624
| where AccountType == "User"
| where LogonType in (2, 10, 11)
| where TargetUserName !contains "$"
| extend FullAccount = strcat(TargetDomainName, "\\", TargetUserName)
| where FullAccount !has "SYSTEM"
| project TimeGenerated, Computer, TargetUserName, LogonType, IpAddress`

	result := ExtractConditions(query)

	// Should parse without fatal errors
	t.Logf("Extracted %d conditions with %d errors", len(result.Conditions), len(result.Errors))
	for i, cond := range result.Conditions {
		t.Logf("Condition %d: %+v", i, cond)
	}

	// Should have extracted several conditions
	if len(result.Conditions) == 0 {
		t.Error("Expected to extract some conditions from complex query")
	}
}

func TestExtractConditions_RealWorldQueries(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name: "failed logon detection",
			query: `SecurityEvent
| where EventID == 4625
| where AccountType == "User"
| where FailureReason has "password"
| summarize FailedAttempts = count() by TargetAccount, IpAddress
| where FailedAttempts > 5`,
		},
		{
			name: "process creation monitoring",
			query: `DeviceProcessEvents
| where ActionType == "ProcessCreated"
| where FileName in ("cmd.exe", "powershell.exe", "pwsh.exe")
| where InitiatingProcessFileName !in ("explorer.exe", "services.exe")
| project Timestamp, DeviceName, FileName, ProcessCommandLine`,
		},
		{
			name: "azure signin analysis",
			query: `SigninLogs
| where ResultType != "0"
| where AppDisplayName contains "Azure"
| where Location !in ("US", "CA")
| extend City = tostring(LocationDetails.city)
| where City != ""`,
		},
		{
			name: "network anomaly detection",
			query: `DeviceNetworkEvents
| where ActionType == "ConnectionSuccess"
| where RemotePort in (22, 23, 3389, 5900)
| where RemoteIP !startswith "10." and RemoteIP !startswith "192.168."
| where LocalIP startswith "10."`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			t.Logf("Query: %s", tt.name)
			t.Logf("Conditions extracted: %d, Errors: %d", len(result.Conditions), len(result.Errors))

			for i, cond := range result.Conditions {
				t.Logf("  %d: %s %s %q (stage %d)", i, cond.Field, cond.Operator, cond.Value, cond.PipeStage)
			}

			if len(result.Errors) > 0 {
				t.Logf("Errors: %v", result.Errors)
			}
		})
	}
}

func TestExtractConditions_SummarizeAliasComputedFields(t *testing.T) {
	// Test that summarize function aliases are registered as computed fields
	// so post-aggregation filters don't get treated as required raw data fields
	query := `SecurityEvent
| where EventID == 4625
| summarize FailedAttempts=count() by TargetAccount
| where FailedAttempts > 10`

	result := ExtractConditions(query)

	t.Logf("Computed fields: %v", result.ComputedFields)
	t.Logf("Found %d conditions", len(result.Conditions))
	for _, c := range result.Conditions {
		t.Logf("Condition: %+v", c)
	}

	// The authored alias keeps its exact case in ComputedFields.
	if got, ok := result.ComputedFields["FailedAttempts"]; !ok {
		t.Errorf("Expected 'FailedAttempts' to be in ComputedFields, got: %v", result.ComputedFields)
	} else if got != "count()" {
		t.Errorf("Expected FailedAttempts source count(), got %q", got)
	}

	// The "FailedAttempts > 10" condition should be marked as computed
	foundCondition := false
	for _, c := range result.Conditions {
		if strings.EqualFold(c.Field, "FailedAttempts") {
			foundCondition = true
			if !c.IsComputed {
				t.Error("Expected 'FailedAttempts' condition to be marked IsComputed=true")
			}
		}
	}
	if !foundCondition {
		t.Error("Expected to find 'FailedAttempts' condition from | where FailedAttempts > 10")
	}
}

func TestExtractConditions_SummarizeAggregationComputedFields(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		alias    string
		expected string
	}{
		{
			name:     "sum",
			query:    `SecurityEvent | summarize TotalBytes = sum(Bytes) by SourceIP`,
			alias:    "TotalBytes",
			expected: "sum(Bytes)",
		},
		{
			name:     "dcount",
			query:    `SecurityEvent | summarize UniqueUsers = dcount(UserPrincipalName) by SourceIP`,
			alias:    "UniqueUsers",
			expected: "dcount(UserPrincipalName)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			if got := result.ComputedFields[tt.alias]; got != tt.expected {
				t.Fatalf("expected %s=%q, got %q in %+v", tt.alias, tt.expected, got, result.ComputedFields)
			}
		})
	}
}

func TestExtractConditions_EdgeCases(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "empty query",
			query: "",
		},
		{
			name:  "just table name",
			query: "SecurityEvent",
		},
		{
			name:  "table with project only",
			query: "SecurityEvent | project Computer, EventID",
		},
		{
			name:  "nested parentheses",
			query: "SecurityEvent | where ((EventID == 4624) and (Status == \"Success\"))",
		},
		{
			name:  "verbatim string",
			query: `SecurityEvent | where FilePath == @"C:\Windows\System32"`,
		},
		{
			name:  "multiline string value",
			query: "SecurityEvent | where Message contains \"line1\\nline2\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExtractConditions(tt.query)
			// Just ensure no panics
			t.Logf("Conditions: %d, Errors: %d", len(result.Conditions), len(result.Errors))
		})
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func unexpectedParserErrors(errors []string) []string {
	var unexpected []string
	for _, err := range errors {
		switch err {
		case portablePredicateExtractionNote, portableKeywordExtractionNote:
			continue
		default:
			unexpected = append(unexpected, err)
		}
	}
	return unexpected
}

func assertConditionValue(t *testing.T, conditions []Condition, field, operator, value string) {
	t.Helper()
	for _, condition := range conditions {
		if condition.Field == field && condition.Operator == operator {
			if condition.Value != value {
				t.Fatalf("condition %s %s value = %q, want %q", field, operator, condition.Value, value)
			}
			return
		}
	}
	t.Fatalf("expected condition %s %s %q in %+v", field, operator, value, conditions)
}

func assertConditionAlternatives(t *testing.T, conditions []Condition, field, operator string, values []string) {
	t.Helper()
	for _, condition := range conditions {
		if condition.Field != field || condition.Operator != operator {
			continue
		}
		if len(condition.Alternatives) != len(values) {
			t.Fatalf("condition %s %s alternatives = %+v, want %+v", field, operator, condition.Alternatives, values)
		}
		for i := range values {
			if condition.Alternatives[i] != values[i] {
				t.Fatalf("condition %s %s alternatives = %+v, want %+v", field, operator, condition.Alternatives, values)
			}
		}
		return
	}
	t.Fatalf("expected condition %s %s alternatives %+v in %+v", field, operator, values, conditions)
}

func assertLetStatement(t *testing.T, statements []LetStatement, name, expression string) {
	t.Helper()
	for _, statement := range statements {
		if statement.Name != name {
			continue
		}
		if normalizeTestWhitespace(statement.Expression) != normalizeTestWhitespace(expression) {
			t.Fatalf("let %s expression = %q, want %q", name, statement.Expression, expression)
		}
		return
	}
	t.Fatalf("expected let %s in %+v", name, statements)
}

func normalizeTestWhitespace(value string) string {
	normalized := strings.Join(strings.Fields(value), " ")
	normalized = strings.ReplaceAll(normalized, "( ", "(")
	normalized = strings.ReplaceAll(normalized, " )", ")")
	return normalized
}

func assertConditionReference(t *testing.T, conditions []Condition, field, operator, reference string) {
	t.Helper()
	for _, condition := range conditions {
		if condition.Field != field || condition.Operator != operator {
			continue
		}
		if condition.ValueReference != reference {
			t.Fatalf("condition %s %s reference = %q, want %q", field, operator, condition.ValueReference, reference)
		}
		return
	}
	t.Fatalf("expected condition %s %s reference %q in %+v", field, operator, reference, conditions)
}

func TestDeduplicateConditions(t *testing.T) {
	conditions := []Condition{
		{Field: "EventID", Operator: "==", Value: "4624", PipeStage: 0},
		{Field: "EventID", Operator: "==", Value: "4625", PipeStage: 1},
		{Field: "Status", Operator: "==", Value: "Success", PipeStage: 0},
		{Field: "Status", Operator: "==", Value: "Success", PipeStage: 1},
	}

	result := DeduplicateConditions(conditions)

	// Should keep only conditions from latest pipe stage for each field
	if len(result) != 2 {
		t.Errorf("Expected 2 conditions after dedup, got %d", len(result))
	}

	// All should be from stage 1
	for _, cond := range result {
		if cond.PipeStage != 1 {
			t.Errorf("Expected pipe stage 1, got %d for field %s", cond.PipeStage, cond.Field)
		}
	}
}

func TestGroupORConditions(t *testing.T) {
	conditions := []Condition{
		{Field: "EventID", Operator: "==", Value: "4624", LogicalOp: "AND"},
		{Field: "EventID", Operator: "==", Value: "4625", LogicalOp: "OR"},
		{Field: "EventID", Operator: "==", Value: "4626", LogicalOp: "OR"},
		{Field: "Status", Operator: "==", Value: "Success", LogicalOp: "AND"},
	}

	result := groupORConditions(conditions)

	// First EventID should have alternatives
	if len(result) != 2 {
		t.Errorf("Expected 2 conditions after grouping, got %d", len(result))
		return
	}

	if len(result[0].Alternatives) != 3 {
		t.Errorf("Expected 3 alternatives for EventID, got %d", len(result[0].Alternatives))
	}

	if result[1].Field != "Status" {
		t.Errorf("Expected second condition to be Status, got %s", result[1].Field)
	}
}

func TestGroupORConditionsDoesNotMergeNegatedAlternatives(t *testing.T) {
	conditions := []Condition{
		{Field: "AccountName", Operator: "==", Value: "admin", Alternatives: []string{"admin", "root"}, Negated: true, LogicalOp: "AND"},
		{Field: "AccountName", Operator: "==", Value: "SYSTEM", Alternatives: []string{"SYSTEM", "svc_*"}, Negated: true, LogicalOp: "OR"},
		{Field: "AccountName", Operator: "==", Value: "guest", Negated: false, LogicalOp: "OR"},
	}

	result := groupORConditions(conditions)
	if len(result) != 3 {
		t.Fatalf("Expected 3 conditions without negated OR grouping, got %d: %+v", len(result), result)
	}
	for i := 0; i < 2; i++ {
		if !result[i].Negated || len(result[i].Alternatives) == 0 {
			t.Fatalf("Expected negated native alternatives to remain separate at %d: %+v", i, result)
		}
	}
	if result[2].Negated || result[2].Value != "guest" {
		t.Fatalf("Expected positive AccountName=guest to remain separate, got %+v", result[2])
	}
}

func TestDeduplicateConditionsPreservesNegatedVariant(t *testing.T) {
	conditions := []Condition{
		{Field: "Status", Operator: "==", Value: "Success", PipeStage: 1},
		{Field: "Status", Operator: "==", Value: "Success", Negated: true, PipeStage: 1},
	}

	result := DeduplicateConditions(conditions)
	if len(result) != 2 {
		t.Fatalf("Expected positive and negated variants to survive dedup, got %+v", result)
	}
}

func TestNotOfNotInCancelsNegation(t *testing.T) {
	result := ExtractConditions(`SecurityEvent | where not(Status !in ("Failed", "Error"))`)
	if len(result.Errors) > 0 {
		t.Fatalf("Unexpected parse errors: %v", result.Errors)
	}
	if len(result.Conditions) != 1 {
		t.Fatalf("Expected one grouped IN condition, got %+v", result.Conditions)
	}
	if result.Conditions[0].Negated {
		t.Fatalf("Expected outer NOT and !in to cancel, got %+v", result.Conditions)
	}
	if len(result.Conditions[0].Alternatives) != 2 {
		t.Fatalf("Expected grouped alternatives to survive, got %+v", result.Conditions[0])
	}
}

func TestIsValidFieldName(t *testing.T) {
	tests := []struct {
		input    string
		expected bool
	}{
		{"EventID", true},
		{"event_id", true},
		{"_private", true},
		{"Field123", true},
		{"Properties.Result", true},
		{"123field", false},
		{"field-name", false},
		{"", false},
		{"field name", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := isValidFieldName(tt.input)
			if result != tt.expected {
				t.Errorf("isValidFieldName(%q) = %v, expected %v", tt.input, result, tt.expected)
			}
		})
	}
}

func TestExtractValue(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{`"hello"`, "hello"},
		{`'world'`, "world"},
		{`@"C:\path"`, "C:\\path"},
		{`@'C:\path'`, "C:\\path"},
		{"plain", "plain"},
		{"  spaced  ", "spaced"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := extractValue(tt.input)
			if result != tt.expected {
				t.Errorf("extractValue(%q) = %q, expected %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestJoinExtraction_SimpleInner(t *testing.T) {
	query := `SecurityEvent
| where EventID == 4625
| join kind=inner (
    SecurityEvent
    | where EventID == 4624
    | project TargetUserName, LogonType
) on TargetUserName`

	result := ExtractConditions(query)

	if len(result.Joins) != 1 {
		t.Fatalf("Expected 1 join, got %d", len(result.Joins))
	}

	j := result.Joins[0]
	if j.Type != "inner" {
		t.Errorf("Expected join type 'inner', got %q", j.Type)
	}
	if len(j.JoinFields) != 1 || j.JoinFields[0] != "TargetUserName" {
		t.Errorf("Expected join fields [TargetUserName], got %v", j.JoinFields)
	}
	if j.Subsearch == nil {
		t.Fatal("Expected subsearch ParseResult, got nil")
	}
}

func TestJoinExtraction_LeftOuter(t *testing.T) {
	query := `SigninLogs
| where ResultType != "0"
| join kind=leftouter (
    SigninLogs
    | where ResultType == "0"
    | project UserPrincipalName, IPAddress
) on UserPrincipalName`

	result := ExtractConditions(query)

	if len(result.Joins) == 0 {
		t.Fatal("Expected at least 1 join")
	}

	j := result.Joins[0]
	if j.Type != "leftouter" {
		t.Errorf("Expected join type 'leftouter', got %q", j.Type)
	}
}

func TestJoinExtraction_TableReference(t *testing.T) {
	query := `SecurityEvent
| where EventID == 4688
| join kind=inner IdentityInfo on AccountObjectId`

	result := ExtractConditions(query)

	if len(result.Joins) == 0 {
		t.Fatal("Expected at least 1 join")
	}

	j := result.Joins[0]
	if j.RightTable != "IdentityInfo" {
		t.Errorf("Expected right table 'IdentityInfo', got %q", j.RightTable)
	}
	if j.Subsearch != nil {
		t.Error("Expected no subsearch for table reference join")
	}
}

func TestJoinExtraction_LeftRightSyntax(t *testing.T) {
	query := `T1
| where Status == "Failed"
| join kind=inner (T2 | where Active == true) on $left.UserID == $right.ID`

	result := ExtractConditions(query)

	if len(result.Joins) == 0 {
		t.Fatal("Expected at least 1 join")
	}

	j := result.Joins[0]
	if len(j.LeftFields) != 1 || j.LeftFields[0] != "UserID" {
		t.Errorf("Expected left fields [UserID], got %v", j.LeftFields)
	}
	if len(j.RightFields) != 1 || j.RightFields[0] != "ID" {
		t.Errorf("Expected right fields [ID], got %v", j.RightFields)
	}
}

func TestJoinExtraction_FieldProvenance(t *testing.T) {
	query := `SecurityEvent
| where EventID == 4625
| project TargetUserName, EventID
| join kind=inner (
    SecurityEvent
    | where EventID == 4624
    | project TargetUserName, LogonType, IpAddress
) on TargetUserName
| where LogonType == 10`

	result := ExtractConditions(query)

	if len(result.Joins) == 0 {
		t.Fatal("Expected at least 1 join")
	}

	tests := []struct {
		field    string
		expected FieldProvenance
	}{
		{"TargetUserName", ProvenanceJoinKey},
		{"LogonType", ProvenanceJoined},
		{"IpAddress", ProvenanceJoined},
		{"EventID", ProvenanceMain},
	}

	for _, tc := range tests {
		actual := ClassifyFieldProvenance(result, tc.field)
		if actual != tc.expected {
			t.Errorf("Field %q: expected provenance %q, got %q", tc.field, tc.expected, actual)
		}
	}
}

func TestJoinExtraction_BackwardCompatibility(t *testing.T) {
	// Verify that join right-side conditions don't leak into main conditions
	query := `T1
| where Status == "Failed"
| join kind=inner (T2 | where Active == true) on UserName`

	result := ExtractConditions(query)

	for _, c := range result.Conditions {
		if c.Field == "Active" {
			t.Error("Join right-side conditions should not appear in main conditions")
		}
	}

	// But they should be accessible via Joins
	if len(result.Joins) == 1 && result.Joins[0].Subsearch != nil {
		hasActive := false
		for _, c := range result.Joins[0].Subsearch.Conditions {
			if c.Field == "Active" {
				hasActive = true
			}
		}
		if !hasActive {
			t.Error("Expected Active condition in subsearch")
		}
	}
}

func TestIsnotempty_Extraction(t *testing.T) {
	query := `SecurityEvent | where isnotempty(InitiatingProcessFileName)`
	result := ExtractConditions(query)

	if len(result.Errors) > 0 {
		t.Fatalf("Unexpected errors: %v", result.Errors)
	}

	found := false
	for _, c := range result.Conditions {
		if c.Field == "InitiatingProcessFileName" && c.Operator == "isnotempty" {
			found = true
		}
	}
	if !found {
		t.Errorf("Expected isnotempty condition for InitiatingProcessFileName, got %v", result.Conditions)
	}
}

func TestIsnull_Extraction(t *testing.T) {
	query := `SecurityEvent | where isnull(UserName)`
	result := ExtractConditions(query)

	found := false
	for _, c := range result.Conditions {
		if c.Field == "UserName" && c.Operator == "isnull" {
			found = true
		}
	}
	if !found {
		t.Errorf("Expected isnull condition for UserName, got %v", result.Conditions)
	}
}
