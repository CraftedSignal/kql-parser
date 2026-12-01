package kql

// SemanticMvApplyPredicateScope exposes local Boolean leaves without indexes.
// Header, span, local-stage, and nesting contracts match MvApplyPredicateScope.
type SemanticMvApplyPredicateScope struct {
	StageID              string                          `json:"stage_id"`
	SourceSpan           AuthoredSourceSpan              `json:"source_span"`
	BodySpan             AuthoredSourceSpan              `json:"body_span"`
	ExpandedColumns      []MvApplyExpandedColumn         `json:"expanded_columns,omitempty"`
	ItemIndexPresent     bool                            `json:"item_index_present,omitempty"`
	ItemIndex            string                          `json:"item_index,omitempty"`
	RowLimit             string                          `json:"row_limit,omitempty"`
	Conditions           []Condition                     `json:"conditions,omitempty"`
	Expression           *SemanticExpression             `json:"expression,omitempty"`
	ExpressionFragments  []*SemanticExpression           `json:"expression_fragments,omitempty"`
	ExpressionIncomplete bool                            `json:"expression_incomplete,omitempty"`
	Pipelines            []Pipeline                      `json:"pipelines,omitempty"`
	Stages               []MvApplyLocalStage             `json:"stages,omitempty"`
	Scopes               []SemanticMvApplyPredicateScope `json:"scopes,omitempty"`
	Warnings             []string                        `json:"warnings,omitempty"`
	Errors               []string                        `json:"errors,omitempty"`
}

func semanticMvApplyPredicateScopes(scopes []MvApplyPredicateScope, budget *parseBudget, depth int) []SemanticMvApplyPredicateScope {
	if len(scopes) == 0 {
		return nil
	}
	limit := defaultParseLimits().maxNestingDepth
	if budget != nil {
		limit = budget.limits.maxNestingDepth
	}
	if depth > limit {
		sourceAbort("cyclic or excessive mv-apply predicate scopes")
	}
	budget.reserveMetadata(len(scopes), 0)
	result := make([]SemanticMvApplyPredicateScope, 0, len(scopes))
	for _, scope := range scopes {
		budget.step()
		budget.reserveMetadataStrings(0, scope.StageID, scope.ItemIndex, scope.RowLimit)
		conditions := cloneSemanticConditions(scope.Conditions, budget)
		out := SemanticMvApplyPredicateScope{StageID: scope.StageID, SourceSpan: scope.SourceSpan, BodySpan: scope.BodySpan, ItemIndex: scope.ItemIndex, ItemIndexPresent: scope.ItemIndexPresent, RowLimit: scope.RowLimit, Conditions: conditions, ExpressionIncomplete: scope.ExpressionIncomplete, Pipelines: clonePartitionPipelines(scope.Pipelines, budget), Warnings: cloneDataflowStrings(scope.Warnings, budget), Errors: cloneDataflowStrings(scope.Errors, budget)}
		out.Expression = semanticExpressionFromParseExpression(scope.Expression, conditions, budget)
		for _, fragment := range scope.ExpressionFragments {
			budget.step()
			if converted := semanticExpressionFromParseExpression(fragment, conditions, budget); converted != nil {
				budget.reserveOutput(1)
				out.ExpressionFragments = append(out.ExpressionFragments, converted)
			}
		}
		budget.reserveMetadata(len(scope.ExpandedColumns)+len(scope.Stages), 0)
		out.ExpandedColumns = append([]MvApplyExpandedColumn(nil), scope.ExpandedColumns...)
		for _, column := range out.ExpandedColumns {
			budget.reserveMetadataStrings(0, column.Name, column.Expression, column.ElementType)
		}
		out.Stages = append([]MvApplyLocalStage(nil), scope.Stages...)
		for _, stage := range out.Stages {
			budget.reserveMetadataStrings(0, stage.ID, stage.Command, stage.Source)
		}
		out.Scopes = semanticMvApplyPredicateScopes(scope.Scopes, budget, depth+1)
		result = append(result, out)
	}
	return result
}
