package kql

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

// BatchResult pairs one authored tabular expression with the independent
// extraction produced at that point in a KQL batch. SourceSpan uses UTF-8 byte
// offsets into the original batch.
type BatchResult struct {
	SourceSpan AuthoredSourceSpan `json:"source_span"`
	Result     *ParseResult       `json:"result"`
}

// ParseBatchResult contains the results of a KQL batch in authored order.
// Declarations are visible only to results that follow them. Each Result has
// independent condition, pipeline, and dataflow identifiers.
type ParseBatchResult struct {
	Results []BatchResult `json:"results"`
	Errors  []string      `json:"errors,omitempty"`
}

// ParseBatch extracts each top-level tabular expression independently while
// retaining the lexical declaration prefix that precedes it.
func ParseBatch(query string) *ParseBatchResult {
	return ParseBatchContext(context.Background(), query)
}

// ParseBatchContext applies one shared cancellation and resource budget to
// scanning and extracting every result in the batch.
func ParseBatchContext(ctx context.Context, query string) (result *ParseBatchResult) {
	defer func() {
		if value := recover(); value != nil {
			result = &ParseBatchResult{Results: []BatchResult{}, Errors: []string{parseFailure(value).Error()}}
		}
	}()
	budget, cancel := newParseBudget(ctx, defaultParseLimits())
	defer cancel()
	budget.input(query)
	segments, scanErr := kqlBatchSegments(query, budget)
	if scanErr != "" {
		return &ParseBatchResult{Results: []BatchResult{}, Errors: []string{scanErr}}
	}
	result = &ParseBatchResult{Results: []BatchResult{}}
	var declarations strings.Builder
	prefixBytes := 0
	for _, segment := range segments {
		budget.step()
		if isKQLBatchDeclaration(segment.firstToken) || strings.EqualFold(segment.firstText, "declare") {
			declaration := query[segment.start:segment.end]
			if diagnostics := validateBatchDeclaration(declaration, budget); len(diagnostics) != 0 {
				result.Errors = diagnostics
				return result
			}
			budget.reserveWork(segment.end - segment.start + 2)
			declarations.WriteString(declaration)
			declarations.WriteString(";\n")
			prefixBytes += segment.end - segment.start + 2
			continue
		}
		budget.reserveWork(prefixBytes + segment.end - segment.start)
		prefix := declarations.String()
		combined := prefix + query[segment.start:segment.end]
		parsed := extractConditionsInternal(combined, budget)
		shiftBatchSpans(parsed, len(prefix), segment.start, budget)
		budget.reserveOutput(1)
		result.Results = append(result.Results, BatchResult{
			SourceSpan: AuthoredSourceSpan{StartByte: segment.start, EndByte: segment.end},
			Result:     parsed,
		})
	}
	return result
}

func shiftBatchSpans(result *ParseResult, prefixBytes, originalStart int, budget *parseBudget) {
	if result == nil {
		return
	}
	delta := originalStart - prefixBytes
	shift := func(span *AuthoredSourceSpan) bool {
		if span.StartByte < prefixBytes || span.EndByte < prefixBytes {
			return false
		}
		span.StartByte += delta
		span.EndByte += delta
		return true
	}
	partition := result.PartitionPredicateScopes[:0]
	for _, scope := range result.PartitionPredicateScopes {
		budget.step()
		if !shift(&scope.SourceSpan) || !shift(&scope.BodySpan) {
			continue
		}
		partition = append(partition, scope)
	}
	if len(partition) != len(result.PartitionPredicateScopes) {
		result.PartitionPredicateScopes = partition
		result.Errors = appendTemporary(result.Errors, budget, "batch result omitted nested scopes whose authored spans fell in a declaration prefix")
	} else {
		result.PartitionPredicateScopes = partition
	}
	mvApply := result.MvApplyPredicateScopes[:0]
	for _, scope := range result.MvApplyPredicateScopes {
		budget.step()
		if !shift(&scope.SourceSpan) || !shift(&scope.BodySpan) {
			continue
		}
		mvApply = append(mvApply, scope)
	}
	if len(mvApply) != len(result.MvApplyPredicateScopes) {
		result.MvApplyPredicateScopes = mvApply
		result.Errors = appendTemporary(result.Errors, budget, "batch result omitted nested scopes whose authored spans fell in a declaration prefix")
	} else {
		result.MvApplyPredicateScopes = mvApply
	}
}

// ValidateBatch checks each expression in a KQL batch using one shared parser
// budget. The singular Validate APIs intentionally continue to accept one
// result only.
func ValidateBatch(query string) []string {
	return ValidateBatchContext(context.Background(), query)
}

// ValidateBatchContext applies caller cancellation and one shared parse budget
// across the batch scanner and all result-local validation passes.
func ValidateBatchContext(ctx context.Context, query string) (errs []string) {
	defer func() {
		if value := recover(); value != nil {
			errs = []string{parseFailure(value).Error()}
		}
	}()
	budget, cancel := newParseBudget(ctx, defaultParseLimits())
	defer cancel()
	budget.input(query)
	segments, scanErr := kqlBatchSegments(query, budget)
	if scanErr != "" {
		return []string{scanErr}
	}
	var declarations strings.Builder
	prefixBytes := 0
	results := 0
	for _, segment := range segments {
		budget.step()
		if isKQLBatchDeclaration(segment.firstToken) || strings.EqualFold(segment.firstText, "declare") {
			if diagnostics := validateBatchDeclaration(query[segment.start:segment.end], budget); len(diagnostics) != 0 {
				return diagnostics
			}
			budget.reserveWork(segment.end - segment.start + 2)
			declarations.WriteString(query[segment.start:segment.end])
			declarations.WriteString(";\n")
			prefixBytes += segment.end - segment.start + 2
			continue
		}
		budget.reserveWork(prefixBytes + segment.end - segment.start)
		prefix := declarations.String()
		if diagnostics := validateWithBudget(prefix+query[segment.start:segment.end], budget); len(diagnostics) != 0 {
			return diagnostics
		}
		results++
	}
	if results == 0 && len(segments) == 0 {
		budget.reserveOutput(1)
		return []string{"query is empty"}
	}
	return nil
}

func validateBatchDeclaration(declaration string, budget *parseBudget) []string {
	query := declaration + ";"
	selectorInventory := &kqlSelectorPreflight{}
	rawListener := &errorListener{budget: budget}
	rawStream := preflight(query, budget, false, rawListener, selectorInventory)
	tokens := rawStream.GetAllTokens()
	if selectorInventory.emptyIndex {
		return []string{"empty index expression"}
	}
	if selectorInventory.malformedIndex {
		return []string{"invalid index expression"}
	}
	for _, token := range tokens {
		budget.step()
		if token.GetTokenType() == KQLLexerBLOCK_COMMENT {
			return []string{"block comments are not valid Kusto syntax; use // comments"}
		}
	}
	if !validEntityGroupDeclarations(tokens, budget) {
		return []string{"invalid entity_group declaration"}
	}
	if reservedLetDeclaration(tokens, budget) {
		return []string{"reserved keyword let declaration requires quoting"}
	}
	if len(rawListener.errors) > 0 {
		return shortenBatchSyntaxErrors(rawListener.errors, budget)
	}
	// Function bodies in let declarations are parsed as part of the declaration,
	// before the main-query normalizer can rewrite bracket selectors. Normalize
	// only the parser's private copy here; retain the raw tokens above for
	// declaration validation and keep the caller's authored source untouched.
	parserQuery := normalizeBatchFunctionBodySelectors(query, tokens, budget)
	listener := &errorListener{budget: budget}
	parserStream := rawStream
	if parserQuery != query {
		if budget != nil {
			budget.input(parserQuery)
		}
		parserStream = preflight(parserQuery, budget, true, listener)
	}
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: parserStream, budget: budget})
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	tree := parser.Query()
	if len(listener.errors) == 0 && (tree == nil || tree.TabularExpression() != nil || len(tree.AllStatement()) != 1 || parser.GetCurrentToken().GetTokenType() != antlr.TokenEOF) {
		return []string{"invalid batch declaration"}
	}
	if len(listener.errors) == 0 {
		statement := tree.Statement(0)
		if statement.SEMICOLON() == nil {
			return []string{"query statements must be separated by a semicolon"}
		}
		if set := statement.SetStatement(); set != nil && set.EQ() != nil {
			return []string{"set statement assignments require =, not =="}
		}
		mapped := newKQLMappedSource(parserQuery, budget)
		if diagnostic := reservedIdentifierDiagnostic(tree, mapped, budget); diagnostic != "" {
			return []string{diagnostic}
		}
	}
	if len(listener.errors) > 0 {
		return shortenBatchSyntaxErrors(listener.errors, budget)
	}
	return listener.errors
}

// normalizeBatchFunctionBodySelectors adapts only postfix selector tokens in
// function bodies for the private declaration-validation parse. The public
// lexer deliberately retains QUOTED_IDENTIFIER tokenization; array literals
// such as dynamic([1]) are not postfix selectors and remain untouched.
func normalizeBatchFunctionBodySelectors(query string, tokens []antlr.Token, budget *parseBudget) string {
	byteOffsets := newKQLRuneByteIndex(query, budget)
	toByte := func(offset int) int {
		if offset < 0 || offset >= len(byteOffsets) {
			return len(query)
		}
		return byteOffsets[offset]
	}
	var output strings.Builder
	lastCopied := 0
	changed := false
	var previous antlr.Token
	functionScopes := make([]bool, 0, 4)
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		kind := token.GetTokenType()
		if kind == KQLLexerLBRACE {
			insideFunction := len(functionScopes) > 0 && functionScopes[len(functionScopes)-1]
			if previous != nil && previous.GetTokenType() == KQLLexerRPAREN {
				insideFunction = true
			}
			budget.reserveWork(1)
			functionScopes = append(functionScopes, insideFunction)
		} else if kind == KQLLexerRBRACE && len(functionScopes) > 0 {
			functionScopes = functionScopes[:len(functionScopes)-1]
		} else if kind == KQLLexerQUOTED_IDENTIFIER && len(functionScopes) > 0 && functionScopes[len(functionScopes)-1] && batchSelectorBaseToken(previous) {
			raw := token.GetText()
			if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
				start := toByte(token.GetStart())
				selectorEnd, ok := batchSelectorEnd(query, start, budget)
				if !ok || selectorEnd <= start {
					previous = token
					continue
				}
				endRune := token.GetStop() + 1
				for _, candidate := range tokens[i:] {
					budget.step()
					if candidate.GetChannel() == antlr.TokenDefaultChannel && candidate.GetTokenType() != antlr.TokenEOF && toByte(candidate.GetStop()+1) >= selectorEnd {
						endRune = candidate.GetStop() + 1
						break
					}
				}
				if batchIdentifierFollows(tokens, i, endRune, budget) {
					previous = token
					continue
				}
				if budget != nil {
					budget.reserveWork(selectorEnd - start + 1)
				}
				selector := query[start:selectorEnd]
				normalized := convertBracketAccessProtected("A"+selector, nil, nil)
				if len(normalized) > 1 && normalized[0] == 'A' && normalized[1] == '.' {
					if _, ok := batchQuotedSelectorKey(selector); ok {
						// The key's authored spelling is irrelevant to syntax validation;
						// use a safe placeholder so reserved words remain valid properties.
						normalized = "A._selector_"
					}
					end := selectorEnd
					if start >= lastCopied && end >= start && end <= len(query) {
						if !changed {
							if budget != nil {
								budget.reserveWork(len(query))
							}
							output.Grow(len(query))
							changed = true
						}
						output.WriteString(query[lastCopied:start])
						output.WriteString(normalized[1:])
						lastCopied = end
					}
				}
			}
		}
		previous = token
	}
	if !changed {
		return query
	}
	output.WriteString(query[lastCopied:])
	return output.String()
}

func batchIdentifierFollows(tokens []antlr.Token, at, endRune int, budget *parseBudget) bool {
	for i := at + 1; i < len(tokens); i++ {
		budget.step()
		token := tokens[i]
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		if token.GetStart() < endRune {
			continue
		}
		switch token.GetTokenType() {
		case KQLLexerIDENTIFIER, KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER,
			KQLLexerREAL_NUMBER, KQLLexerDECIMAL_NUMBER, KQLLexerHEX_NUMBER:
			return true
		default:
			return false
		}
	}
	return false
}

func batchSelectorEnd(query string, start int, budget *parseBudget) (int, bool) {
	if start < 0 || start >= len(query) || query[start] != '[' {
		return 0, false
	}
	depth := 0
	quote := byte(0)
	verbatim := false
	for i := start; i < len(query); i++ {
		budget.step()
		c := query[i]
		if quote != 0 {
			if c == quote {
				if verbatim && i+1 < len(query) && query[i+1] == quote {
					budget.step()
					i++
					continue
				}
				if i+1 < len(query) && query[i+1] == quote {
					budget.step()
					i++
					continue
				}
				quote = 0
				verbatim = false
			} else if !verbatim && c == '\\' && i+1 < len(query) {
				budget.step()
				i++
			}
			continue
		}
		if strings.HasPrefix(query[i:], "//") {
			return 0, false
		}
		if strings.HasPrefix(query[i:], "/*") {
			return 0, false
		}
		if strings.HasPrefix(query[i:], "\"\"\"") || strings.HasPrefix(query[i:], "```") {
			delim := query[i : i+3]
			close := strings.Index(query[i+3:], delim)
			if close < 0 {
				return 0, false
			}
			for skipped := 0; skipped < close+6; skipped++ {
				budget.step()
			}
			i += close + 5
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			verbatim = i > 0 && query[i-1] == '@'
			continue
		}
		switch c {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

// batchSelectorBaseToken is intentionally narrower than the general selector
// preflight: in a function body the same QUOTED_IDENTIFIER token also encodes
// standalone bracketed column names. A postfix selector must follow a token
// that can end a primary expression, not a keyword such as WHERE.
func batchSelectorBaseToken(token antlr.Token) bool {
	if token == nil {
		return false
	}
	switch token.GetTokenType() {
	case KQLLexerIDENTIFIER, KQLLexerQUOTED_IDENTIFIER,
		KQLLexerDYNAMIC_LITERAL, KQLLexerSTRING_LITERAL,
		KQLLexerVERBATIM_STRING, KQLLexerMULTILINE_STRING,
		KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER, KQLLexerDECIMAL_NUMBER, KQLLexerHEX_NUMBER,
		KQLLexerTRUE, KQLLexerFALSE, KQLLexerNULL, KQLLexerDATETIME_LITERAL, KQLLexerTIMESPAN_SHORT,
		KQLLexerRPAREN, KQLLexerRBRACKET:
		return true
	default:
		return false
	}
}

func batchQuotedSelectorKey(raw string) (string, bool) {
	if len(raw) < 4 || raw[0] != '[' || raw[len(raw)-1] != ']' || raw[1] != '\'' && raw[1] != '"' {
		return "", false
	}
	end := stringLiteralEnd(raw, 1)
	if end != len(raw)-1 {
		return "", false
	}
	return decodeKQLString(raw[1:end]), true
}

func shortenBatchSyntaxErrors(errors []string, budget *parseBudget) []string {
	for i, message := range errors {
		budget.step()
		errors[i] = shortenSyntaxError(message)
	}
	return errors
}

func isKQLBatchDeclaration(kind int) bool {
	switch kind {
	case KQLLexerLET, KQLLexerSET, KQLLexerALIAS, KQLLexerDECLARE, KQLLexerPATTERN, KQLLexerRESTRICT:
		return true
	default:
		return false
	}
}

type kqlBatchSegment struct {
	start, end int
	firstToken int
	firstText  string
}

// kqlBatchSegments uses lexer tokens so semicolons in strings and comments are
// ordinary content. Nesting protects semicolons inside expression bodies.
func kqlBatchSegments(query string, budget *parseBudget) ([]kqlBatchSegment, string) {
	stream := preflight(query, budget, true, nil)
	tokens := stream.GetAllTokens()
	runeCount := utf8.RuneCountInString(query)
	budget.reserveWork(runeCount + 1)
	byteOffsets := make([]int, runeCount+1)
	for i, offset := 0, 0; offset < len(query); {
		budget.step()
		byteOffsets[i] = offset
		_, size := utf8.DecodeRuneInString(query[offset:])
		offset += size
		i++
	}
	byteOffsets[len(byteOffsets)-1] = len(query)
	toByte := func(runeOffset int) int {
		if runeOffset <= 0 {
			return 0
		}
		if runeOffset >= len(byteOffsets) {
			return len(query)
		}
		return byteOffsets[runeOffset]
	}
	budget.reserveWork(len(tokens))
	segments := make([]kqlBatchSegment, 0, len(tokens))
	depth, startToken := 0, -1
	startByte := 0
	flush := func(endByte int) {
		if startToken < 0 {
			return
		}
		segments = append(segments, kqlBatchSegment{start: startByte, end: endByte, firstToken: tokens[startToken].GetTokenType(), firstText: tokens[startToken].GetText()})
		startToken = -1
	}
	for i, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		kind := token.GetTokenType()
		if depth == 0 && kind == KQLLexerSEMICOLON {
			if startToken < 0 {
				return nil, "empty statement between semicolons"
			}
			flush(toByte(token.GetStart()))
			startByte = toByte(token.GetStop() + 1)
			continue
		}
		if startToken < 0 && kind != antlr.TokenEOF {
			startToken = i
			startByte = toByte(token.GetStart())
		}
		switch kind {
		case KQLLexerENTITY_GROUP_OPEN:
			depth++
		case KQLLexerLPAREN, KQLLexerLBRACKET, KQLLexerLBRACE:
			depth++
		case KQLLexerRPAREN, KQLLexerRBRACKET, KQLLexerRBRACE:
			if depth > 0 {
				depth--
			}
		}
	}
	flush(len(query))
	return segments, ""
}
