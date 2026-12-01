package kql

import (
	"strings"
	"testing"
)

func TestValidateManyQuotedKeywordMembers(t *testing.T) {
	// Quoted members are rewritten before parsing; recovering their original
	// spelling must not turn a large, otherwise valid query into quadratic work.
	terms := make([]string, 300)
	for i := range terms {
		terms[i] = `X['where']==1`
	}
	query := `T | where ` + strings.Join(terms, ` and `)
	if errors := Validate(query); len(errors) != 0 {
		t.Fatalf("valid query rejected: %v", errors)
	}
}
