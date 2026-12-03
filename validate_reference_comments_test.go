package kql

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func assertReferenceCommentValidation(t *testing.T, query string, blockComment bool) {
	t.Helper()
	diagnostics := Validate(query)
	if blockComment {
		if len(diagnostics) == 0 || !strings.Contains(strings.Join(diagnostics, " "), "block comment") {
			t.Fatalf("block comment not diagnosed: %v", diagnostics)
		}
	} else if len(diagnostics) != 0 {
		t.Fatalf("validation: %v", diagnostics)
	}
}

type referenceSyntaxCase struct {
	Name, Query, Diagnostic string
	Valid                   *bool
	Batch                   bool
}

// Expected syntax validity is checked against the pinned Microsoft language
// service by tools/kusto-reference-oracle. It is not a schema or execution test.
func TestValidateMatchesReferenceSyntax(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_syntax.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		ReferencePackage string `json:"reference_package"`
		ReferenceVersion string `json:"reference_version"`
		Cases            []referenceSyntaxCase
		Matrices         []struct {
			Name     string
			Names    []string
			Patterns []struct {
				Name, Template, Diagnostic string
				Valid                      *bool
			}
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.ReferencePackage == "" || fixture.ReferenceVersion == "" || len(fixture.Cases) == 0 {
		t.Fatal("reference metadata or cases missing")
	}
	for _, matrix := range fixture.Matrices {
		if matrix.Name == "" || len(matrix.Names) == 0 || len(matrix.Patterns) == 0 {
			t.Fatal("invalid reference matrix")
		}
		for _, pattern := range matrix.Patterns {
			if pattern.Name == "" || pattern.Valid == nil || strings.Count(pattern.Template, "{name}") != 1 {
				t.Fatal("invalid reference pattern")
			}
			for _, name := range matrix.Names {
				if name == "" {
					t.Fatal("empty reference name")
				}
				fixture.Cases = append(fixture.Cases, referenceSyntaxCase{
					Name:       matrix.Name + "/" + pattern.Name + "/" + name,
					Query:      strings.Replace(pattern.Template, "{name}", name, 1),
					Diagnostic: pattern.Diagnostic, Valid: pattern.Valid,
				})
			}
		}
	}
	seen := make(map[string]bool)
	for _, tc := range fixture.Cases {
		if tc.Name == "" || tc.Query == "" || tc.Valid == nil || seen[tc.Name] {
			t.Fatalf("invalid or duplicate reference fixture: %+v", tc)
		}
		seen[tc.Name] = true
		t.Run(tc.Name, func(t *testing.T) {
			if tc.Batch {
				diagnostics := ValidateBatchContext(context.Background(), tc.Query)
				if *tc.Valid && len(diagnostics) != 0 {
					t.Fatalf("reference-valid batch rejected: %v", diagnostics)
				}
				if !*tc.Valid && len(diagnostics) == 0 {
					t.Fatal("reference-invalid batch accepted")
				}
				parsed := ParseBatch(tc.Query)
				if *tc.Valid && len(parsed.Errors) != 0 {
					t.Fatalf("reference-valid batch was rejected: %+v", parsed)
				}
				if !*tc.Valid && len(parsed.Errors) == 0 {
					t.Fatalf("reference-invalid batch was accepted: %+v", parsed)
				}
				return
			}
			for _, diagnostics := range [][]string{Validate(tc.Query), ValidateContext(context.Background(), tc.Query)} {
				if *tc.Valid && len(diagnostics) != 0 {
					t.Fatalf("reference-valid query rejected: %v", diagnostics)
				}
				if !*tc.Valid && len(diagnostics) == 0 {
					t.Fatal("reference-invalid query accepted")
				}
				if tc.Diagnostic != "" && !strings.Contains(strings.Join(diagnostics, " "), tc.Diagnostic) {
					t.Fatalf("expected diagnostic %q: %v", tc.Diagnostic, diagnostics)
				}
			}
		})
	}
}
