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
