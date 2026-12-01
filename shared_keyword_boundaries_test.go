package kql

import (
	"strings"
	"testing"
)

// Kusto identifiers may contain UTF-8 letters and digits. Normalization
// keyword searches must not recognize keyword text inside a longer name.
// https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names
func TestSharedKeywordSearchRespectsIdentifierBoundaries(t *testing.T) {
	for _, keyword := range []string{"union", "lookup", "summarize", "join", "externaldata", "by"} {
		for _, name := range []string{"α" + keyword, keyword + "β", "名" + keyword + "字", "x_" + keyword, keyword + "_x", keyword + "1"} {
			t.Run(name, func(t *testing.T) {
				input := name + " | " + keyword + " (T)"
				want := strings.Index(input, " | ") + len(" | ")
				if got := indexKeyword(input, keyword, 0); got != want {
					t.Errorf("indexKeyword(%q) = %d, want %d", input, got, want)
				}
				if got := indexKeywordOutsideStrings(input, keyword, 0); got != want {
					t.Errorf("indexKeywordOutsideStrings(%q) = %d, want %d", input, got, want)
				}
				if strings.HasPrefix(name, keyword) && hasKeywordPrefix(name, keyword) {
					t.Errorf("hasKeywordPrefix(%q, %q) matched inside an identifier", name, keyword)
				}
			})
		}
	}
}

func TestSharedKeywordSearchAcceptsRealBoundaries(t *testing.T) {
	for _, input := range []string{"union", "union ", "union(", "union|"} {
		if !hasKeywordPrefix(input, "union") || indexKeyword(input, "union", 0) != 0 || indexKeywordOutsideStrings(input, "union", 0) != 0 {
			t.Errorf("real keyword boundary rejected: %q", input)
		}
	}
	input := `"union" union (T)`
	if got, want := indexKeywordOutsideStrings(input, "union", 0), len(`"union" `); got != want {
		t.Errorf("quoted keyword search = %d, want %d", got, want)
	}
}
