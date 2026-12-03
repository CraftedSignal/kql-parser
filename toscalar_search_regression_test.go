package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestInlineSearchIsValidAsToScalarTabularInput(t *testing.T) {
	queries := []struct {
		name            string
		query           string
		wantDataSources []string
		wantPatterns    []string
	}{
		{name: "direct", query: `T | extend X=toscalar(search 'x')`, wantDataSources: []string{"T"}},
		{name: "grouped", query: `T | extend X=toscalar((search 'x'))`, wantDataSources: []string{"T"}},
		{name: "explicit search source", query: `T | extend X=toscalar(search in (U) 'x')`, wantDataSources: []string{"T", "U"}},
		{name: "nested toscalar explicit search source", query: `T | extend X=toscalar(toscalar(search in (U) 'x'))`, wantDataSources: []string{"T", "U"}},
		{name: "optioned explicit source", query: `T | extend X=toscalar(search kind=case_sensitive in (U) 'x')`, wantDataSources: []string{"T", "U"}},
		{name: "wildcard explicit source", query: `T | extend X=toscalar(search kind=default in (U*) 'x')`, wantDataSources: []string{"T"}, wantPatterns: []string{"U*"}},
		{name: "grouped search pipeline", query: `T | extend X=toscalar(((search in (Logs,Other) 'x') | where A==1) | count)`, wantDataSources: []string{"T", "Logs", "Other"}},
		{name: "grouped optioned search pipeline", query: `T | extend X=toscalar(((search kind=case_sensitive in (Logs,Other) 'x') | where A==1) | count)`, wantDataSources: []string{"T", "Logs", "Other"}},
		{name: "grouped wildcard search pipeline", query: `T | extend X=toscalar(((search kind=default in (U*) 'x') | where A==1) | count)`, wantDataSources: []string{"T"}, wantPatterns: []string{"U*"}},
		{name: "grouped quoted physical search table", query: `T | extend X=toscalar((['search'] | count))`, wantDataSources: []string{"T", "search"}},
		{name: "direct piped search", query: `T | extend X=toscalar(search 'x' | count)`, wantDataSources: []string{"T"}},
		{name: "explicit piped search", query: `T | extend X=toscalar(search kind=case_sensitive in (U) 'x' | summarize count())`, wantDataSources: []string{"T", "U"}},
		{name: "nested pipeline scope", query: `T | extend X=toscalar(T | where a==toscalar(search 'x'))`, wantDataSources: []string{"T"}},
		{name: "leading let", query: `let U=search 'x'; T | extend X=toscalar(U)`, wantDataSources: []string{"T"}},
		{name: "nested scalar pipe not outer support", query: `T | extend X=toscalar(search in (U) a == toscalar(T | count))`, wantDataSources: []string{"T", "U"}},
		{name: "nested membership pipe not outer support", query: `T | extend X=toscalar(search in (U) a in ((T | where a>1)))`, wantDataSources: []string{"T", "U"}},
		{name: "quoted physical search table", query: `['search'] | count`, wantDataSources: []string{"search"}},
	}
	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			if diagnostics := Validate(tc.query); len(diagnostics) != 0 {
				t.Fatalf("Validate rejected Kusto-valid search input: %v", diagnostics)
			}
			if diagnostics := ValidateContext(context.Background(), tc.query); len(diagnostics) != 0 {
				t.Fatalf("ValidateContext rejected Kusto-valid search input: %v", diagnostics)
			}
			if diagnostics := ValidateBatch(tc.query); len(diagnostics) != 0 {
				t.Fatalf("ValidateBatch rejected Kusto-valid search input: %v", diagnostics)
			}
			if diagnostics := ValidateBatchContext(context.Background(), tc.query); len(diagnostics) != 0 {
				t.Fatalf("ValidateBatchContext rejected Kusto-valid search input: %v", diagnostics)
			}

			type observed struct {
				errors   []string
				flow     *QueryDataflow
				sources  []string
				patterns []string
			}
			extracted := ExtractConditions(tc.query)
			extractedContext := ExtractConditionsContext(context.Background(), tc.query)
			analyzed := AnalyzeQuery(tc.query)
			analyzedContext := AnalyzeQueryContext(context.Background(), tc.query)
			for name, result := range map[string]observed{
				"extract":         {extracted.Errors, extracted.Dataflow, extracted.DataSources, extracted.DataSourcePatterns},
				"extract context": {extractedContext.Errors, extractedContext.Dataflow, extractedContext.DataSources, extractedContext.DataSourcePatterns},
				"analyze":         {analyzed.Errors, analyzed.Dataflow, analyzed.DataSources, analyzed.DataSourcePatterns},
				"analyze context": {analyzedContext.Errors, analyzedContext.Dataflow, analyzedContext.DataSources, analyzedContext.DataSourcePatterns},
			} {
				joined := strings.Join(result.errors, " ")
				if strings.Contains(joined, "malformed or unsupported search syntax") {
					t.Errorf("%s treated valid nested search as malformed: %v", name, result.errors)
				}
				if result.flow != nil && result.flow.Complete {
					t.Errorf("%s published complete rowset dataflow for unrepresented toscalar input: %+v", name, result.flow)
				}
				if result.flow == nil && !strings.Contains(joined, "scalar subquery dataflow") {
					t.Errorf("%s omitted dataflow without explaining the unrepresented toscalar input: %v", name, result.errors)
				}
				if !reflect.DeepEqual(result.sources, tc.wantDataSources) {
					t.Errorf("%s sources = %q, want exact authored sources %q", name, result.sources, tc.wantDataSources)
				}
				if !reflect.DeepEqual(result.patterns, tc.wantPatterns) {
					t.Errorf("%s patterns = %q, want exact authored patterns %q", name, result.patterns, tc.wantPatterns)
				}
			}

			batch := ParseBatch(tc.query)
			if len(batch.Errors) != 0 || len(batch.Results) != 1 {
				t.Fatalf("ParseBatch failed to parse valid search input: %+v", batch)
			}
			if result := batch.Results[0].Result; result == nil || strings.Contains(strings.Join(result.Errors, " "), "malformed or unsupported search syntax") || result.Dataflow != nil && result.Dataflow.Complete {
				t.Errorf("ParseBatch result lost search validity or falsely completed dataflow: %+v", result)
			} else if !reflect.DeepEqual(result.DataSources, tc.wantDataSources) || !reflect.DeepEqual(result.DataSourcePatterns, tc.wantPatterns) {
				t.Errorf("ParseBatch inventory = sources %q patterns %q, want %q / %q", result.DataSources, result.DataSourcePatterns, tc.wantDataSources, tc.wantPatterns)
			}
			batchContext := ParseBatchContext(context.Background(), tc.query)
			if len(batchContext.Errors) != 0 || len(batchContext.Results) != 1 {
				t.Fatalf("ParseBatchContext failed to parse valid search input: %+v", batchContext)
			}
			if result := batchContext.Results[0].Result; result == nil || strings.Contains(strings.Join(result.Errors, " "), "malformed or unsupported search syntax") || result.Dataflow != nil && result.Dataflow.Complete {
				t.Errorf("ParseBatchContext result lost search validity or falsely completed dataflow: %+v", result)
			} else if !reflect.DeepEqual(result.DataSources, tc.wantDataSources) || !reflect.DeepEqual(result.DataSourcePatterns, tc.wantPatterns) {
				t.Errorf("ParseBatchContext inventory = sources %q patterns %q, want %q / %q", result.DataSources, result.DataSourcePatterns, tc.wantDataSources, tc.wantPatterns)
			}
		})
	}
}

func TestQuotedSearchTextInsideToScalarIsNotASearchOperator(t *testing.T) {
	query := `T | extend X=toscalar(print x='search')`
	if diagnostics := Validate(query); len(diagnostics) != 0 {
		t.Fatalf("Validate rejected scalar string: %v", diagnostics)
	}
	result := ExtractConditions(query)
	if strings.Contains(strings.Join(result.Errors, " "), "malformed or unsupported search syntax") {
		t.Fatalf("string literal was treated as a search operator: %v", result.Errors)
	}
	if result.Dataflow != nil && result.Dataflow.Complete {
		t.Fatalf("tabular print input was incorrectly reported as complete: %+v", result.Dataflow)
	}

	scalarQuery := `T | extend X=toscalar(tostring('search'))`
	if diagnostics := Validate(scalarQuery); len(diagnostics) != 0 {
		t.Fatalf("Validate rejected scalar function input: %v", diagnostics)
	}
	scalarResult := ExtractConditions(scalarQuery)
	if strings.Contains(strings.Join(scalarResult.Errors, " "), "malformed or unsupported search syntax") || scalarResult.Dataflow == nil || !scalarResult.Dataflow.Complete {
		t.Fatalf("scalar string containing 'search' changed search/dataflow handling: flow=%+v errors=%v", scalarResult.Dataflow, scalarResult.Errors)
	}
}

func TestNestedToScalarSearchRespectsParseControls(t *testing.T) {
	query := `T | extend X=toscalar(toscalar(search in (U) 'x'))`

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if errors := ValidateContext(canceled, query); len(errors) == 0 || !strings.Contains(strings.Join(errors, " "), "context canceled") {
		t.Fatalf("canceled nested toscalar query returned %v", errors)
	}

	limits := defaultParseLimits()
	limits.maxTokens = 10
	if errors := validateContext(context.Background(), query, limits); len(errors) == 0 || !strings.Contains(strings.Join(errors, " "), "parser limit exceeded: token count") {
		t.Fatalf("token-limited nested toscalar query returned %v", errors)
	}

	for _, malformed := range []string{
		`T | extend X=toscalar(toscalar(search in (U) 'x')`,
		`T | extend X=toscalar(toscalar(search in (U) 'x')))`,
	} {
		if errors := Validate(malformed); len(errors) == 0 {
			t.Errorf("accepted malformed nested toscalar query %q", malformed)
		}
	}
}

func TestToScalarAcceptsScalarExpressionArguments(t *testing.T) {
	for _, tc := range []struct {
		name           string
		query          string
		sources        []string
		wantIncomplete bool
	}{
		{name: "arithmetic", query: `T | extend X=toscalar(1+2)`, sources: []string{"T"}},
		{name: "function call", query: `T | extend X=toscalar(new_guid())`, sources: []string{"T"}},
		{name: "nested function call", query: `T | extend X=toscalar(strlen('x'))`, sources: []string{"T"}},
		{name: "tabular result in arithmetic", query: `T | extend X=toscalar(toscalar(U | count)+1)`, sources: []string{"T", "U"}, wantIncomplete: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if diagnostics := Validate(tc.query); len(diagnostics) != 0 {
				t.Fatalf("Validate rejected Kusto-valid scalar toscalar argument: %v", diagnostics)
			}
			result := AnalyzeQuery(tc.query)
			if !reflect.DeepEqual(result.DataSources, tc.sources) {
				t.Fatalf("source inventory = %q, want %q", result.DataSources, tc.sources)
			}
			if result.Dataflow == nil {
				if !tc.wantIncomplete || !strings.Contains(strings.Join(result.Errors, " "), "scalar subquery dataflow") {
					t.Fatalf("unexpected missing dataflow: %+v", result)
				}
				return
			}
			if tc.wantIncomplete && result.Dataflow.Complete {
				t.Fatalf("tabular result inside scalar expression published complete dataflow: %+v", result.Dataflow)
			}
			if !tc.wantIncomplete && (!result.Dataflow.Complete || len(result.Errors) != 0) {
				t.Fatalf("scalar-only toscalar argument was not complete: flow=%+v errors=%v", result.Dataflow, result.Errors)
			}
		})
	}
}

func TestInlinePipedSearchFragmentUsesItsNestedDataflowStage(t *testing.T) {
	query := `T | extend X=toscalar(search in (U) 'x' | where a>1) | where a==2`
	result := AnalyzeQuery(query)
	if result.Dataflow == nil {
		t.Fatalf("expected incomplete dataflow with represented nested search pipeline: %v", result.Errors)
	}
	var leaves []*SearchPredicate
	for _, fragment := range result.ExpressionFragments {
		leaves = append(leaves, semanticSearchLeaves(fragment)...)
	}
	if len(leaves) != 1 {
		t.Fatalf("search fragments = %d, want one", len(leaves))
	}
	leaf := leaves[0]
	for _, stage := range result.Dataflow.Stages {
		if stage.Command != "search" {
			continue
		}
		if leaf.Pipeline != stage.Pipeline || leaf.StageID != stage.ID || len(stage.Inputs) == 0 || leaf.InputScopeID != stage.Inputs[0].ScopeID {
			t.Fatalf("search fragment provenance = pipeline %d stage %q input %q; search stage = %+v", leaf.Pipeline, leaf.StageID, leaf.InputScopeID, stage)
		}
		return
	}
	t.Fatalf("no search stage in dataflow: %+v", result.Dataflow.Stages)
}

func TestGroupedSearchPipelineDoesNotBorrowOuterStageProvenance(t *testing.T) {
	query := `T | extend X=toscalar((search 'x') | where A==1 | count)`
	result := AnalyzeQuery(query)
	if result.Dataflow == nil || result.Dataflow.Complete {
		t.Fatalf("expected incomplete grouped-search dataflow: %+v errors=%v", result.Dataflow, result.Errors)
	}
	var leaves []*SearchPredicate
	for _, fragment := range result.ExpressionFragments {
		leaves = append(leaves, semanticSearchLeaves(fragment)...)
	}
	if len(leaves) != 1 {
		t.Fatalf("search fragments = %d, want one", len(leaves))
	}
	leaf := leaves[0]
	if leaf.StageID != "" || leaf.InputScopeID != "" {
		t.Fatalf("unrepresented nested search borrowed stage provenance: pipeline=%d stage=%q input=%q", leaf.Pipeline, leaf.StageID, leaf.InputScopeID)
	}
}

func TestSiblingInlineSearchFragmentsKeepDistinctStageProvenance(t *testing.T) {
	query := `T | extend X=toscalar(search 'x' | where A==1), Y=toscalar(search 'y' | where B==2)`
	result := AnalyzeQuery(query)
	if result.Dataflow == nil {
		t.Fatalf("expected dataflow: %v", result.Errors)
	}
	var leaves []*SearchPredicate
	for _, fragment := range result.ExpressionFragments {
		leaves = append(leaves, semanticSearchLeaves(fragment)...)
	}
	if len(leaves) != 2 {
		t.Fatalf("search fragments = %d, want two", len(leaves))
	}
	seen := make(map[string]bool)
	for _, leaf := range leaves {
		var found *DataflowStage
		for i := range result.Dataflow.Stages {
			stage := &result.Dataflow.Stages[i]
			if stage.ID == leaf.StageID {
				found = stage
				break
			}
		}
		if found == nil || found.Pipeline != leaf.Pipeline || len(found.Inputs) == 0 || found.Inputs[0].ScopeID != leaf.InputScopeID {
			t.Fatalf("search fragment provenance has no matching stage: pipeline=%d stage=%q input=%q", leaf.Pipeline, leaf.StageID, leaf.InputScopeID)
		}
		if seen[leaf.StageID] {
			t.Fatalf("sibling search fragments share stage %q", leaf.StageID)
		}
		seen[leaf.StageID] = true
	}
}

func TestGroupedSearchPipelineRetainsParentInventoryWithOpaqueLocalOutput(t *testing.T) {
	query := `T | extend X=toscalar((search 'x') | count)`
	if diagnostics := Validate(query); len(diagnostics) != 0 {
		t.Fatalf("Validate rejected the Kusto-valid grouped search pipeline: %v", diagnostics)
	}
	check := func(name string, errors []string, flow *QueryDataflow, sources []string) {
		if len(errors) != 0 {
			t.Errorf("%s failed extraction: %v", name, errors)
		}
		if !reflect.DeepEqual(sources, []string{"T"}) {
			t.Errorf("%s source inventory = %q, want [T]", name, sources)
		}
		if flow == nil || flow.Complete {
			t.Errorf("%s did not mark unrepresented nested search output incomplete", name)
		}
	}
	extracted := ExtractConditions(query)
	check("extract", extracted.Errors, extracted.Dataflow, extracted.DataSources)
	analyzed := AnalyzeQuery(query)
	check("analyze", analyzed.Errors, analyzed.Dataflow, analyzed.DataSources)
}

func TestNestedToScalarSearchIsAcceptedWithoutCompleteDataflow(t *testing.T) {
	query := `T | extend X=toscalar(toscalar(search in (U) 'x'))`
	if diagnostics := Validate(query); len(diagnostics) != 0 {
		t.Fatalf("Validate rejected Kusto-valid nested toscalar search: %v", diagnostics)
	}
	result := AnalyzeQuery(query)
	if !reflect.DeepEqual(result.DataSources, []string{"T", "U"}) {
		t.Fatalf("nested toscalar source inventory = %q, want [T U]", result.DataSources)
	}
	if result.Dataflow != nil && result.Dataflow.Complete {
		t.Fatalf("nested toscalar search published complete dataflow: %+v", result.Dataflow)
	}
	if result.Dataflow == nil && !strings.Contains(strings.Join(result.Errors, " "), "scalar subquery dataflow") {
		t.Fatalf("nested toscalar search omitted both dataflow and its fail-closed diagnostic: %+v", result)
	}
}

func TestMalformedSearchInsideToScalarRemainsRejected(t *testing.T) {
	query := `T | extend X=toscalar(search in (T U) 'x')`
	if diagnostics := Validate(query); len(diagnostics) == 0 {
		t.Fatal("Validate accepted malformed search selector inside toscalar")
	}
	if diagnostics := ValidateBatch(query); len(diagnostics) == 0 {
		t.Fatal("ValidateBatch accepted malformed search selector inside toscalar")
	}
}
