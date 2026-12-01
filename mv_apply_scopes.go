package kql

import (
	"strconv"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// MvApplyExpandedColumn describes authored element input, not scalar equivalence
// between its Name and Expression. An empty Name denotes an unnamed expression.
type MvApplyExpandedColumn struct {
	Name        string `json:"name,omitempty"`
	Expression  string `json:"expression"`
	ElementType string `json:"element_type,omitempty"`
}

// MvApplyPredicateScope describes filters on a per-record expanded subtable.
// StageID belongs to the containing result's graph. Nested scopes' StageIDs
// belong to the enclosing scope's local stage inventory, not the root graph.
// SourceSpan/BodySpan are relative to the containing query, or to the parent's
// authored body for nested scopes. Conditions carry no root field-binding IDs.
type MvApplyPredicateScope struct {
	StageID              string                  `json:"stage_id"`
	SourceSpan           AuthoredSourceSpan      `json:"source_span"`
	BodySpan             AuthoredSourceSpan      `json:"body_span"`
	ExpandedColumns      []MvApplyExpandedColumn `json:"expanded_columns,omitempty"`
	ItemIndexPresent     bool                    `json:"item_index_present,omitempty"`
	ItemIndex            string                  `json:"item_index,omitempty"`
	RowLimit             string                  `json:"row_limit,omitempty"`
	Conditions           []Condition             `json:"conditions,omitempty"`
	Expression           *ConditionExpression    `json:"expression,omitempty"`
	ExpressionFragments  []*ConditionExpression  `json:"expression_fragments,omitempty"`
	ExpressionIncomplete bool                    `json:"expression_incomplete,omitempty"`
	Pipelines            []Pipeline              `json:"pipelines,omitempty"`
	Stages               []MvApplyLocalStage     `json:"stages,omitempty"`
	Scopes               []MvApplyPredicateScope `json:"scopes,omitempty"`
	Warnings             []string                `json:"warnings,omitempty"`
	Errors               []string                `json:"errors,omitempty"`
}

// MvApplyLocalStage locates nested scope owners without publishing a fabricated
// expanded-input dataflow graph. Its ID is local to this predicate scope.
type MvApplyLocalStage struct {
	ID        string `json:"id"`
	Pipeline  int    `json:"pipeline"`
	PipeStage int    `json:"pipe_stage"`
	Command   string `json:"command"`
	Source    string `json:"source"`
}

type mvApplyScopeCandidate struct {
	owner int
	span  AuthoredSourceSpan
	text  string
}

func authoredMvApplyScopeCandidates(source *kqlMappedSource, budget *parseBudget) []mvApplyScopeCandidate {
	var result []mvApplyScopeCandidate
	for _, occurrence := range source.Occurrences {
		budget.step()
		if occurrence.Kind != "stage" || occurrence.Command != "mv-apply" || occurrence.OwnerID != source.SelectedOwnerID {
			continue
		}
		checkedKQLSpan(occurrence.Span, source.Original)
		budget.reserveMetadata(1, 0)
		result = append(result, mvApplyScopeCandidate{owner: occurrence.ID, span: AuthoredSourceSpan{StartByte: occurrence.Span.Start, EndByte: occurrence.Span.End}, text: source.Original[occurrence.Span.Start:occurrence.Span.End]})
	}
	return result
}

func mvApplyScopeWarning(scope *MvApplyPredicateScope, text string, budget *parseBudget) {
	scope.ExpressionIncomplete = true
	text = "mv-apply-scope: " + text
	budget.reserveMetadataStrings(1, text)
	scope.Warnings = append(scope.Warnings, text)
}

// A fresh lexical stream for each disjoint direct-stage span keeps header
// matching independent of subsequent lowering. Recursive scans share all limits.
func mvApplyScopeHeader(candidate mvApplyScopeCandidate, budget *parseBudget) (MvApplyPredicateScope, string, []antlr.Token) {
	scope := MvApplyPredicateScope{SourceSpan: candidate.span, ExpressionIncomplete: true}
	var tokens []antlr.Token
	for _, token := range searchTokens(candidate.text, budget) {
		budget.step()
		if token.GetChannel() == antlr.TokenDefaultChannel && token.GetTokenType() != antlr.TokenEOF {
			tokens = appendTemporary(tokens, budget, token)
		}
	}
	if len(tokens) < 4 {
		mvApplyScopeWarning(&scope, "unrecognized header or body", budget)
		return scope, "", nil
	}
	offsets := newKQLRuneByteIndex(candidate.text, budget)
	text := func(lo, hi int) string {
		if lo >= hi {
			return ""
		}
		return candidate.text[offsets[tokens[lo].GetStart()]:offsets[tokens[hi-1].GetStop()+1]]
	}
	// ON is a header delimiter only at depth zero; an array expression may
	// contain calls, dynamic values, or quoted identifiers spelling 'on'.
	on, depth := -1, 0
	for i := 1; i < len(tokens); i++ {
		budget.step()
		typ := tokens[i].GetTokenType()
		if depth == 0 && typ == KQLLexerON {
			on = i
			break
		}
		switch typ {
		case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			depth++
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			depth--
		}
	}
	if on < 0 || on+1 >= len(tokens) || tokens[on+1].GetTokenType() != KQLLexerLPAREN {
		mvApplyScopeWarning(&scope, "unrecognized header or body", budget)
		return scope, "", nil
	}
	open, close := on+1, -1
	depth = 1
	for i := open + 1; i < len(tokens); i++ {
		budget.step()
		switch tokens[i].GetTokenType() {
		case KQLLexerLPAREN:
			depth++
		case KQLLexerRPAREN:
			depth--
			if depth == 0 {
				close = i
			}
		}
		if close >= 0 {
			break
		}
	}
	if close < 0 || close != len(tokens)-1 {
		mvApplyScopeWarning(&scope, "unbalanced or trailing body syntax", budget)
		return scope, "", nil
	}
	lo, hi := offsets[tokens[open].GetStop()+1], offsets[tokens[close].GetStart()]
	scope.BodySpan = AuthoredSourceSpan{StartByte: candidate.span.StartByte + lo, EndByte: candidate.span.StartByte + hi}
	body := candidate.text[lo:hi]
	name := func(at int) (string, bool) {
		if at >= on {
			return "", false
		}
		raw := tokens[at].GetText()
		if isSimpleIdentifier(raw) {
			return raw, true
		}
		decoded, ok := decodedColumnName(raw, budget)
		return decoded, ok
	}
	at := 1
	if tokens[at].GetTokenType() == KQLLexerWITH_ITEMINDEX {
		if at+2 >= on || tokens[at+1].GetTokenType() != KQLLexerASSIGN {
			mvApplyScopeWarning(&scope, "unsupported item-index header", budget)
			return scope, body, nil
		}
		value, ok := name(at + 2)
		if !ok {
			mvApplyScopeWarning(&scope, "unsupported item-index name", budget)
			return scope, body, nil
		}
		budget.reserveMetadataStrings(0, value)
		scope.ItemIndex = value
		scope.ItemIndexPresent = true
		at += 3
	}
	end := on
	depth = 0
	for i := at; i < on; i++ {
		budget.step()
		typ := tokens[i].GetTokenType()
		if depth == 0 && typ == KQLLexerLIMIT {
			if i+2 != on || tokens[i+1].GetTokenType() != KQLLexerINT_NUMBER || !mvApplyUnsignedInteger(tokens[i+1].GetText()) {
				mvApplyScopeWarning(&scope, "unsupported row-limit header", budget)
				return scope, body, nil
			}
			if _, err := strconv.ParseUint(tokens[i+1].GetText(), 10, 31); err != nil {
				mvApplyScopeWarning(&scope, "row limit exceeds supported integer range", budget)
				return scope, body, nil
			}
			scope.RowLimit = tokens[i+1].GetText()
			budget.reserveMetadataStrings(0, scope.RowLimit)
			end = i
			break
		}
		switch typ {
		case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			depth++
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			depth--
		}
	}
	names := map[string]bool{}
	if scope.ItemIndexPresent {
		names[scope.ItemIndex] = true
	}
	itemStart := at
	uncertainName := false
	depth = 0
	for i := at; i <= end; i++ {
		budget.step()
		if i < end {
			switch tokens[i].GetTokenType() {
			case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
				depth++
			case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
				depth--
			}
		}
		if i < end && (tokens[i].GetTokenType() != KQLLexerCOMMA || depth != 0) {
			continue
		}
		if itemStart == i {
			mvApplyScopeWarning(&scope, "missing expanded expression", budget)
			return scope, body, nil
		}
		column := MvApplyExpandedColumn{}
		exprStart, exprEnd := itemStart, i
		if itemStart+1 < i && tokens[itemStart+1].GetTokenType() == KQLLexerASSIGN {
			var ok bool
			column.Name, ok = name(itemStart)
			if !ok || column.Name == "" {
				mvApplyScopeWarning(&scope, "unsupported expanded name", budget)
				return scope, body, nil
			}
			exprStart += 2
		}
		depth = 0
		for j := exprStart; j < i; j++ {
			budget.step()
			typ := tokens[j].GetTokenType()
			if depth == 0 && typ == KQLLexerTO {
				if j+5 != i || tokens[j+1].GetTokenType() != KQLLexerTYPEOF || tokens[j+2].GetTokenType() != KQLLexerLPAREN || tokens[j+4].GetTokenType() != KQLLexerRPAREN || !mvApplyElementType(tokens[j+3].GetText()) {
					mvApplyScopeWarning(&scope, "unsupported element type", budget)
					return scope, body, nil
				}
				column.ElementType = tokens[j+3].GetText()
				exprEnd = j
				break
			}
			switch typ {
			case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
				depth++
			case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
				depth--
			}
		}
		if exprStart >= exprEnd {
			mvApplyScopeWarning(&scope, "missing expanded expression", budget)
			return scope, body, nil
		}
		column.Expression = text(exprStart, exprEnd)
		if !mvApplyArrayExpression(column.Expression, budget) {
			mvApplyScopeWarning(&scope, "expanded expression has unsupported syntax", budget)
			return scope, body, nil
		}
		if column.Name == "" && exprEnd == exprStart+1 {
			if value, ok := name(exprStart); ok {
				column.Name = value
			}
		}
		if column.Name == "" {
			uncertainName = true
		}
		if column.Name != "" {
			if names[column.Name] {
				mvApplyScopeWarning(&scope, "ambiguous repeated expanded name", budget)
				return scope, body, nil
			}
			names[column.Name] = true
		}
		budget.reserveMetadataStrings(1, column.Name, column.Expression, column.ElementType)
		scope.ExpandedColumns = append(scope.ExpandedColumns, column)
		itemStart = i + 1
	}
	if len(scope.ExpandedColumns) == 0 {
		mvApplyScopeWarning(&scope, "missing expanded columns", budget)
		return scope, body, nil
	}
	if uncertainName {
		mvApplyScopeWarning(&scope, "unnamed expression has a generated element column", budget)
		return scope, body, nil
	}
	scope.ExpressionIncomplete = false
	return scope, body, tokens[open+1 : close]
}

func mvApplyUnsignedInteger(text string) bool {
	if text == "" {
		return false
	}
	for i := range text {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}
func mvApplyElementType(text string) bool {
	switch text {
	case "bool", "datetime", "decimal", "double", "dynamic", "guid", "int", "long", "real", "string", "timespan":
		return true
	}
	return false
}

// Nested mv-apply stages are extracted independently by the recursive child
// parse. Other nested rowsets and arbitrary tabular calls are not certified.
func mvApplySupportedBody(tokens []antlr.Token, lexical map[string]bool, budget *parseBudget) bool {
	stageStart, depth := 0, 0
	check := func(stage []antlr.Token) bool {
		if len(stage) == 0 {
			return false
		}
		command := stage[0].GetText()
		if command == "mv-apply" {
			return true
		}
		switch command {
		case "where", "filter", "search", "as", "project", "project-away", "project-keep", "project-rename", "project-reorder", "extend", "summarize", "take", "limit", "top", "sort", "order", "count", "distinct", "serialize":
		default:
			return false
		}
		for i, t := range stage {
			budget.step()
			typ := t.GetTokenType()
			if lexical[t.GetText()] {
				return false
			}
			switch typ {
			case KQLLexerJOIN, KQLLexerLOOKUP, KQLLexerUNION, KQLLexerPARTITION, KQLLexerFORK, KQLLexerFACET, KQLLexerTOSCALAR:
				return false
			case KQLLexerIN, KQLLexerNOT_IN, KQLLexerIN_CS, KQLLexerNOT_IN_CS:
				if !partitionMembershipHasLiteralList(stage, i, false, budget) {
					return false
				}
			}
		}
		return true
	}
	for i, t := range tokens {
		budget.step()
		switch t.GetTokenType() {
		case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			depth++
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			depth--
		case KQLLexerPIPE:
			if depth == 0 {
				if !check(tokens[stageStart:i]) {
					return false
				}
				stageStart = i + 1
			}
		}
	}
	return check(tokens[stageStart:])
}

func extractMvApplyPredicateScopes(candidates []mvApplyScopeCandidate, extractor *conditionExtractor, source kqlExtractionSource, budget *parseBudget) []MvApplyPredicateScope {
	var result []MvApplyPredicateScope
	for _, candidate := range candidates {
		budget.step()
		id := extractor.mvApplyStageIDs[candidate.owner]
		if id == "" {
			continue
		}
		scope, body, tokens := mvApplyScopeHeader(candidate, budget)
		scope.StageID = id
		budget.reserveMetadataStrings(1, id)
		if tokens == nil || !mvApplySupportedBody(tokens, extractor.letNames, budget) {
			if tokens != nil {
				mvApplyScopeWarning(&scope, "body has unsupported stages, nested rowsets, or lexical dependencies", budget)
			}
			result = append(result, scope)
			continue
		}
		if source.MvApplyScopeDepth >= budget.limits.maxNestingDepth {
			budget.reject("mv-apply scope nesting")
		}
		const synthetic = "__kql_mv_apply_scope_source__"
		if strings.Contains(body, synthetic) {
			mvApplyScopeWarning(&scope, "body collides with private scoped input", budget)
			result = append(result, scope)
			continue
		}
		prefix := synthetic + " | "
		budget.reserveMetadataStrings(0, prefix, body)
		aliases := inheritedSourceAliases(extractor.sourceSelectors.aliases, kqlByteSpan{Start: scope.BodySpan.StartByte, End: scope.BodySpan.EndByte}, budget)
		for i := range aliases {
			aliases[i].start += len(prefix)
			aliases[i].end += len(prefix)
		}
		child := extractConditionsSource(kqlExtractionSource{Authored: prefix + body, SourceAliases: aliases, DeclarationNames: source.DeclarationNames, LexicalLets: extractor.letNames, AmbiguousLets: extractor.ambiguousLets, MvApplyScopeDepth: source.MvApplyScopeDepth + 1}, budget)
		scope.ExpressionIncomplete = child.ExpressionIncomplete || len(child.Errors) != 0 || len(child.Warnings) != 0
		scope.Warnings = redactPartitionSource(child.Warnings, synthetic, budget)
		scope.Errors = redactPartitionSource(child.Errors, synthetic, budget)
		if len(child.Errors) == 0 {
			scope.Conditions = cloneSemanticConditions(child.Conditions, budget)
			for i := range scope.Conditions {
				c := &scope.Conditions[i]
				c.StageID = ""
				c.InputScopeID = ""
				c.FieldBinding = nil
				clearPartitionOperandProvenance(c.RHS, budget)
			}
			if !scope.ExpressionIncomplete {
				scope.Expression = clonePartitionExpression(child.Expression, budget)
			}
			for _, fragment := range child.ExpressionFragments {
				scope.ExpressionFragments = appendTemporary(scope.ExpressionFragments, budget, clonePartitionExpression(fragment, budget))
			}
			scope.Pipelines = clonePartitionPipelines(child.Pipelines, budget)
			if child.Dataflow != nil {
				for _, stage := range child.Dataflow.Stages {
					budget.reserveMetadataStrings(1, stage.ID, stage.Command, stage.Source)
					scope.Stages = append(scope.Stages, MvApplyLocalStage{ID: stage.ID, Pipeline: stage.Pipeline, PipeStage: stage.PipeStage, Command: stage.Command, Source: stage.Source})
				}
			}
			scope.Scopes = child.MvApplyPredicateScopes
			for i := range scope.Scopes {
				nested := &scope.Scopes[i]
				nested.SourceSpan.StartByte -= len(prefix)
				nested.SourceSpan.EndByte -= len(prefix)
				if nested.BodySpan.EndByte > 0 {
					nested.BodySpan.StartByte -= len(prefix)
					nested.BodySpan.EndByte -= len(prefix)
				}
			}
		}
		if scope.ExpressionIncomplete && len(scope.Warnings) == 0 {
			mvApplyScopeWarning(&scope, "local predicates are only partially represented", budget)
		}
		result = append(result, scope)
	}
	return result
}

func mvApplyArrayExpression(text string, budget *parseBudget) bool {
	stream := preflight(text, budget, false, nil)
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	listener := &errorListener{budget: budget}
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	parser.Expression()
	return len(listener.errors) == 0 && parser.GetCurrentToken().GetTokenType() == antlr.TokenEOF
}
