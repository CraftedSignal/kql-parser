package kql

import (
	"context"
	"errors"
)

// SemanticQuery is the parser-owned semantic view of a KQL query.
// It resolves ANTLR/listener output into stable condition-bearing nodes so
// callers do not need to understand parse-tree details or condition indexes.
type SemanticQuery struct {
	RootSource         *RootSource                `json:"root_source,omitempty"`
	BindingGraph       *SemanticQueryBindingGraph `json:"binding_graph,omitempty"`
	Dataflow           *QueryDataflow             `json:"dataflow,omitempty"`
	Warnings           []string                   `json:"warnings,omitempty"`
	Aggregations       []Aggregation              `json:"aggregations,omitempty"`
	Pipelines          []Pipeline                 `json:"pipelines,omitempty"`
	GroupByExpressions []string                   `json:"group_by_expressions,omitempty"`
	Conditions         []Condition                `json:"conditions,omitempty"`
	Expression         *SemanticExpression        `json:"expression,omitempty"`
	// ExpressionFragments retains filter-local Boolean trees when one complete
	// Expression cannot be represented. No connective is implied between them.
	ExpressionFragments []*SemanticExpression `json:"expression_fragments,omitempty"`
	// ExpressionIncomplete means no complete Boolean expression is published
	// because its cross-pipeline logic cannot be represented by a single tree.
	ExpressionIncomplete bool `json:"expression_incomplete,omitempty"`
	// PartitionPredicateScopes retains direct-root partition-body predicates
	// under their parent stage, separate from the root expression.
	PartitionPredicateScopes []SemanticPartitionPredicateScope `json:"partition_predicate_scopes,omitempty"`
	// MvApplyPredicateScopes keeps expanded-subtable filters separate from root predicates.
	MvApplyPredicateScopes []SemanticMvApplyPredicateScope `json:"mv_apply_predicate_scopes,omitempty"`
	DataSources            []string                        `json:"data_sources,omitempty"` // Bounded authored physical-source inventory; ordinary let RHSs are included even if unused or shadowed. Not runtime-resolved.
	DataSourcePatterns     []string                        `json:"data_source_patterns,omitempty"`
	LetDeclarations        []SemanticLetDeclaration        `json:"let_declarations,omitempty"`
	LetStatements          []LetStatement                  `json:"let_statements,omitempty"`
	ComputedFields         map[string]string               `json:"computed_fields,omitempty"`
	ComputedExpressions    map[string]string               `json:"computed_expressions,omitempty"`
	GroupByFields          []string                        `json:"group_by_fields,omitempty"`
	Commands               []string                        `json:"commands,omitempty"`
	ProjectedFields        []string                        `json:"projected_fields,omitempty"`
	Joins                  []SemanticJoin                  `json:"joins,omitempty"`
	Errors                 []string                        `json:"errors,omitempty"`
}

// SemanticPartitionPredicateScope holds the semantic Boolean view of one
// parenthesized implicit-source partition body, including authored incomplete
// lexical context.
type SemanticPartitionPredicateScope struct {
	StageID              string                `json:"stage_id"`
	SourceSpan           AuthoredSourceSpan    `json:"source_span"`
	BodySpan             AuthoredSourceSpan    `json:"body_span"`
	Body                 string                `json:"body,omitempty"`
	LetContextSource     string                `json:"let_context_source,omitempty"`
	LetContext           []LetStatement        `json:"let_context,omitempty"`
	UnresolvedLetNames   []string              `json:"unresolved_let_names,omitempty"`
	LetContextIncomplete bool                  `json:"let_context_incomplete,omitempty"`
	Conditions           []Condition           `json:"conditions,omitempty"`
	Expression           *SemanticExpression   `json:"expression,omitempty"`
	ExpressionFragments  []*SemanticExpression `json:"expression_fragments,omitempty"`
	ExpressionIncomplete bool                  `json:"expression_incomplete,omitempty"`
	Pipelines            []Pipeline            `json:"pipelines,omitempty"`
	Warnings             []string              `json:"warnings,omitempty"`
	Errors               []string              `json:"errors,omitempty"`
}

// SemanticExpression preserves boolean grouping while pointing directly at
// semantic conditions instead of parser-internal condition indexes.
type SemanticExpression struct {
	Operator  BooleanOperator       `json:"operator"`
	Scalar    *ScalarPredicate      `json:"scalar,omitempty"`
	Search    *SearchPredicate      `json:"search,omitempty"`
	Condition *Condition            `json:"condition,omitempty"`
	Children  []*SemanticExpression `json:"children,omitempty"`
}

// SemanticJoin is the parser-owned semantic view of a KQL join.
type SemanticJoin struct {
	Type          string         `json:"type"`
	JoinFields    []string       `json:"join_fields,omitempty"`
	LeftFields    []string       `json:"left_fields,omitempty"`
	RightFields   []string       `json:"right_fields,omitempty"`
	RightTable    string         `json:"right_table,omitempty"`
	Subquery      *SemanticQuery `json:"subquery,omitempty"`
	PipeStage     int            `json:"pipe_stage"`
	ExposedFields []string       `json:"exposed_fields,omitempty"`
}

// AnalyzeQuery parses a KQL query and returns the parser-owned semantic model.
func AnalyzeQuery(query string) *SemanticQuery {
	return AnalyzeQueryContext(context.Background(), query)
}

// AnalyzeQueryContext shares caller cancellation and parser limits through
// extraction and semantic conversion, including recursive subqueries.
func AnalyzeQueryContext(ctx context.Context, query string) *SemanticQuery {
	return analyzeQueryContext(ctx, query, defaultParseLimits())
}

// AnalyzeQueryWithDeclarations opts into the semantic declaration-local model.
// Extra extraction and semantic copies share this call's normal parser limits.
func AnalyzeQueryWithDeclarations(query string) *SemanticQuery {
	return AnalyzeQueryWithDeclarationsContext(context.Background(), query)
}

// AnalyzeQueryWithDeclarationsContext also applies caller cancellation.
func AnalyzeQueryWithDeclarationsContext(ctx context.Context, query string) *SemanticQuery {
	return analyzeQueryContextOptions(ctx, query, defaultParseLimits(), true)
}

func analyzeQueryContext(ctx context.Context, query string, limits parseLimits) *SemanticQuery {
	return analyzeQueryContextOptions(ctx, query, limits, false)
}

func analyzeQueryContextOptions(ctx context.Context, query string, limits parseLimits, declarations bool) (result *SemanticQuery) {
	defer func() {
		if value := recover(); value != nil {
			err := parseFailure(value)
			result = &SemanticQuery{Errors: []string{err.Error()}, ExpressionIncomplete: errors.Is(err, errInvalidUTF8) || isPredicateSyntaxError(err)}
		}
	}()
	budget, cancel := newParseBudget(ctx, limits)
	defer cancel()
	budget.includeLetDeclarations = declarations
	result = semanticFromExtraction(extractConditionsInternal(query, budget), budget)
	budget.check()
	return result
}

// semanticFromExtraction normalizes parser extraction output into the
// parser-owned semantic model.
func semanticFromExtraction(result *ParseResult, budget *parseBudget) *SemanticQuery {
	budget.step()
	if result == nil {
		return nil
	}

	budget.reserveOutput(1 + len(result.LetStatements))
	semantic := &SemanticQuery{
		RootSource:           cloneRootSource(result.RootSource, budget),
		Dataflow:             cloneQueryDataflow(result.Dataflow, budget),
		BindingGraph:         semanticQueryBindingGraph(result.BindingGraph, budget),
		Warnings:             cloneDataflowStrings(result.Warnings, budget),
		GroupByExpressions:   cloneDataflowStrings(result.GroupByExpressions, budget),
		Conditions:           cloneSemanticConditions(result.Conditions, budget),
		ExpressionIncomplete: result.ExpressionIncomplete,
		DataSources:          cloneSemanticStrings(result.DataSources, budget),
		DataSourcePatterns:   cloneSemanticStrings(result.DataSourcePatterns, budget),
		LetStatements:        append([]LetStatement(nil), result.LetStatements...),
		ComputedFields:       cloneSemanticStringMap(result.ComputedFields, budget),
		ComputedExpressions:  cloneSemanticStringMap(result.ComputedExpressions, budget),
		GroupByFields:        cloneSemanticStrings(result.GroupByFields, budget),
		Commands:             cloneSemanticStrings(result.Commands, budget),
		ProjectedFields:      cloneSemanticStrings(result.ProjectedFields, budget),
		Errors:               cloneSemanticStrings(result.Errors, budget),
	}
	if len(result.Aggregations) != 0 {
		budget.reserveMetadata(len(result.Aggregations), 0)
		for _, aggregation := range result.Aggregations {
			budget.step()
			budget.reserveMetadataStrings(0, aggregation.StageID, aggregation.BindingID, aggregation.Function, aggregation.Field, aggregation.Column)
		}
		semantic.Aggregations = append([]Aggregation(nil), result.Aggregations...)
		for i := range semantic.Aggregations {
			semantic.Aggregations[i].Result = cloneAggregationResult(result.Aggregations[i].Result, budget)
		}
	}
	if len(result.Pipelines) != 0 {
		budget.reserveMetadata(len(result.Pipelines), 0)
		for _, pipeline := range result.Pipelines {
			budget.step()
			budget.reserveMetadataStrings(0, pipeline.Operator, pipeline.Source)
		}
		semantic.Pipelines = append([]Pipeline(nil), result.Pipelines...)
	}
	semantic.Expression = semanticExpressionFromParseExpression(result.Expression, semantic.Conditions, budget)
	if len(result.ExpressionFragments) != 0 {
		budget.reserveOutput(len(result.ExpressionFragments))
		for _, fragment := range result.ExpressionFragments {
			budget.step()
			if converted := semanticExpressionFromParseExpression(fragment, semantic.Conditions, budget); converted != nil {
				semantic.ExpressionFragments = append(semantic.ExpressionFragments, converted)
			}
		}
	}
	if semantic.Expression == nil && !result.ExpressionIncomplete {
		semantic.Expression = semanticExpressionFromConditions(semantic.Conditions, budget)
	}
	if len(result.LetDeclarations) != 0 {
		budget.reserveMetadata(len(result.LetDeclarations), 0)
		semantic.LetDeclarations = make([]SemanticLetDeclaration, 0, len(result.LetDeclarations))
		for _, declaration := range result.LetDeclarations {
			budget.step()
			budget.reserveMetadataStrings(0, declaration.Name, declaration.Diagnostic)
			var aliasOf *int
			if declaration.AliasOf != nil {
				budget.reserveMetadata(1, 0)
				aliasOf = new(int)
				*aliasOf = *declaration.AliasOf
			}
			var dependency *LetSourceDependency
			if declaration.SourceDependency != nil {
				budget.reserveMetadataStrings(1, declaration.SourceDependency.InputScopeID, declaration.SourceDependency.OutputScopeID)
				copy := *declaration.SourceDependency
				dependency = &copy
			}
			semantic.LetDeclarations = append(semantic.LetDeclarations, SemanticLetDeclaration{SourceDependency: dependency, Ordinal: declaration.Ordinal, AliasOf: aliasOf, Name: declaration.Name, Diagnostic: declaration.Diagnostic, Result: semanticFromExtraction(declaration.Result, budget)})
		}
	}
	semantic.Joins = semanticJoinsFromParseJoins(result.Joins, budget)
	semantic.PartitionPredicateScopes = semanticPartitionPredicateScopesFromExtraction(result.PartitionPredicateScopes, budget)
	semantic.MvApplyPredicateScopes = semanticMvApplyPredicateScopes(result.MvApplyPredicateScopes, budget, 0)
	return semantic
}

func semanticPartitionPredicateScopesFromExtraction(scopes []PartitionPredicateScope, budget *parseBudget) []SemanticPartitionPredicateScope {
	if len(scopes) == 0 {
		return nil
	}
	budget.reserveOutput(len(scopes))
	result := make([]SemanticPartitionPredicateScope, 0, len(scopes))
	for _, scope := range scopes {
		budget.step()
		budget.reserveMetadataStrings(0, scope.StageID, scope.Body, scope.LetContextSource)
		conditions := cloneSemanticConditions(scope.Conditions, budget)
		semantic := SemanticPartitionPredicateScope{
			StageID:              scope.StageID,
			SourceSpan:           scope.SourceSpan,
			BodySpan:             scope.BodySpan,
			Body:                 scope.Body,
			LetContextSource:     scope.LetContextSource,
			LetContext:           clonePartitionLetContext(scope.LetContext, budget),
			UnresolvedLetNames:   cloneDataflowStrings(scope.UnresolvedLetNames, budget),
			LetContextIncomplete: scope.LetContextIncomplete,
			Conditions:           conditions,
			ExpressionIncomplete: scope.ExpressionIncomplete,
			Pipelines:            clonePartitionPipelines(scope.Pipelines, budget),
			Warnings:             cloneDataflowStrings(scope.Warnings, budget),
			Errors:               cloneDataflowStrings(scope.Errors, budget),
		}
		semantic.Expression = semanticExpressionFromParseExpression(scope.Expression, conditions, budget)
		for _, fragment := range scope.ExpressionFragments {
			budget.step()
			if converted := semanticExpressionFromParseExpression(fragment, conditions, budget); converted != nil {
				budget.reserveOutput(1)
				semantic.ExpressionFragments = append(semantic.ExpressionFragments, converted)
			}
		}
		result = append(result, semantic)
	}
	return result
}

func clonePartitionPipelines(pipelines []Pipeline, budget *parseBudget) []Pipeline {
	if len(pipelines) == 0 {
		return nil
	}
	budget.reserveMetadata(len(pipelines), 0)
	result := append([]Pipeline(nil), pipelines...)
	for i := range result {
		budget.step()
		budget.reserveMetadataStrings(0, result[i].Operator)
		result[i].Source = ""
	}
	return result
}

func semanticExpressionFromParseExpression(expression *ConditionExpression, conditions []Condition, budget *parseBudget) *SemanticExpression {
	budget.step()
	if expression == nil {
		return nil
	}

	switch expression.Operator {
	case BooleanSearch:
		budget.reserveOutput(1)
		return &SemanticExpression{Operator: BooleanSearch, Search: cloneSearchPredicate(expression.Search, budget)}
	case BooleanScalar:
		budget.reserveOutput(1)
		return &SemanticExpression{Operator: BooleanScalar, Scalar: cloneScalarPredicate(expression.Scalar, budget)}
	case BooleanCondition:
		if expression.ConditionIndex < 0 || expression.ConditionIndex >= len(conditions) {
			return nil
		}
		budget.reserveOutput(1)
		return &SemanticExpression{
			Operator:  BooleanCondition,
			Condition: cloneSemanticCondition(conditions[expression.ConditionIndex], budget),
		}
	case BooleanAnd, BooleanOr:
		budget.reserveOutput(1 + len(expression.Children))
		converted := &SemanticExpression{Operator: expression.Operator}
		for _, child := range expression.Children {
			budget.step()
			childExpression := semanticExpressionFromParseExpression(child, conditions, budget)
			if childExpression == nil {
				return nil
			}
			converted.Children = append(converted.Children, childExpression)
		}
		if len(converted.Children) == 0 {
			return nil
		}
		return converted
	default:
		return nil
	}
}

func semanticExpressionFromConditions(conditions []Condition, budget *parseBudget) *SemanticExpression {
	budget.step()
	if len(conditions) == 0 {
		return nil
	}
	var expression *SemanticExpression
	for index := range conditions {
		budget.step()
		budget.reserveOutput(1)
		leaf := &SemanticExpression{Operator: BooleanCondition, Condition: cloneSemanticCondition(conditions[index], budget)}
		if expression == nil {
			expression = leaf
			continue
		}
		operator := BooleanAnd
		if conditions[index].LogicalOp == "OR" {
			operator = BooleanOr
		}
		expression = combineSemanticExpressions(operator, expression, leaf, budget)
	}
	return expression
}

func combineSemanticExpressions(operator BooleanOperator, left, right *SemanticExpression, budget *parseBudget) *SemanticExpression {
	budget.step()
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	budget.reserveOutput(1)
	combined := &SemanticExpression{Operator: operator}
	if left.Operator == operator && left.Condition == nil {
		budget.reserveOutput(len(left.Children))
		combined.Children = append(combined.Children, left.Children...)
	} else {
		budget.reserveOutput(1)
		combined.Children = append(combined.Children, left)
	}
	if right.Operator == operator && right.Condition == nil {
		budget.reserveOutput(len(right.Children))
		combined.Children = append(combined.Children, right.Children...)
	} else {
		budget.reserveOutput(1)
		combined.Children = append(combined.Children, right)
	}
	return combined
}

func semanticJoinsFromParseJoins(joins []JoinInfo, budget *parseBudget) []SemanticJoin {
	budget.step()
	if len(joins) == 0 {
		return nil
	}
	budget.reserveOutput(len(joins))
	out := make([]SemanticJoin, 0, len(joins))
	for _, join := range joins {
		budget.step()
		out = append(out, SemanticJoin{
			Type:          join.Type,
			JoinFields:    cloneSemanticStrings(join.JoinFields, budget),
			LeftFields:    cloneSemanticStrings(join.LeftFields, budget),
			RightFields:   cloneSemanticStrings(join.RightFields, budget),
			RightTable:    join.RightTable,
			Subquery:      semanticFromExtraction(join.Subsearch, budget),
			PipeStage:     join.PipeStage,
			ExposedFields: cloneSemanticStrings(join.ExposedFields, budget),
		})
	}
	return out
}

func cloneSemanticConditions(conditions []Condition, budget *parseBudget) []Condition {
	budget.step()
	if len(conditions) == 0 {
		return nil
	}
	budget.reserveOutput(len(conditions))
	out := make([]Condition, len(conditions))
	for i, condition := range conditions {
		budget.step()
		out[i] = *cloneSemanticConditionReserved(condition, budget, true)
	}
	return out
}

func cloneSemanticCondition(condition Condition, budget *parseBudget) *Condition {
	return cloneSemanticConditionReserved(condition, budget, false)
}

func cloneSemanticConditionReserved(condition Condition, budget *parseBudget, reserved bool) *Condition {
	budget.step()
	if !reserved {
		budget.reserveOutput(1)
	}
	budget.reserveMetadataStrings(0, condition.StageID, condition.InputScopeID)
	copy := condition
	copy.Alternatives = cloneSemanticStrings(condition.Alternatives, budget)
	copy.RHS = cloneOperand(condition.RHS, budget)
	copy.FieldBinding = cloneFieldBindingRef(condition.FieldBinding, budget)
	return &copy
}

func cloneSemanticStrings(values []string, budget *parseBudget) []string {
	budget.step()
	if len(values) == 0 {
		return nil
	}
	budget.reserveOutput(len(values))
	return append([]string(nil), values...)
}

func cloneSemanticStringMap(values map[string]string, budget *parseBudget) map[string]string {
	budget.step()
	if len(values) == 0 {
		return nil
	}
	budget.reserveOutput(len(values))
	out := make(map[string]string, len(values))
	for key, value := range values {
		budget.step()
		out[key] = value
	}
	return out
}
