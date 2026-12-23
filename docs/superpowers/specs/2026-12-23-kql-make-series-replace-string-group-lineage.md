# KQL `make-series` `replace_string` group lineage

## Intent and authority

Microsoft documents `make-series by` as accepting `[Column =] GroupExpression`, including arbitrary grouping expressions. Microsoft documents `replace_string(text, lookup, rewrite)` with three string arguments. The current bounded source-lineage owner admits arithmetic, `bin`, `strcat`, `tolower`, and `toupper`, but rejects this exact documented scalar form.

## Design

Admit one explicit source-lineage shape: the exact lowercase, unshadowed builtin `replace_string` called with one direct identifier followed by two string literal tokens, under an explicit `make-series by` alias. Preserve the authored call as the output binding and record only the direct identifier as a dependency in the actual input scope. Allow it with every metric form already admitted by the lineage planner; this is a source-shape rule and performs no string replacement.

For `T | make-series Series=count() on TS step 1h by Bucket=replace_string(G, "_", "x") | where Series == 1 and Bucket == "x"`, the independent expected projection is ordered `Bucket=replace_string(G, "_", "x")`, `Series=count()`, `TS=TS`; its group input is the actual upstream scope and its only direct row-field leaf is `G`; the downstream filter binds `Series` and `Bucket` to the output scope as two positive equality leaves under AND.

## Approaches

- Keep the form opaque: conservative, but leaves a documented scalar group form unsupported.
- Admit this exact three-argument signature: adds useful bounded lineage while preserving fail-closed behavior around all other forms. This is the chosen approach.
- Generalize dependency extraction to arbitrary calls: broader, but cannot establish argument roles or semantics from the available source contract.

## Constraints and exclusions

Only exact lowercase unshadowed `replace_string(Column, StringLiteral, StringLiteral)` under an explicit alias is included. Zero, two, four, nested, computed, or non-literal replacement arguments remain opaque. Keep authored expression text and actual input ownership. Do not evaluate values, infer types, rows, null/missing behavior, or backend equivalence. Truth projection remains positive equality with grouped AND/OR only; no negation or inequality support is added.
