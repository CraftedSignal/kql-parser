package kql

import "github.com/antlr4-go/antlr/v4"

// nativeSyntaxIntervalHasBlockComment validates authored token intervals with
// the same charged stream used by the parser. Invalid recovery spans fail
// closed so an incomplete tree cannot publish native syntax callbacks.
func nativeSyntaxIntervalHasBlockComment(stream antlr.TokenStream, start, stop antlr.Token) bool {
	if stream == nil || start == nil || stop == nil {
		return true
	}
	first, last := start.GetTokenIndex(), stop.GetTokenIndex()
	if first < 0 || last < first || first >= stream.Size() || last >= stream.Size() {
		return true
	}
	for index := first; index <= last; index++ {
		token := stream.Get(index)
		if token == nil || token.GetTokenIndex() != index {
			return true
		}
		if token.GetTokenType() == KQLParserBLOCK_COMMENT {
			return true
		}
	}
	return false
}
