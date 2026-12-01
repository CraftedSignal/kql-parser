package kql

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// LetDeclaration owns a local analysis of one authored let RHS. Ordinal is its
// zero-based position in LetStatements, including scalar and unused bindings.
// IDs and source spans in Result are local to the RHS, never to the root query.
// Unsupported declarations have no Result; Diagnostic explains the boundary.
// AliasOf identifies an earlier proven tabular declaration by ordinal. It records
// authored binding identity, not execution reuse or copied local ownership.
type LetDeclaration struct {
	Ordinal    int          `json:"ordinal"`
	AliasOf    *int         `json:"alias_of,omitempty"`
	Name       string       `json:"name"`
	Result     *ParseResult `json:"result,omitempty"`
	Diagnostic string       `json:"diagnostic,omitempty"`
}

type SemanticLetDeclaration struct {
	Ordinal    int            `json:"ordinal"`
	AliasOf    *int           `json:"alias_of,omitempty"`
	Name       string         `json:"name"`
	Result     *SemanticQuery `json:"result,omitempty"`
	Diagnostic string         `json:"diagnostic,omitempty"`
}

// Plain aliases link earlier proven tabular declarations. For local pipelines a
// conservative lexical test rejects any identifier matching a declaration
// (including forward, self, and column-name collisions), rather than
// resolving it as a table.
func extractLetDeclarations(bindings []LetStatement, inherited map[string]bool, budget *parseBudget) []LetDeclaration {
	if len(bindings) == 0 {
		return nil
	}
	budget.reserveMetadata(len(bindings), 0)
	result := make([]LetDeclaration, 0, len(bindings))
	budget.reserveWork(len(inherited) + len(bindings))
	names := make(map[string]bool, len(inherited)+len(bindings))
	for name := range inherited {
		budget.step()
		budget.reserveMetadataStrings(1, name)
		names[name] = true
	}
	for _, binding := range bindings {
		budget.step()
		budget.reserveMetadataStrings(1, binding.Name)
		names[binding.Name] = true
	}
	unsafeNames := false
	for name := range names {
		budget.step()
		budget.reserveWork(len(name))
		if !singleTokenLetName(name) || len(name) > 1 && name[0] == '_' && name[1] >= '0' && name[1] <= '9' {
			unsafeNames = true
		}
	}
	budget.reserveMetadata(len(bindings), 0)
	latest := make(map[string]int, len(bindings))
	for ordinal, binding := range bindings {
		budget.step()
		budget.reserveMetadataStrings(0, binding.Name)
		declaration := LetDeclaration{Ordinal: ordinal, Name: binding.Name}
		// Resolve before installing this declaration: a rebinding sees the
		// previous value, while a first self-reference has no earlier target.
		aliasName, alias := "", false
		if !unsafeNames {
			aliasName, alias = plainLetAlias(binding.Expression, budget)
		}
		target, earlier := latest[aliasName]
		latest[binding.Name] = ordinal
		if alias && earlier {
			prior := result[target]
			if prior.AliasOf != nil || prior.Result != nil && prior.Result.Dataflow != nil && prior.Result.Dataflow.Complete {
				budget.reserveMetadata(1, 0)
				declaration.AliasOf = new(int)
				*declaration.AliasOf = target
				result = append(result, declaration)
				continue
			}
		}
		// Composite names can span tokens; numeric identifiers can normalize
		// to an underscore-digit name. Neither environment admits a sound
		// token-local independence test, even for an unquoted reference.
		if unsafeNames {
			declaration.Diagnostic = "let-declaration: composite or normalization-sensitive declaration names prevent lexical ownership"
			budget.reserveMetadataStrings(0, declaration.Diagnostic)
			result = append(result, declaration)
			continue
		}
		expression := strings.TrimSpace(binding.Expression)
		// Reject literal and non-identifier starts before lexing potentially
		// large scalar/list declarations a second time.
		candidate := len(expression) > 0 && (expression[0] >= 'A' && expression[0] <= 'Z' || expression[0] >= 'a' && expression[0] <= 'z' || expression[0] == '_')
		if candidate {
			end := 0
			for end < len(expression) && isKQLIdentifierByte(expression[end]) {
				budget.step()
				end++
			}
			rest := strings.TrimLeft(expression[end:], " \t\r\n")
			// Function calls, constructors and literals cannot be a plain
			// physical source; do not ask the lexer to consume their payload.
			if len(rest) > 0 && rest[0] == '(' {
				candidate = false
			}
		}
		sensitive := false
		if candidate {
			budget.reserveWork(len(expression))
			// Normalization decodes escapes before parsing. Without an authored
			// dependency map for those edits, the raw spelling is insufficient
			// to prove lexical independence (even inside a quoted token).
			if strings.ContainsRune(expression, '\\') {
				candidate = false
				sensitive = true
			}
		}
		references := false
		if candidate {
			budget.reserveWork(len(expression))
			rawLexer := NewKQLLexer(&budgetCharStream{CharStream: antlr.NewInputStream(expression), budget: budget})
			rawLexer.RemoveErrorListeners()
			lexerErrors := &errorListener{budget: budget}
			rawLexer.AddErrorListener(lexerErrors)
			var lexer antlr.Lexer = &budgetLexer{Lexer: rawLexer, budget: budget}
			nextSignificant := func() antlr.Token {
				for {
					token := lexer.NextToken()
					if token.GetTokenType() == antlr.TokenEOF || token.GetChannel() == antlr.TokenDefaultChannel {
						return token
					}
					budget.step()
				}
			}
			first := nextSignificant()
			second := nextSignificant()
			candidate = first.GetTokenType() == KQLLexerIDENTIFIER && second.GetText() == "|"
			if candidate {
				for token := first; token.GetTokenType() != antlr.TokenEOF; token = nextSignificant() {
					budget.step()
					var name string
					switch token.GetTokenType() {
					case KQLLexerERROR_CHAR:
						candidate = false
						sensitive = true
					case KQLLexerQUOTED_IDENTIFIER:
						var ok bool
						name, ok = decodedColumnName(token.GetText(), budget)
						if !ok {
							candidate = false
						}
					default:
						// The grammar admits keyword tokens as identifiers.
						// Check their authored spelling too; string literals,
						// punctuation and compound tokens are not simple names.
						if singleTokenLetName(token.GetText()) {
							name = token.GetText()
						}
					}
					if name != "" && names[name] {
						references = true
					}
				}
			}
			if len(lexerErrors.errors) > 0 {
				candidate = false
				sensitive = true
			}
		}
		switch {
		case sensitive:
			declaration.Diagnostic = "let-declaration: normalization-sensitive escapes or unexpected tokens prevent lexical ownership"
		case references:
			declaration.Diagnostic = "let-declaration: lexical dependencies are not composed"
		case !candidate:
			declaration.Diagnostic = "let-declaration: only independent identifier-led tabular pipelines are analyzed"
		default:
			local := extractIndependentLetRHS(binding.Expression, names, budget)
			if local == nil || len(local.Errors) != 0 || local.Dataflow == nil {
				declaration.Diagnostic = "let-declaration: RHS could not be analyzed independently"
			} else {
				declaration.Result = local
			}
		}
		budget.reserveMetadataStrings(0, declaration.Diagnostic)
		result = append(result, declaration)
	}
	return result
}

// Additive analysis must not turn an unsupported unused RHS into a root
// failure. Resource limits and cancellation still abort the entire request.
func extractIndependentLetRHS(expression string, names map[string]bool, budget *parseBudget) (result *ParseResult) {
	defer func() {
		if value := recover(); value != nil {
			if failure, ok := value.(budgetAbort); ok && strings.HasPrefix(failure.err.Error(), "dataflow source unavailable:") {
				result = nil
				return
			}
			panic(value)
		}
	}()
	return extractConditionsSource(kqlExtractionSource{Authored: expression, OmitLetDeclarations: true, DeclarationNames: names}, budget)
}

// Match the lexer IDENTIFIER spelling exactly, while also admitting keyword
// spellings that the grammar accepts in identifier positions. No trimming or
// dotted qualification is allowed here.
func singleTokenLetName(name string) bool {
	if len(name) == 0 || !isIdentStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isIdentChar(name[i]) {
			return false
		}
	}
	return true
}

// Check the actual mapped-normalization output before graph construction. This
// catches every synthetic identifier introduced by that pass rather than a list
// of known renames. Child extractions repeat the check after their own pass.
func normalizedLetIndependenceProven(tokens []antlr.Token, names map[string]bool, budget *parseBudget) bool {
	for _, token := range tokens {
		budget.step()
		if token.GetChannel() != antlr.TokenDefaultChannel || token.GetTokenType() == antlr.TokenEOF {
			continue
		}
		name := token.GetText()
		switch token.GetTokenType() {
		case KQLLexerERROR_CHAR:
			return false
		case KQLLexerQUOTED_IDENTIFIER:
			var ok bool
			name, ok = decodedColumnName(name, budget)
			if !ok {
				return false
			}
		default:
			budget.reserveWork(len(name))
			if !singleTokenLetName(name) {
				continue
			}
		}
		if names[name] {
			return false
		}
	}
	return true
}

// plainLetAlias proves an authored source consists only of a single identifier
// enclosed in balanced parentheses and trivia. No normalization is involved.
// Stop at the first other construct, so scalar payloads and pipelines are not
// scanned again. Only successful candidates undergo native grammar validation.
func plainLetAlias(expression string, budget *parseBudget) (string, bool) {
	budget.check()
	at, ok := letHeaderTrivia(expression, 0, budget)
	if !ok {
		return "", false
	}
	depth := 0
	for at < len(expression) && expression[at] == '(' {
		budget.step()
		depth++
		at, ok = letHeaderTrivia(expression, at+1, budget)
		if !ok {
			return "", false
		}
	}
	if at >= len(expression) {
		return "", false
	}
	start := at
	name := ""
	if expression[at] == '[' {
		end, _, valid := columnNameSpan(expression, at, budget)
		if !valid {
			return "", false
		}
		name, ok = decodedColumnName(expression[at:end], budget)
		if !ok {
			return "", false
		}
		at = end
	} else {
		if !isIdentStart(expression[at]) {
			return "", false
		}
		for at < len(expression) && isIdentChar(expression[at]) {
			budget.step()
			at++
		}
		name = expression[start:at]
	}
	at, ok = letHeaderTrivia(expression, at, budget)
	if !ok {
		return "", false
	}
	for depth > 0 && at < len(expression) && expression[at] == ')' {
		budget.step()
		depth--
		at, ok = letHeaderTrivia(expression, at+1, budget)
		if !ok {
			return "", false
		}
	}
	if name == "" || depth != 0 || at != len(expression) {
		return "", false
	}
	budget.reserveWork(len(expression))
	errors := &errorListener{budget: budget}
	// Native source parsing is separate from the normalized/portable ASTs.
	stream := preflight(expression, budget, true, errors)
	// Query grammar permits boolean tokens as table names, but a let RHS
	// interprets them as scalar literals. Quoted identifiers are single tokens
	// and retain their decoded name even when it spells a literal keyword.
	for _, token := range stream.GetAllTokens() {
		budget.step()
		switch token.GetTokenType() {
		case KQLLexerTRUE, KQLLexerFALSE, KQLLexerNULL,
			KQLLexerSTRING_LITERAL, KQLLexerVERBATIM_STRING, KQLLexerMULTILINE_STRING,
			KQLLexerINT_NUMBER, KQLLexerLONG_NUMBER, KQLLexerREAL_NUMBER,
			KQLLexerDECIMAL_NUMBER, KQLLexerHEX_NUMBER, KQLLexerDATETIME_LITERAL,
			KQLLexerTIMESPAN_LITERAL, KQLLexerTIMESPAN_SHORT, KQLLexerGUID_LITERAL,
			KQLLexerDYNAMIC_LITERAL:
			return "", false
		}
	}
	parser := NewKQLParser(&budgetTokenStream{CommonTokenStream: stream, budget: budget})
	parser.RemoveErrorListeners()
	parser.AddErrorListener(errors)
	tree := parser.Query()
	if len(errors.errors) != 0 || tree.TabularExpression() == nil || len(tree.AllStatement()) != 0 {
		return "", false
	}
	return name, true
}
