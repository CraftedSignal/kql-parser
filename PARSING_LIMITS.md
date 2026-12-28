# Parsing limits

`ExtractConditions` and `AnalyzeQuery` retain their signatures. Their context
variants, `ExtractConditionsContext(ctx, query)` and
`AnalyzeQueryContext(ctx, query)`, accept caller cancellation.
`ValidateContext(ctx, query)` also applies these limits.

Each call uses one private budget, shared with recursive subqueries and semantic
conversion. The default accepted-input limits are 128 KiB for both raw and
normalized query text, 16 nested syntax delimiters, and 4,096 tokens. Real lexer
tokens distinguish syntax delimiters from delimiters inside literals and
comments. The complete bounded token list is checked before parsing begins.
Cooperative work is limited to 1,000,000 checks, and guarded condition/semantic
output growth is limited to 4,096 charged items. Each condition, alternative,
operand node, identity key and provenance marker is one item. Their text, such
as operand sources and values, shares a separate allowance with the provenance
metadata: 4,096 entries and 1 MiB of text per call. A let-bound list's source
is charged once per use. Intermediate semantic clones also consume both
allowances. An authenticated root-source fact and its independently owned
semantic copy each consume an output item. Unevaluated scalar leaves and their
clones consume it too; typed operand recognition, scalar expression scans, let
shadowing checks, and generated subquery-marker provenance use the same work budget.
Syntax diagnostics are capped at 32 per listener, with each message truncated to 1,024 bytes.

Nested arrays and objects inside a `dynamic(...)` literal remain part of one
lexer token. Their characters are still covered by the input, work and
cancellation limits; strict literal validation separately caps their structural
nesting at 128 levels.

Kusto's semantic limits for `has_all` (256 distinct inputs) and `has_any`
(10,000) are checked separately from these resource allowances. If the literal
inputs cannot be proven to fit, extraction retains the complete authored scalar
predicate instead of expanding or truncating its conditions. Exact decoded
string duplicates can prove a list fits even when its total length exceeds the
cap; case folding, lossy decoding, and non-string coercion do not establish
that proof. The scan shares the request's work and cancellation budget.

Parsing runs synchronously: a returned cancellation or limit error leaves no
parsing worker running in the background. Cancellation and limit failures return
an error without partial conditions or semantic results and do not enter the
normal syntax-recovery fallback.

`MaxParseTime` retains its existing default of five seconds and caps cooperative
checks alongside the caller's deadline. It is not a hard wall-clock, CPU, or heap
limit: ANTLR prediction and other work can continue between checks. Deployments
that require hard isolation still need an external process boundary and resource
limits. Unexpected programming panics retain the public failure-only contract: they
return an error (or nil for the legacy classifier), without partial parse results
or a portable fallback retry.
