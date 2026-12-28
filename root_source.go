package kql

import "github.com/antlr4-go/antlr/v4"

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
	if constructor := extractor.constructorSource(source).command; constructor != "" {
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

	var normalizedSpan kqlByteSpan
	if quoted := tableName.QUOTED_IDENTIFIER(); quoted != nil {
		token := quoted.GetSymbol()
		if token == nil || token.GetStart() < 0 || token.GetStop() < token.GetStart() || token.GetStop()+1 >= len(owners.runeBytes) {
			return nil
		}
		normalizedSpan = kqlByteSpan{Start: owners.runeBytes[token.GetStart()], End: owners.runeBytes[token.GetStop()+1]}
	} else if identifier := tableName.Identifier(); identifier != nil {
		var ok bool
		normalizedSpan, ok = owners.contextSpan(identifier)
		if !ok {
			return nil
		}
	} else {
		return nil
	}
	authoredSpan, ok := owners.authoredOrigin(normalizedSpan, budget)
	var name string
	astName, astNameOK := nativeRootPhysicalTableIdentity(tableName, budget)
	if !astNameOK {
		return nil
	}
	if ok && authoredSpan.Start >= owner.Span.Start && authoredSpan.End <= owner.Span.End && authoredSpan.Start >= 0 && authoredSpan.End <= len(owners.source.Original) {
		authored := owners.source.Original[authoredSpan.Start:authoredSpan.End]
		if tableName.QUOTED_IDENTIFIER() != nil {
			if decodedName, decodedOK := decodedColumnName(authored, budget); decodedOK {
				name = decodedName
			}
		} else if identifier := tableName.Identifier(); identifier != nil && authored == identifier.GetText() {
			name = identifier.GetText()
		}
	}
	if name == "" || name != astName {
		name, authoredSpan, ok = authenticatedRootSourceToken(tableName, owner.Span, owners, extractor.authoredStream, budget)
		if !ok {
			return nil
		}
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

// authenticatedRootSourceToken bridges a normalized native table identifier
// to an exact authored token only when the existing raw stream is proven to
// cover the same original source and selected query occurrence.
func authenticatedRootSourceToken(tableName ITableNameContext, ownerSpan kqlByteSpan, owners *kqlSourceOwners, stream *antlr.CommonTokenStream, budget *parseBudget) (string, kqlByteSpan, bool) {
	budget.step()
	if tableName == nil || owners == nil || owners.source == nil || stream == nil {
		return "", kqlByteSpan{}, false
	}
	astName, ok := nativeRootPhysicalTableIdentity(tableName, budget)
	if !ok {
		return "", kqlByteSpan{}, false
	}
	if astName == "" {
		return "", kqlByteSpan{}, false
	}

	tokens := stream.GetAllTokens()
	if len(tokens) == 0 {
		return "", kqlByteSpan{}, false
	}
	input := tokens[0].GetInputStream()
	if input == nil || input.Size() <= 0 || input.Size() > budget.limits.maxInputBytes {
		return "", kqlByteSpan{}, false
	}
	budget.reserveWork(input.Size())
	authoredSource := input.GetText(0, input.Size()-1)
	if authoredSource != owners.source.Original {
		return "", kqlByteSpan{}, false
	}
	byteOffsets := newKQLRuneByteIndex(authoredSource, budget)
	var significant []antlr.Token
	for _, token := range tokens {
		budget.step()
		if token == nil || token.GetInputStream() != input || token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		start, stop := token.GetStart(), token.GetStop()
		if start < 0 || stop < start || stop+1 >= len(byteOffsets) {
			return "", kqlByteSpan{}, false
		}
		span := kqlByteSpan{Start: byteOffsets[start], End: byteOffsets[stop+1]}
		if span.End <= ownerSpan.Start || span.Start >= ownerSpan.End {
			continue
		}
		if span.Start < ownerSpan.Start || span.End > ownerSpan.End {
			return "", kqlByteSpan{}, false
		}
		significant = appendTemporary(significant, budget, token)
	}
	if len(significant) == 0 {
		return "", kqlByteSpan{}, false
	}
	first := significant[0]
	if first.GetTokenType() != KQLLexerIDENTIFIER && first.GetTokenType() != KQLLexerQUOTED_IDENTIFIER {
		return "", kqlByteSpan{}, false
	}
	start, stop := first.GetStart(), first.GetStop()
	if start < 0 || stop < start || stop+1 >= len(byteOffsets) {
		return "", kqlByteSpan{}, false
	}
	span := kqlByteSpan{Start: byteOffsets[start], End: byteOffsets[stop+1]}
	if first.GetTokenType() == KQLLexerQUOTED_IDENTIFIER {
		var ok bool
		astNameRaw, ok := decodedColumnName(first.GetText(), budget)
		if !ok || astNameRaw != astName {
			return "", kqlByteSpan{}, false
		}
	} else if first.GetText() != astName {
		return "", kqlByteSpan{}, false
	}

	if len(significant) > 1 {
		switch significant[1].GetTokenType() {
		case KQLLexerPIPE:
			// The native AST and dataflow checks above authenticate this as the
			// root pipeline; this raw token proves the authored source boundary.
		case KQLLexerSEMICOLON:
			if len(significant) != 2 {
				return "", kqlByteSpan{}, false
			}
		default:
			return "", kqlByteSpan{}, false
		}
	}
	if len(significant) == 1 {
		// A source-only root is terminated by EOF inside this occurrence.
		return astName, span, true
	}
	if len(significant) > 1 && significant[1].GetTokenType() != KQLLexerPIPE && significant[1].GetTokenType() != KQLLexerSEMICOLON {
		return "", kqlByteSpan{}, false
	}
	return astName, span, true
}

func nativeRootPhysicalTableIdentity(tableName ITableNameContext, budget *parseBudget) (string, bool) {
	budget.step()
	if tableName == nil || tableName.QualifiedTableName() != nil || tableName.DatabaseTableName() != nil {
		return "", false
	}
	if quoted := tableName.QUOTED_IDENTIFIER(); quoted != nil {
		var ok bool
		name, ok := decodedColumnName(quoted.GetText(), budget)
		if !ok {
			return "", false
		}
		return name, true
	} else if identifier := tableName.Identifier(); identifier != nil {
		return identifier.GetText(), true
	}
	return "", false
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
