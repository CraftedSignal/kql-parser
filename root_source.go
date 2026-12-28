package kql

// RootSource is an authenticated physical table at the root of one parsed
// query. ScopeID identifies its input field scope; it does not assert that the
// table exists or that the parser knows its schema.
type RootSource struct {
	Name       string             `json:"name"`
	Pipeline   int                `json:"pipeline"`
	ScopeID    string             `json:"scope_id"`
	SourceSpan AuthoredSourceSpan `json:"source_span"`
}

func authenticateRootPhysicalSource(query IQueryContext, owners *kqlSourceOwners, extractor *conditionExtractor, flow *QueryDataflow, letStatements []LetStatement, budget *parseBudget) *RootSource {
	budget.step()
	if query == nil || owners == nil || owners.source == nil || extractor == nil || flow == nil || !flow.Complete || len(letStatements) != 0 {
		return nil
	}
	tabular, ok := query.TabularExpression().(*TabularExpressionContext)
	if !ok || tabular == nil || len(query.AllStatement()) != 0 || tabular.TabularSource() == nil {
		return nil
	}
	source := tabular.TabularSource()
	tableName := source.TableName()
	if tableName == nil || len(source.AllPostfixOperator()) != 0 || tableName.QualifiedTableName() != nil || tableName.DatabaseTableName() != nil {
		return nil
	}
	if tableName.Identifier() == nil && tableName.QUOTED_IDENTIFIER() == nil {
		return nil
	}
	for _, operator := range tabular.AllTabularOperator() {
		budget.step()
		if operator.JoinOperator() != nil || operator.UnionOperator() != nil {
			return nil
		}
	}
	if extractor.constructorSource(source).command != "" {
		return nil
	}

	ownerID, ok := owners.Queries[tabular]
	if !ok || ownerID != owners.source.SelectedOwnerID || ownerID < 0 || ownerID >= len(owners.source.Occurrences) {
		return nil
	}
	owner := owners.source.Occurrences[ownerID]
	if owner.ID != ownerID || owner.Kind != "query" {
		return nil
	}
	pipeline, ok := extractor.dataflowPipelines[tabular]
	if !ok || pipeline != extractor.queryPipeline || pipeline < 0 || pipeline >= len(extractor.pipelines) || extractor.pipelines[pipeline].Parent != -1 {
		return nil
	}

	authored, ok := owners.authoredContext(tableName, budget)
	if !ok {
		return nil
	}
	normalizedSpan, ok := owners.contextSpan(tableName)
	if !ok {
		return nil
	}
	authoredSpan, ok := owners.authoredOrigin(normalizedSpan, budget)
	if !ok || authoredSpan.Start < owner.Span.Start || authoredSpan.End > owner.Span.End || authoredSpan.Start < 0 || authoredSpan.End > len(owners.source.Original) || owners.source.Original[authoredSpan.Start:authoredSpan.End] != authored {
		return nil
	}
	var name string
	if tableName.QUOTED_IDENTIFIER() != nil {
		var ok bool
		name, ok = decodedColumnName(authored, budget)
		if !ok {
			return nil
		}
	} else if identifier := tableName.Identifier(); identifier != nil && authored == identifier.GetText() {
		name = identifier.GetText()
	}
	if name == "" {
		return nil
	}
	if extractor.letNames[name] {
		return nil
	}

	scopeID, ok := authenticatedRootInputScope(flow, pipeline, budget)
	if !ok {
		return nil
	}
	budget.reserveOutput(1)
	budget.reserveMetadataStrings(1, name, scopeID)
	return &RootSource{Name: name, Pipeline: pipeline, ScopeID: scopeID, SourceSpan: AuthoredSourceSpan{StartByte: authoredSpan.Start, EndByte: authoredSpan.End}}
}

func authenticatedRootInputScope(flow *QueryDataflow, pipeline int, budget *parseBudget) (string, bool) {
	budget.step()
	if flow == nil || !flow.Complete || flow.OutputScopeID == "" {
		return "", false
	}
	var sourceScope *FieldScope
	for i := range flow.Scopes {
		budget.step()
		scope := &flow.Scopes[i]
		if scope.Pipeline != pipeline || scope.Mode != "input" || scope.ParentID != "" {
			continue
		}
		if sourceScope != nil || scope.SourceKind != "" {
			return "", false
		}
		sourceScope = scope
	}
	if sourceScope == nil {
		return "", false
	}

	var firstStage *DataflowStage
	for i := range flow.Stages {
		budget.step()
		stage := &flow.Stages[i]
		if stage.Pipeline != pipeline {
			continue
		}
		if firstStage == nil || stage.PipeStage < firstStage.PipeStage {
			firstStage = stage
		} else if stage.PipeStage == firstStage.PipeStage {
			return "", false
		}
	}
	if firstStage == nil {
		if flow.OutputScopeID != sourceScope.ID {
			return "", false
		}
	} else if len(firstStage.Inputs) == 0 || firstStage.Inputs[0].QueryPath != "" || firstStage.Inputs[0].ScopeID != sourceScope.ID {
		return "", false
	}
	budget.reserveMetadataStrings(0, sourceScope.ID)
	return sourceScope.ID, true
}

func cloneRootSource(source *RootSource, budget *parseBudget) *RootSource {
	if source == nil {
		return nil
	}
	budget.reserveOutput(1)
	budget.reserveMetadataStrings(1, source.Name, source.ScopeID)
	copy := *source
	return &copy
}
