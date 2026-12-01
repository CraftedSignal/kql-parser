package kql

import (
	"reflect"
	"strings"
	"testing"
)

func TestIndexedSourceBasesRetainOpaqueLineage(t *testing.T) {
	for _, source := range []string{`(DB)[abc]`, `((DB))[abc]`, `(DB | where Y==2)[abc]`, `database("db").T[abc]`, `cluster("c").database("db").T[abc]`, `database("db").T[abc][0]`, `(DB).Foo`, `((DB)[0]).Foo`, `(DB | where Y==2).Foo`, `(DB).f()`, `(DB).f().g`, `DB.f()[0]`, `DB[0].f()[1]`, `database("db").f()`, `database("db").T.f()`, `database("db").T.X`} {
		t.Run(source, func(t *testing.T) {
			for _, q := range []string{source + ` | where X==1`, `let Rows=` + source + `; let Alias=Rows; Alias | where X==1`, `U | join (` + source + ` | where X==1) on X`, `U | union (` + source + `)`} {
				if strings.HasPrefix(q, "let ") && strings.Contains(source, "|") {
					continue
				}
				if errors := Validate(q); len(errors) != 0 {
					t.Fatalf("valid source rejected: %s: %v", q, errors)
				}
				p, a := ExtractConditionsContext(t.Context(), q), AnalyzeQueryContext(t.Context(), q)
				want := []string(nil)
				if q[0] == 'U' {
					want = []string{"U"}
				}
				if strings.Contains(source, "|") {
					want = append(want, "DB")
				}
				if len(p.Errors) != 0 || len(a.Errors) != 0 || !reflect.DeepEqual(p.DataSources, want) || !reflect.DeepEqual(a.DataSources, want) || p.Dataflow == nil || p.Dataflow.Complete || a.Dataflow == nil || a.Dataflow.Complete {
					t.Fatalf("unsafe source %s: parse=%+v semantic=%+v", q, p, a)
				}
				if len(p.Joins) > 0 {
					if sub := p.Joins[0].Subsearch; sub == nil || sub.Dataflow == nil || sub.Dataflow.Complete {
						t.Fatalf("complete indexed join: %+v", p.Joins)
					}
				}
			}
			p := ExtractConditions(source + ` | where X==1`)
			if len(p.Dataflow.Scopes) == 0 || len(p.Conditions) == 0 || p.Conditions[len(p.Conditions)-1].FieldBinding == nil || p.Conditions[len(p.Conditions)-1].FieldBinding.Kind != "unknown" {
				t.Fatalf("indexed source has concrete lineage: %+v", p)
			}
			found := false
			for _, scope := range p.Dataflow.Scopes {
				if scope.Mode == "opaque" && scope.Source == source {
					found = true
				}
			}
			if !found {
				t.Fatalf("authored indexed source missing: %+v", p.Dataflow.Scopes)
			}
		})
	}
}

func TestIndexedSourceBasesRejectMalformedAccessors(t *testing.T) {
	for _, q := range []string{`(DB)[a,b] | where X==1`, `(DB)[] | where X==1`, `(DB)[a +] | where X==1`, `(DB +)[abc] | where X==1`, `database("db").T[a,b] | where X==1`, `database("db").T[] | where X==1`, `database("db").T[a and] | where X==1`} {
		p, a := ExtractConditions(q), AnalyzeQuery(q)
		if len(Validate(q)) == 0 || len(p.Errors) == 0 || len(a.Errors) == 0 {
			t.Fatalf("malformed source accepted: %s", q)
		}
	}
}

func TestUnindexedSourceBasesPreserveIdentity(t *testing.T) {
	for _, q := range []string{`(DB) | where X==1`, `((DB)) | where X==1`, `U | union (DB)`, `U | join (DB | where X==1) on X`} {
		p := ExtractConditions(q)
		want := []string{"DB"}
		if q[0] == 'U' {
			want = []string{"U", "DB"}
		}
		if len(p.Errors) != 0 || !reflect.DeepEqual(p.DataSources, want) {
			t.Fatalf("lost physical source %s: %+v", q, p)
		}
	}
}

func TestIndexedSourceGroupedAliasesRemainOpaque(t *testing.T) {
	for _, q := range []string{`let A=(T)[0]; let B=(A); B | where X==1`, `let A=((T)[0]); A | where X==1`, `let A=(T)[0]; let B=materialize((A)); B | where X==1`, `let A=((table("T"))[0]); A | where X==1`, `let A=(T).Foo; A | where X==1`, `let A=(T)[0]; let B=A.f(); B | where X==1`} {
		p := ExtractConditions(q)
		if len(p.Errors) != 0 || p.Dataflow == nil || p.Dataflow.Complete || len(p.Conditions) != 1 || p.Conditions[0].FieldBinding == nil || p.Conditions[0].FieldBinding.Kind != "unknown" {
			t.Fatalf("grouped alias lost uncertainty: %s: %+v", q, p)
		}
	}
}

func TestSourcePostfixBoundaries(t *testing.T) {
	for _, q := range []string{`U | union (T)[0]`, `U | union (T | where A==1)[0]`, `(T)?.Foo | where X==1`, `U | union T?.Foo`} {
		if len(Validate(q)) == 0 {
			t.Fatalf("invalid source postfix accepted: %s", q)
		}
		if p := ExtractConditions(q); len(p.Errors) == 0 {
			t.Fatalf("invalid source postfix extracted: %s", q)
		}
	}
}

func TestGroupedIndexedExplicitTableDependencies(t *testing.T) {
	for _, source := range []string{`(table("T"))[0]`, `((table("T")))[0]`, `((table("T"))[0])`, `database("db").table("T")`, `cluster("c").database("db").table("T").f()[0]`} {
		for _, q := range []string{source + ` | where X==1`, `let A=` + source + `; A | where X==1`, `U | join (` + source + ` | where X==1) on X`} {
			p := ExtractConditions(q)
			want := []string{"T"}
			if q[0] == 'U' {
				want = []string{"U", "T"}
			}
			if len(p.Errors) != 0 || !reflect.DeepEqual(p.DataSources, want) || p.Dataflow == nil || p.Dataflow.Complete {
				t.Fatalf("explicit table dependency lost %s: %+v", q, p)
			}
		}
	}
}

func TestUnindexedScopeChainsRemainConcrete(t *testing.T) {
	for _, source := range []string{`database("db").T`, `workspace("w").T`, `app("a").T`, `cluster("c").database("db").T`, `cluster("c").database("db").['T']`} {
		for _, q := range []string{source + ` | where X==1`, `let A=` + source + `; A | where X==1`} {
			p := ExtractConditions(q)
			if len(p.Errors) != 0 || !reflect.DeepEqual(p.DataSources, []string{"T"}) || p.Dataflow == nil || !p.Dataflow.Complete {
				t.Fatalf("scope qualifier treated as opaque call %s: %+v", q, p)
			}
		}
	}
}

func TestUnionMemberCallRetainsAuthoredOpaqueSource(t *testing.T) {
	for _, source := range []string{`database("db").f()`, `database("db").f("arg")`, `database("db").T.f()`, `database("db").table("T").f()`} {
		q := `U | union ` + source
		p, a := ExtractConditions(q), AnalyzeQuery(q)
		for _, result := range []struct {
			errors  []string
			sources []string
			flow    *QueryDataflow
		}{{p.Errors, p.DataSources, p.Dataflow}, {a.Errors, a.DataSources, a.Dataflow}} {
			want := []string{"U"}
			if strings.Contains(source, `table("T")`) {
				want = append(want, "T")
			}
			if len(result.errors) != 0 || !reflect.DeepEqual(result.sources, want) || result.flow == nil || result.flow.Complete {
				t.Fatalf("unsafe member-call union %s: %+v", q, result)
			}
			found := false
			for _, scope := range result.flow.Scopes {
				if scope.Source == source {
					found = true
					if scope.Mode != "opaque" {
						t.Fatalf("member-call lineage is concrete: %+v", scope)
					}
				}
			}
			if !found {
				t.Fatalf("authored member call missing for %s: %+v", q, result.flow.Scopes)
			}
		}
	}
}

func TestNestedIndexedUnionPreservesInnerSourceScopes(t *testing.T) {
	q := `U | union ((T | union V)[0]), W`
	p, a := ExtractConditions(q), AnalyzeQuery(q)
	for _, result := range []struct {
		errors []string
		flow   *QueryDataflow
	}{{p.Errors, p.Dataflow}, {a.Errors, a.Dataflow}} {
		if len(result.errors) != 0 || result.flow == nil {
			t.Fatalf("nested union unavailable: %+v", result)
		}
		inputs := map[string]string{}
		for _, scope := range result.flow.Scopes {
			if scope.Source != "" {
				inputs[scope.Source] = scope.Mode
			}
		}
		for _, name := range []string{"U", "T", "V", "W"} {
			if inputs[name] != "input" {
				t.Fatalf("inner source %s overwritten: %+v", name, result.flow.Scopes)
			}
		}
		if inputs[`(T | union V)[0]`] != "opaque" {
			t.Fatalf("indexed output missing: %+v", result.flow.Scopes)
		}
	}
}
