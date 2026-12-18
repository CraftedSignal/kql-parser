package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// SearchPredicate is an opaque, source-preserved tabular search. Consumers must
// handle the search operator and its scope, or explicitly report it unsupported.
type SearchPredicate struct {
	// Dependency metadata is optional; the search text and output stay opaque.
	// SourceSpan contains the authored predicate in root-query UTF-8 byte coordinates.

	TabularInputs []ScalarTabularInput `json:"tabular_inputs,omitempty"`
	EnvironmentID string               `json:"environment_id,omitempty"`
	SourceSpan    *AuthoredSourceSpan  `json:"source_span,omitempty"`
	StageID       string               `json:"stage_id,omitempty"`
	InputScopeID  string               `json:"input_scope_id,omitempty"`
	Text          string               `json:"text"`
	Kind          string               `json:"kind,omitempty"`
	Scope         string               `json:"scope"`
	TableSources  []string             `json:"table_sources,omitempty"`
	PipeStage     int                  `json:"pipe_stage"`
	Pipeline      int                  `json:"pipeline"`
}

func cloneSearchPredicate(search *SearchPredicate, budget *parseBudget) *SearchPredicate {
	budget.step()
	if search == nil {
		return nil
	}
	budget.reserveOutput(1)
	budget.reserveMetadataStrings(0, search.StageID, search.InputScopeID)
	copy := *search
	copy.TableSources = cloneSemanticStrings(search.TableSources, budget)
	budget.reserveMetadataStrings(0, search.EnvironmentID)
	copy.TabularInputs = clonePredicateTabularInputs(search.TabularInputs, budget)
	if search.SourceSpan != nil {
		budget.reserveMetadata(1, 0)
		span := *search.SourceSpan
		copy.SourceSpan = &span
	}
	return &copy
}

func searchPredicateContext(ctx ISearchOperatorContext, budget *parseBudget) (*SearchPredicate, string) {
	budget.step()
	for parent := ctx.GetParent(); parent != nil; parent = parent.GetParent() {
		budget.step()
		if _, lookup := parent.(ILookupOperatorContext); lookup {
			return nil, "search inside lookup is unsupported"
		}
	}
	if ctx.SearchPredicate() == nil {
		return nil, "malformed search predicate"
	}
	budget.reserveOutput(1)
	search := &SearchPredicate{Text: kqlSourceText(ctx.SearchPredicate(), budget), Scope: "database"}
	if _, input := ctx.GetParent().(ITabularOperatorContext); input {
		search.Scope = "input"
	}
	if kind := ctx.SearchKind(); kind != nil {
		search.Kind = kind.Identifier().GetText()
		switch search.Kind {
		case "default", "case_insensitive", "case_sensitive":
		default:
			return nil, "unsupported search kind"
		}
	}
	if ctx.IN() != nil {
		if search.Scope == "input" {
			return nil, "search table scope cannot be combined with input"
		}
		search.Scope = "tables"
		if len(ctx.AllSearchTableSource()) == 0 {
			return nil, "search table scope is empty"
		}
		for _, selector := range ctx.AllSearchTableSource() {
			budget.step()
			if !validSearchTableSelector(selector, budget) {
				return nil, "unsupported search table selector"
			}
			budget.reserveOutput(1)
			search.TableSources = append(search.TableSources, kqlSourceText(selector, budget))
		}
	}
	return search, ""
}

func validSearchTableSelector(selector ISearchTableSourceContext, budget *parseBudget) bool {
	qualifiers := selector.AllSearchQualifier()
	if len(qualifiers) > 2 {
		return false
	}
	for index, qualifier := range qualifiers {
		budget.step()
		name := qualifier.Identifier().GetText()
		if name != "database" && name != "cluster" || name == "cluster" && index != 0 || index == 1 && name != "database" {
			return false
		}
	}
	for _, component := range selector.AllSearchTableComponent() {
		budget.step()
		if kqlSourceText(component, budget) != component.GetText() {
			return false
		}
	}
	return true
}

func validateKQLSearches(tree antlr.Tree, budget *parseBudget) (int, string) {
	budget.step()
	count := 0
	outerSearch := false
	if source, ok := tree.(ITabularSourceContext); ok && source.GetStart().GetTokenType() == KQLParserUNION && source.UnionOperator() == nil {
		for parent := source.GetParent(); parent != nil; parent = parent.GetParent() {
			budget.step()
			if _, withinSearch := parent.(ISearchPredicateContext); withinSearch {
				return 0, "malformed search union source"
			}
		}
	}
	if union, ok := tree.(IUnionTableContext); ok && union.SearchTableSource() != nil && !validSearchTableSelector(union.SearchTableSource(), budget) {
		return 0, "unsupported search table selector"
	}
	if search, ok := tree.(ISearchOperatorContext); ok {
		_, diagnostic := searchPredicateContext(search, budget)
		if diagnostic != "" {
			return 1, diagnostic
		}
		count, outerSearch = 1, true
	}
	for i := 0; i < tree.GetChildCount(); i++ {
		budget.step()
		found, diagnostic := validateKQLSearches(tree.GetChild(i), budget)
		if diagnostic != "" {
			return count + found, diagnostic
		}
		if !outerSearch {
			// The outer opaque Text owns descendant search syntax, but each
			// descendant still needs its own mode and scope validation.
			count += found
		}
	}
	return count, ""
}

func (e *conditionExtractor) EnterSearchOperator(ctx *SearchOperatorContext) {
	if e.inSubquery > 0 || e.inSearch > 0 || !e.ownsDataflow(ctx) {
		e.inSearch++
		return
	}
	e.inSearch++
	search, diagnostic := searchPredicateContext(ctx, e.budget)
	if diagnostic != "" {
		e.errors = append(e.errors, diagnostic)
		return
	}
	search.PipeStage, search.Pipeline = e.currentStage, e.currentPipeline()
	e.budget.reserveOutput(1)
	if e.searchLeaves == nil {
		e.searchLeaves = make(map[ISearchOperatorContext]*ConditionExpression)
	}
	e.searchLeaves[ctx] = &ConditionExpression{Operator: BooleanSearch, Search: search}
	e.budget.reserveOutput(1)
	e.searchOrder = append(e.searchOrder, ctx)
	e.commands = append(e.commands, "search")
}

func (e *conditionExtractor) ExitSearchOperator(ctx *SearchOperatorContext) {
	e.inSearch--
	if _, leading := ctx.GetParent().(ITabularSourceContext); leading && e.inSearch == 0 && e.inSubquery == 0 && e.ownsDataflow(ctx) {
		e.currentStage++
		if pipeline := e.currentPipeline(); pipeline >= 0 {
			e.pipelines[pipeline].Operators++
		}
	}
}

func equalSearchPredicate(a, b *SearchPredicate, budget *parseBudget) bool {
	budget.step()
	if a == nil || b == nil {
		return a == b
	}
	if a.EnvironmentID != b.EnvironmentID || (a.SourceSpan == nil) != (b.SourceSpan == nil) || a.SourceSpan != nil && *a.SourceSpan != *b.SourceSpan || !equalPredicateTabularInputs(a.TabularInputs, b.TabularInputs, budget) || a.Text != b.Text || a.Kind != b.Kind || a.Scope != b.Scope || a.PipeStage != b.PipeStage || a.Pipeline != b.Pipeline || a.StageID != b.StageID || a.InputScopeID != b.InputScopeID || len(a.TableSources) != len(b.TableSources) {
		return false
	}
	for i := range a.TableSources {
		budget.step()
		if a.TableSources[i] != b.TableSources[i] {
			return false
		}
	}
	return true
}

func searchSources(extractor *conditionExtractor, budget *parseBudget) []string {
	budget.step()
	var sources []string
	for index, pipeline := range extractor.pipelines {
		budget.step()
		source := pipeline.Source
		if index < len(extractor.inventorySources) {
			source = extractor.inventorySources[index]
		}
		if source != "" && !strings.EqualFold(source, "search") {
			budget.reserveOutput(1)
			sources = appendUnique(sources, source)
		}
	}
	for _, context := range extractor.searchOrder {
		budget.step()
		leaf := extractor.searchLeaves[context]
		for _, source := range leaf.Search.TableSources {
			budget.reserveOutput(1)
			sources = appendUnique(sources, source)
		}
	}
	return sources
}
