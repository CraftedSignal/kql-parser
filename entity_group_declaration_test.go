package kql

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/antlr4-go/antlr/v4"
)

func TestEntityGroupDeclarationUsesContextualLexerMode(t *testing.T) {
	query := "// café\nlet ['G'] = entity_group // entities\n [cluster('C1').database('DB1'), ['Event Table']]; Events | where X == 1"
	wantRune := utf8.RuneCountInString(query[:strings.Index(query, " [cluster")+1])
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	var opener antlr.Token
	for token := lexer.NextToken(); token.GetTokenType() != antlr.TokenEOF; token = lexer.NextToken() {
		if token.GetText() == "[" {
			opener = token
			break
		}
	}
	if opener == nil {
		t.Fatal("entity_group opener was not emitted")
	}
	if opener.GetTokenType() != KQLLexerENTITY_GROUP_OPEN || opener.GetStart() != wantRune || opener.GetStop() != wantRune {
		t.Fatalf("opener token type/span = %d/%d..%d, want %d at rune %d", opener.GetTokenType(), opener.GetStart(), opener.GetStop(), KQLLexerENTITY_GROUP_OPEN, wantRune)
	}
	if errs := ValidateContext(context.Background(), query); len(errs) != 0 {
		t.Fatalf("ValidateContext rejected declaration: %v", errs)
	}
	result := ExtractConditions(query)
	if len(result.Errors) != 0 || len(result.Conditions) != 1 || len(result.DataSources) != 1 || result.DataSources[0] != "Events" {
		t.Fatalf("outer query ownership changed: %#v", result)
	}
}

func TestEntityGroupMalformedDeclarationsFailNativeAndPublicParsers(t *testing.T) {
	for _, query := range []string{
		`let G = entity_group []; Events`,
		`let G = entity_group [cluster('C1').database('DB1'),]; Events`,
		`let G = entity_group [,cluster('C1').database('DB1')]; Events`,
		`let G = entity_group [Events | where X == 1]; Events`,
		`let G = entity_group [cluster('C1').database('DB1')] trailing; Events`,
		`let G = entity_group [T[0,1]]; Events`,
		`let G = entity_group [T[foo+]]; Events`,
		`let G = entity_group [(T[0,1])]; Events`,
		`let G = entity_group [(T[foo+])]; Events`,
		`let G = entity_group [dynamic([1,])]; Events`,
		`let G = entity_group [dynamic({"x":T[0]})]; Events`,
	} {
		t.Run(query, func(t *testing.T) {
			parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(query)), antlr.TokenDefaultChannel))
			parser.RemoveErrorListeners()
			nativeErrors := &errorListener{}
			parser.AddErrorListener(nativeErrors)
			parser.Query()
			if len(nativeErrors.errors) == 0 {
				t.Fatal("native parser accepted malformed entity_group declaration")
			}
			if errs := Validate(query); len(errs) == 0 {
				t.Fatal("Validate accepted malformed entity_group declaration")
			}
			result := ExtractConditions(query)
			if len(result.Errors) == 0 || len(result.Conditions) != 0 {
				t.Fatalf("malformed declaration returned partial extraction: %#v", result)
			}
		})
	}
}

func TestEntityGroupLexerContextResetsAndKeepsIndexing(t *testing.T) {
	direct := NewKQLLexer(antlr.NewInputStream(`let G = entity_group [T]; T`))
	var directModeOpener bool
	var directTokens []string
	for _, token := range direct.GetAllTokens() {
		directTokens = append(directTokens, token.GetText()+":"+strconv.Itoa(token.GetTokenType()))
		if token.GetTokenType() == KQLLexerENTITY_GROUP_OPEN {
			directModeOpener = true
			break
		}
	}
	if !directModeOpener {
		t.Fatalf("direct GetAllTokens did not use contextual entity_group mode: %v", directTokens)
	}
	direct.Reset()
	if token := direct.NextToken(); token.GetTokenType() != KQLLexerLET {
		t.Fatalf("Reset did not restart input, first token = %s", token.GetText())
	}
	var resetModeOpener bool
	for token := direct.NextToken(); token.GetTokenType() != antlr.TokenEOF; token = direct.NextToken() {
		if token.GetTokenType() == KQLLexerENTITY_GROUP_OPEN {
			resetModeOpener = true
			break
		}
	}
	if !resetModeOpener {
		t.Fatal("Reset did not restore entity_group contextual mode")
	}

	query := `let entity_group = dynamic([1]); let X = dynamic([1]); print x = X[0], y = "\uE000"`
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	for token := lexer.NextToken(); token.GetTokenType() != antlr.TokenEOF; token = lexer.NextToken() {
		if token.GetTokenType() == KQLLexerENTITY_GROUP_OPEN {
			t.Fatalf("ordinary index opener at %d became entity_group syntax", token.GetStart())
		}
	}
	if errs := ValidateContext(context.Background(), query); len(errs) != 0 {
		t.Fatalf("shadowed index rejected: %v", errs)
	}

	reused := NewKQLLexer(antlr.NewInputStream(`let G = entity_group [T]; T`))
	reused.SetInputStream(antlr.NewInputStream(`print 1`))
	for token := reused.NextToken(); token.GetTokenType() != antlr.TokenEOF; token = reused.NextToken() {
		if token.GetTokenType() == KQLLexerENTITY_GROUP_OPEN {
			t.Fatal("lexer reuse leaked entity_group context")
		}
	}
	reused.SetInputStream(antlr.NewInputStream(`let G = entity_group [T]; T`))
	for token := reused.NextToken(); token.GetTokenType() != antlr.TokenEOF; token = reused.NextToken() {
		if token.GetTokenType() == KQLLexerENTITY_GROUP_OPEN {
			return
		}
	}
	t.Fatal("reused lexer did not restore entity_group context")
}

func TestEntityGroupLocalBindingDoesNotHideOuterSource(t *testing.T) {
	for _, query := range []string{
		"let F=(){let G=entity_group[T]; Hidden}; let G=Events; G | where X==1",
		"let F = () {\n let G = entity_group [T, U];\n Hidden\n};\nlet G = Events;\nG | where X == 1",
		"let F = () {\n let ['G'] = entity_group [T, U];\n Hidden\n};\nlet G = Events;\nG | where X == 1",
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || len(result.DataSources) != 1 || result.DataSources[0] != "Events" {
			t.Errorf("local entity_group binding changed outer source ownership: %#v", result)
		}
	}
}

func TestEntityGroupAcceptsParenthesizedIndexExpressions(t *testing.T) {
	for _, query := range []string{
		`let G=entity_group[(T[0]+1)]; Events`,
		`let G=entity_group[(T[0])]; Events`,
		`let G=entity_group[(T.a[0])]; Events`,
		`let G=entity_group[(call()[0])]; Events`,
		`let G=entity_group[(T[0]+U[1]*2)]; Events`,
		`let G=entity_group[((T[0]+U[1])*2)]; Events`,
		`let G=entity_group[iff(T[0] > 0, T[1], 0)]; Events`,
		`let G=entity_group[array_length(dynamic([1,2]))]; Events`,
		`let G=entity_group[pack_array(T[0], T[1])]; Events`,
		`let G=entity_group[dynamic([1,2])]; Events`,
		`let G=entity_group[dynamic({"x":1})]; Events`,
		`let G=entity_group[dynamic({'x':1})]; Events`,
		`let G=entity_group[dynamic({@"x":1})]; Events`,
		`let G=entity_group[dynamic({"a":datetime(1970-05-11)})]; Events`,
		`let G=entity_group[dynamic({"t":timespan(1d),"r":real(1.2),"g":guid("01234567-89ab-cdef-0123-456789abcdef"),"b":bool(true),"n":long(2)})]; Events`,
		`let G=entity_group[dynamic(['single'])]; Events`,
		`let G=entity_group[dynamic([@"verbatim"])]; Events`,
		`let G=entity_group[dynamic(['it''s'])]; Events`,
		`let G=entity_group[dynamic([dynamic([1])])]; Events`,
		`let G=entity_group[dynamic([[1,2],[3,4]])]; Events`,
		`let G=entity_group[dynamic([{"x":[1,2]}])]; Events`,
		`let G=entity_group[dynamic([datetime()])]; Events`,
		`let G=entity_group[dynamic([datetime(,)])]; Events`,
		`let G=entity_group[dynamic ({"x":1})]; Events`,
	} {
		t.Run(query, func(t *testing.T) {
			if errs := Validate(query); len(errs) != 0 {
				t.Fatalf("valid parenthesized member rejected: %v", errs)
			}
		})
	}
}

func TestEntityGroupPostfixIndexDoesNotWidenGlobalGrammar(t *testing.T) {
	for _, query := range []string{`print T[foo+]`, `print T[0,1]`} {
		if errs := Validate(query); len(errs) == 0 {
			t.Errorf("global expression grammar accepted malformed index %q", query)
		}
	}
}

func TestEntityGroupParserContextIsRestoredAfterMalformedDeclaration(t *testing.T) {
	query := `let G=entity_group[dynamic([1,])]; print T[foo+]`
	parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(query)), antlr.TokenDefaultChannel))
	parser.RemoveErrorListeners()
	listener := &errorListener{}
	parser.AddErrorListener(listener)
	parser.Query()
	if parser.entityGroupExpressionDepth != 0 {
		t.Fatalf("entity-group parser context leaked after malformed declaration: depth=%d", parser.entityGroupExpressionDepth)
	}
}

func TestDynamicCallParserContextIsRestoredAfterDepthFailure(t *testing.T) {
	depth := 129
	query := strings.Repeat("(", depth) + "1" + strings.Repeat(")", depth)
	parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(query)), antlr.TokenDefaultChannel))
	parser.RemoveErrorListeners()
	listener := &errorListener{}
	parser.AddErrorListener(listener)
	parser.DynamicCallContent()
	if len(listener.errors) == 0 {
		t.Fatal("balanced nested groups did not exercise the dynamic-call depth guard")
	}
	if parser.dynamicCallDepth != 0 {
		t.Fatalf("dynamic-call parser context leaked after a depth failure: depth=%d", parser.dynamicCallDepth)
	}
}

func TestEntityGroupDynamicLiteralValidationBoundsNesting(t *testing.T) {
	depth := 129
	raw := "dynamic(" + strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth) + ")"
	if validKustoDynamicLiteral(raw, nil) {
		t.Fatal("dynamic literal nesting exceeded the supported validation depth")
	}
}

func TestDynamicLiteralValidationAppliesOutsideEntityGroups(t *testing.T) {
	for _, query := range []string{
		`print x=dynamic(['it''s'])`,
		`print x=dynamic([datetime()])`,
		`print x=dynamic([datetime(,)])`,
		`print x=dynamic ({"x":1})`,
		`print x=dynamic([1.])`,
		`print x=dynamic([1m,1.0m])`,
		`print x=dynamic(["a""b"])`,
		"print x=dynamic([\"a\" \"b\", \"a\" @\"b\", \"a\" h\"b\", \"a\" \"\"\"b\"\"\", \"a\" ```b```])",
		`print x=dynamic([h"abc",h'abc',h@"abc"] )`,
		"print x=dynamic([1\u00a0])",
		"print x=dynamic([1\u2003])",
		"print x=dynamic([1\u3000])",
	} {
		if errs := Validate(query); len(errs) != 0 {
			t.Errorf("oracle-valid dynamic literal rejected outside entity_group, %q: %v", query, errs)
		}
	}
	for _, query := range []string{
		`print x=dynamic([--1])`,
		`print x=dynamic([+-1])`,
		`print x=dynamic([+1])`,
		`print x=dynamic([.5])`,
		`print x=dynamic([1L])`,
		`print x=dynamic([1.0M])`,
		`print x=dynamic([-1m])`,
		`print x=dynamic([1e2m])`,
		`print x=dynamic([0xFFm])`,
		`print x=dynamic([int(1)])`,
		`print x=dynamic([string("x")])`,
		`print x=dynamic(["a\qb"])`,
		`print x=dynamic([@h"abc"])`,
		`print x=dynamic([DATETIME(2024-01-01)])`,
		`print x=dynamic([1])])`,
	} {
		if errs := Validate(query); len(errs) == 0 {
			t.Errorf("oracle-invalid dynamic literal accepted outside entity_group, %q", query)
		}
	}
	if errs := Validate(`T | where A[dynamic([1])] == 1`); len(errs) != 0 {
		t.Fatalf("dynamic literal in an indexed expression was rejected: %v", errs)
	}
	if errs := Validate(`print x=dynamic([1,])`); len(errs) == 0 {
		t.Fatal("ordinary dynamic literal accepted a trailing array comma")
	}
	if errs := Validate(`print x=dynamic([dynamic([1])])`); len(errs) != 0 {
		t.Fatalf("ordinary nested dynamic literal rejected: %v", errs)
	}
	if errs := Validate(`print x=dynamic([[1,2],[3,4]])`); len(errs) != 0 {
		t.Fatalf("ordinary nested arrays rejected: %v", errs)
	}
	deep := "print x=dynamic(" + strings.Repeat("[", 60_000) + "0" + strings.Repeat("]", 60_000) + ")"
	if errs := Validate(deep); len(errs) == 0 {
		t.Fatal("dynamic literal nesting exceeded the supported validation depth")
	}
}

func TestDynamicLiteralLexerKeepsNestedValueInOnePublicToken(t *testing.T) {
	literal := `dynamic([[1,2],["close ] brace } parenthesis )",dynamic([3])]])`
	lexer := NewKQLLexer(antlr.NewInputStream(literal))
	token := lexer.NextToken()
	if token.GetTokenType() != KQLLexerDYNAMIC_LITERAL || token.GetText() != literal {
		t.Fatalf("dynamic literal token did not retain the complete nested value: type=%d text=%q", token.GetTokenType(), token.GetText())
	}
	if next := lexer.NextToken(); next.GetTokenType() != antlr.TokenEOF {
		t.Fatalf("nested dynamic literal left trailing token %q", next.GetText())
	}
}

func TestDynamicScalarCallKeepsExistingPublicLexerTokens(t *testing.T) {
	lexer := NewKQLLexer(antlr.NewInputStream(`dynamic(-1)`))
	first := lexer.NextToken()
	second := lexer.NextToken()
	if first.GetTokenType() != KQLLexerTYPE_DYNAMIC || second.GetTokenType() != KQLLexerLPAREN {
		t.Fatalf("scalar dynamic call tokenization changed: %d %q, %d %q", first.GetTokenType(), first.GetText(), second.GetTokenType(), second.GetText())
	}
}

func TestDynamicLiteralKeepsPublicLiteralContextGetter(t *testing.T) {
	parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(`dynamic([1])`)), antlr.TokenDefaultChannel))
	literal := parser.Literal()
	if got := literal.DYNAMIC_LITERAL(); got == nil || got.GetText() != `dynamic([1])` {
		t.Fatalf("literal dynamic token getter missing or changed: %v", got)
	}
}

func TestDynamicScalarCallKeepsStandardFunctionCallContext(t *testing.T) {
	parser := NewKQLParser(antlr.NewCommonTokenStream(NewKQLLexer(antlr.NewInputStream(`dynamic(1)`)), antlr.TokenDefaultChannel))
	call := parser.FunctionCall()
	if call.Identifier() == nil || call.ArgumentList() == nil {
		t.Fatalf("valid scalar dynamic call lost standard function-call children: identifier=%v arguments=%v", call.Identifier(), call.ArgumentList())
	}
}
