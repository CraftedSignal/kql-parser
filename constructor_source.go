package kql

import (
	"fmt"
	"sort"
	"strings"

	"github.com/antlr4-go/antlr/v4"
)

// A constructor schema belongs to its authenticated source occurrence. It is
// deliberately independent of row execution and never creates an input scope.
type kqlConstructorColumn struct{ name, declaredType, expression string }
type kqlConstructorSource struct {
	command, source string
	columns         []kqlConstructorColumn
	supported       bool
	inventorySpan   *kqlByteSpan // Authenticated structural source, independent of schema/row support.
}

func (e *conditionExtractor) constructorSource(source ITabularSourceContext) kqlConstructorSource {
	if source == nil {
		return kqlConstructorSource{}
	}
	if value, ok := e.constructors[source]; ok {
		return value
	}
	value := e.analyzeConstructorSource(source)
	if e.constructors == nil {
		e.budget.reserveWork(1)
		e.constructors = make(map[ITabularSourceContext]kqlConstructorSource)
	}
	e.budget.reserveWork(1)
	e.constructors[source] = value
	return value
}

func (e *conditionExtractor) analyzeConstructorSource(source ITabularSourceContext) (result kqlConstructorSource) {
	e.budget.step()
	// Splitter syntax failures mean an unsupported constructor, while budget and
	// cancellation failures retain the extraction's atomic failure behavior.
	defer func() {
		if value := recover(); value != nil {
			if failure, ok := value.(budgetAbort); ok && strings.HasPrefix(failure.err.Error(), "membership source preservation failed:") {
				result.columns = nil
				result.supported = false
				return
			}
			panic(value)
		}
	}()
	if source.PRINT() != nil {
		result.command = "print"
	} else if source.RANGE() != nil {
		result.command = "range"
	} else if source.Datatable() != nil {
		result.command = "datatable"
	}
	if result.command == "" && (source.TableName() == nil || source.GetText() != "DatatableResult" && source.GetText() != "ExtDataResult") {
		return result
	}
	if e.sourceOwners == nil {
		return result
	}
	if !constructorSyntaxComplete(source, e.budget) {
		return result
	}
	text, ok := e.sourceOwners.authoredContext(source, e.budget)
	if !ok {
		return result
	}
	result.source = text
	var first antlr.Token
	if result.command == "" {
		// Recognition uses the retained authentic token stream, never the spelling
		// of the lowered placeholder (which may also be an authored table name).
		var found bool
		first, found = e.constructorTokenStart(source)
		if !found {
			return kqlConstructorSource{}
		}
		switch first.GetTokenType() {
		case KQLLexerDATATABLE:
			result.command = "datatable"
		case KQLLexerEXTERNALDATA:
			result.command = "externaldata"
		default:
			return kqlConstructorSource{}
		}
	}
	if result.command == "datatable" || result.command == "externaldata" {
		if first == nil {
			first, _ = e.constructorTokenStart(source)
		}
		result.inventorySpan = e.constructorInventorySpan(source, first)
	}
	seen := make(map[string]bool)
	add := func(name, typ, expression string) bool {
		e.budget.step()
		if name == "" || seen[name] {
			return false
		}
		e.budget.reserveMetadataStrings(2, name, typ, expression)
		seen[name] = true
		result.columns = append(result.columns, kqlConstructorColumn{name, typ, expression})
		return true
	}
	switch result.command {
	case "print":
		args := source.PrintArgList()
		if args == nil {
			return result
		}
		printArgs := args.AllPrintArg()
		mixedPrint := len(printArgs) == 2 && printArgs[0].ASSIGN() == nil && printArgs[1].ASSIGN() != nil
		allUnnamedPrint := len(printArgs) >= 2
		if allUnnamedPrint {
			for _, arg := range printArgs {
				if arg.ASSIGN() != nil {
					allUnnamedPrint = false
					break
				}
			}
		}
		for i, arg := range printArgs {
			e.budget.step()
			unassignedSupported := len(printArgs) == 1 || allUnnamedPrint || mixedPrint && i == 0
			if arg.Expression() == nil || arg.ASSIGN() == nil && !unassignedSupported {
				return result
			}
			name := ""
			if arg.ASSIGN() == nil {
				name = fmt.Sprintf("print_%d", i)
			} else if arg.Identifier() != nil {
				name = e.authoredIdentifier(arg.Identifier())
			} else if quoted := arg.QUOTED_IDENTIFIER(); quoted != nil {
				authored, found := e.sourceOwners.authoredToken(quoted.GetSymbol(), e.budget)
				if !found {
					return result
				}
				name, found = decodedColumnName(authored, e.budget)
				if !found {
					return result
				}
			}
			expression, found := e.sourceOwners.authoredContext(arg.Expression(), e.budget)
			if !found || !add(name, "", expression) {
				return result
			}
		}
	case "range":
		if source.Identifier() == nil || len(source.AllExpression()) != 3 || !add(e.authoredIdentifier(source.Identifier()), "", "") {
			return result
		}
	case "datatable", "externaldata":
		if first == nil {
			var found bool
			first, found = e.constructorTokenStart(source)
			if !found {
				return result
			}
		}
		if e.authoredStream == nil {
			return result
		}
		saved := e.authoredStream.Index()
		defer e.authoredStream.Seek(saved)
		e.authoredStream.Seek(first.GetTokenIndex())
		if e.authoredStream.LA(1) != KQLLexerDATATABLE && e.authoredStream.LA(1) != KQLLexerEXTERNALDATA {
			return result
		}
		e.authoredStream.Consume()
		if e.authoredStream.LA(1) != KQLLexerLPAREN {
			return result
		}
		e.authoredStream.Consume()

		schema, close, complete := parseConstructorSchema(&budgetTokenStream{CommonTokenStream: e.authoredStream, budget: e.budget}, e.budget)
		if !complete {
			return result
		}

		offsets := e.constructorRuneBytes()
		original := e.sourceOwners.source.Original
		tokenText := func(ctx antlr.ParserRuleContext) (string, bool) {
			if ctx == nil || ctx.GetStart() == nil || ctx.GetStop() == nil || ctx.GetStart().GetTokenIndex() < 0 || ctx.GetStop().GetTokenIndex() < 0 {
				return "", false
			}
			lo, hi := ctx.GetStart().GetStart(), ctx.GetStop().GetStop()+1
			if lo < 0 || hi < lo || hi >= len(offsets) {
				return "", false
			}
			return original[offsets[lo]:offsets[hi]], true
		}
		for _, column := range schema.AllDatatableColumn() {
			e.budget.step()
			var name string
			if column.Identifier() != nil {
				authored, found := tokenText(column.Identifier())
				if !found {
					return result
				}
				name = decodeKQLIdentifier(authored, e.budget)
			} else if quoted := column.QUOTED_IDENTIFIER(); quoted != nil {
				token := quoted.GetSymbol()
				if token.GetTokenIndex() < 0 || token.GetStart() < 0 || token.GetStop()+1 >= len(offsets) {
					return result
				}
				var found bool
				name, found = decodedColumnName(original[offsets[token.GetStart()]:offsets[token.GetStop()+1]], e.budget)
				if !found {
					return result
				}
			}
			typ, found := tokenText(column.TypeSpecifier())
			if !found || !constructorScalarType(typ) || !add(name, typ, "") {
				return result
			}
		}
		if close.GetTokenIndex() < 0 || close.GetStop()+1 >= len(offsets) {
			return result
		}
		normalized, found := e.sourceOwners.contextSpan(source)
		if !found {
			return result
		}
		origin, found := e.sourceOwners.authoredOrigin(normalized, e.budget)
		if !found {
			return result
		}
		if offsets[close.GetStop()+1] > origin.End {
			return result
		}
		relativeClose := offsets[close.GetStop()+1] - origin.Start
		end, values := membershipConstructorTail(text, relativeClose, result.command == "externaldata", e.budget)
		if membershipSkipTrivia(text, end, e.budget) != len(text) {
			return result
		}
		// Row arity is relevant only to datatable. External URI count does not
		// correspond to output columns; neither source establishes row values.
		if len(result.columns) == 0 || result.command == "datatable" && len(values)%len(result.columns) != 0 || result.command == "externaldata" && len(values) == 0 {
			return result
		}
	}
	result.supported = len(result.columns) > 0
	return result
}

// constructorInventorySpan authenticates only this source context's complete
// structural constructor. Schema admission and literal-row proof stay separate.
func (e *conditionExtractor) constructorInventorySpan(source ITabularSourceContext, first antlr.Token) *kqlByteSpan {
	if first == nil || first.GetTokenType() != KQLLexerDATATABLE && first.GetTokenType() != KQLLexerEXTERNALDATA {
		return nil
	}
	normalized, ok := e.sourceOwners.contextSpan(source)
	if !ok {
		return nil
	}
	origin, ok := e.sourceOwners.authoredOrigin(normalized, e.budget)
	if !ok {
		return nil
	}
	offsets := e.constructorRuneBytes()
	if first.GetStart() < 0 || first.GetStart() >= len(offsets) {
		return nil
	}
	start := offsets[first.GetStart()] - origin.Start
	text := e.sourceOwners.source.Original[origin.Start:origin.End]
	if start < 0 || start >= len(text) || membershipSkipTrivia(text, 0, e.budget) != start {
		return nil
	}
	open, ok := letHeaderTrivia(text, start+len(first.GetText()), e.budget)
	if !ok || open >= len(text) || text[open] != '(' {
		return nil
	}
	close := findKQLMatchingParen(text, open, e.budget)
	if close < 0 {
		return nil
	}
	_, _, end := membershipConstructorEnd(text, close+1, first.GetTokenType() == KQLLexerEXTERNALDATA, e.budget)
	if membershipSkipTrivia(text, end, e.budget) != len(text) {
		return nil
	}
	e.budget.reserveMetadata(1, 0)
	return &normalized
}

// Only spans proven by this extractor belong to its normalized source map.
func (e *conditionExtractor) constructorInventorySpans() []kqlByteSpan {
	var spans []kqlByteSpan
	for _, constructor := range e.constructors {
		e.budget.step()
		if constructor.inventorySpan != nil {
			spans = appendTemporary(spans, e.budget, *constructor.inventorySpan)
		}
	}
	return spans
}

func constructorTypedSchema(command string) bool {
	return command == "datatable" || command == "externaldata"
}

func constructorScalarType(text string) bool {
	switch strings.ToLower(text) {
	case "bool", "datetime", "decimal", "double", "dynamic", "guid", "int", "long", "real", "string", "timespan":
		return true
	}
	return false
}

func (e *conditionExtractor) constructorTokenStart(source ITabularSourceContext) (antlr.Token, bool) {
	if e.authoredStream == nil || e.sourceOwners == nil {
		return nil, false
	}
	span, ok := e.sourceOwners.contextSpan(source)
	if !ok {
		return nil, false
	}
	origin, ok := e.sourceOwners.authoredOrigin(span, e.budget)
	if !ok {
		return nil, false
	}
	offsets := e.constructorRuneBytes()
	tokens := e.authoredStream.GetAllTokens()
	// Preflight retains lexer-order tokens with authored rune offsets. Exclude
	// EOF so its empty span never participates in source ownership.
	end := len(tokens)
	if end > 0 && tokens[end-1].GetTokenType() == antlr.TokenEOF {
		end--
	}
	first := sort.Search(end, func(i int) bool {
		e.budget.step()
		start := tokens[i].GetStart()
		if start < 0 || start >= len(offsets) {
			sourceAbort("invalid authored constructor token offset")
		}
		return offsets[start] >= origin.Start
	})
	for _, token := range tokens[first:end] {
		e.budget.step()
		start := token.GetStart()
		if start < 0 || start >= len(offsets) {
			sourceAbort("invalid authored constructor token offset")
		}
		if offsets[start] >= origin.End {
			break
		}
		if token.GetChannel() == antlr.TokenDefaultChannel {
			return token, true
		}
	}
	return nil, false
}

func (b *kqlDataflowBuilder) generateSource(source kqlConstructorSource, pipeline int) {
	b.budget.step()
	stage := DataflowStage{ID: fmt.Sprintf("t%d", len(b.flow.Stages)), Pipeline: pipeline, PipeStage: -1, Command: source.command, Source: source.source, Effect: "generate"}
	b.budget.reserveMetadataStrings(1, stage.ID, stage.Command, stage.Source, stage.Effect)
	for _, column := range source.columns {
		b.addBinding(&stage, column.name, "generated", column.expression, "")
		binding := &b.flow.Bindings[len(b.flow.Bindings)-1]
		b.budget.reserveMetadataStrings(0, column.declaredType)
		binding.DeclaredType = column.declaredType
	}
	stage.OutputScopeID = b.scope(pipeline, "closed", "", "", stage.BindingIDs, nil)
	b.current[pipeline] = stage.OutputScopeID
	b.flow.Stages = append(b.flow.Stages, stage)
}

func (e *conditionExtractor) constructorRuneBytes() []int {
	if e.authoredRuneBytes == nil {
		e.authoredRuneBytes = newKQLRuneByteIndex(e.sourceOwners.source.Original, e.budget)
	}
	return e.authoredRuneBytes
}

// A recovered grammar context is never an authoritative source schema.
func constructorSyntaxComplete(tree antlr.Tree, budget *parseBudget) bool {
	budget.step()
	if _, bad := tree.(antlr.ErrorNode); bad {
		return false
	}
	if token, ok := tree.(antlr.TerminalNode); ok && token.GetSymbol().GetTokenIndex() < 0 {
		return false
	}
	// DatatableRows alone may consume no tokens. Its original delimiter (or
	// the bounded row-proof EOF) proves this specific epsilon production.
	if rows, ok := tree.(*DatatableRowsContext); ok && rows.GetChildCount() == 0 {
		start := rows.GetStart()
		if start != nil && start.GetTokenIndex() >= 0 && (start.GetTokenType() == KQLLexerRBRACKET || start.GetTokenType() == antlr.TokenEOF) {
			return true
		}
	}
	if ctx, ok := tree.(antlr.ParserRuleContext); ok && (ctx.GetStart() == nil || ctx.GetStop() == nil || ctx.GetStart().GetTokenIndex() < 0 || ctx.GetStop().GetTokenIndex() < ctx.GetStart().GetTokenIndex()) {
		return false
	}
	for _, child := range tree.GetChildren() {
		if !constructorSyntaxComplete(child, budget) {
			return false
		}
	}
	return true
}

// Schema syntax proof is shared by original source ownership and the authored
// token producer. Type/column/value ownership stays with the source analyzer.
func parseConstructorSchema(stream antlr.TokenStream, budget *parseBudget) (IDatatableSchemaContext, antlr.Token, bool) {
	listener := &errorListener{budget: budget}
	parser := NewKQLParser(stream)
	parser.RemoveErrorListeners()
	parser.AddErrorListener(listener)
	schema := parser.DatatableSchema()
	close := parser.GetCurrentToken()
	complete := len(listener.errors) == 0 && constructorSyntaxComplete(schema, budget) && close.GetTokenType() == KQLLexerRPAREN && close.GetTokenIndex() >= 0
	return schema, close, complete
}
