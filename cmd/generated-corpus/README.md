# Offline KQL/Sigma predicate corpus generator

This nested Go module pins the released Sigma parser **v0.4.24**. It does not
use a sibling checkout. The KQL parser is the enclosing module.

Conversions are checked predicate translations, not complete query equivalence.
Boolean expression trees and operand types survive conversion. KQL equality
`==`/`=~`, membership case, `contains`/`contains_cs`, and prefix/suffix case are
kept distinct. Numeric and Boolean operands remain typed; quoted numbers and
Booleans stay strings. Literal wildcard characters and backslashes are escaped
for Sigma and never normalized away by the comparison oracle.

Sigma's authoritative wildcard tokens are lowered directly to Kusto's documented
regex syntax, with strict `\A`/`\z` boundaries and explicit dotall/case flags.
Legacy regex text is ignored when tokens exist. Authored PCRE is limited to a
conservative common subset validated by Go's regex parser: ordinary literals,
dot, repetition, groups, alternation, and ordinary character classes. PCRE end
`$` (whose final-newline behavior differs), shorthand/property escapes, extended
inline syntax, nested/set-operation classes, and lookaround are rejected rather
than forwarded with an equivalence claim. Sigma regex case, multiline, and dotall
flags are emitted explicitly for accepted patterns.

Dotted field names are conservatively excluded in both directions: current
flat field metadata cannot distinguish `Bag.foo` property access from the literal
column `["Bag.foo"]`. Quoting every dotted field would change its role. These
queries remain excluded until authored left-operand provenance is available.

Unsupported predicates produce failure records with a reason. These include term
operators (`has` is not substring `contains`), field references, typed constructor
operands, null/presence predicates, placeholders, binary operands, time extraction,
opaque expressions, threshold groups, and pipelines involving joins, aggregation,
variables, computed values, or nesting. Only `where` stages and terminal plain projection/sort/order stages are eligible;
all other rowset stages (including take, top, distinct, and mv-expand) are rejected.
Projection/sorting before a later filter is also rejected. Terminal projection
and sorting are deliberately ignored only for predicate comparison; the generator
does not claim identical complete tabular output.
Equivalence is scoped to typed, present, non-null scalar fields with compatible
source/target types. Null, missing, dynamic, and mixed-type field behavior is not
claimed equivalent. Microsoft documents ASCII-only support for case-insensitive
string equality/membership/substring operators; Sigma does not fix a Unicode
folding policy. Case-insensitive string equivalence therefore assumes ASCII field
values and operands. Tests use ASCII case controls and case-sensitive Unicode
cardinality; non-ASCII case-insensitive behavior is not certified. No live Azure/Kusto service is invoked:
regex truth tests independently exercise the documented shared subset with Go's
engine and a rune-based glob oracle, rather than claiming remote execution.

Primary references:

- [Microsoft string operators](https://learn.microsoft.com/en-us/kusto/query/datatypes-string-operators)
- [Microsoft regex syntax and flags](https://learn.microsoft.com/en-us/kusto/query/regex?view=microsoft-fabric)
- [Microsoft matches regex](https://learn.microsoft.com/en-us/kusto/query/matches-regex-operator)
- [Microsoft in~ ASCII folding restriction](https://learn.microsoft.com/en-us/kusto/query/in-operator)

Run from this directory:

```sh
GOWORK=off go test -race ./...
GOWORK=off go vet ./...
GOWORK=off golangci-lint run --config=../../.github/golangci.yml
GOWORK=off go run . -n 100 -seed 4242 -workers 4 -progress 0 \
  -corpus /tmp/kql-corpus.json -failures /tmp/kql-failures.jsonl
```

A nonnegative seed commits results in case-ID order, with bounded buffering,
independently of worker completion order. Fixed and unique corpus modes are
covered by byte-for-byte determinism tests. Negative seeds intentionally use
cryptographic randomness. Existing large generated fixtures are not rewritten.
