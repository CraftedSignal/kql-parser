// Command patch-kql-lexer restores virtual dispatch in the generated lexer
// constructor so BaseLexer.GetAllTokens uses KQLLexer.NextToken.
package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	const path = "kql_lexer.go"
	data, err := os.ReadFile(path)
	if err != nil {
		fail(err)
	}
	source := string(data)
	needle := "\tl.BaseLexer = antlr.NewBaseLexer(input)\n"
	replacement := needle + "\tl.Virt = l\n"
	if strings.Contains(source, replacement) {
		return
	}
	if strings.Count(source, needle) != 1 {
		fail(fmt.Errorf("expected one generated lexer constructor assignment in %s", path))
	}
	if err := os.WriteFile(path, []byte(strings.Replace(source, needle, replacement, 1)), 0o644); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
