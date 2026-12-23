# KQL make-series hexadecimal step lineage

## Problem

The bounded `make-series` lineage planner accepts source-only positive `INT_NUMBER`, `LONG_NUMBER`, and `REAL_NUMBER` step atoms, but rejects `HEX_NUMBER`. Microsoft documents a hexadecimal long literal such as `0xf` as equivalent to positive integer `15`; the `make-series` operator defines `step` as a scalar bin size. The source contract already proves field ownership without evaluating values, so excluding this direct numeric token is inconsistent with the documented scalar input shape.

Sources: [Microsoft make-series operator](https://learn.microsoft.com/en-us/kusto/query/make-series-operator?view=azure-data-explorer) (`step` is a scalar bin size); [Microsoft long data type](https://learn.microsoft.com/en-us/kusto/query/scalar-data-types/long?view=microsoft-fabric) (`0xf` is equivalent to 15).

## Behavior

Admit exactly one unsigned, nonzero `HEX_NUMBER` token at the existing `step` position in the main and alternate `in range(start, stop, step)` forms. Preserve exact authored source. Keep all existing output ownership and positive-equality grouped-AND/OR behavior.

Reject hexadecimal zero spellings (`0x0`, `0X00`) from authoritative lineage. Do not admit unary signs, computed expressions such as `decimal(10.0)`, additional step tokens, or other excluded syntax.

## Expected projections

For `T | make-series Series=sum(V) on Axis step 0xA`, public extraction and semantic views retain the authored make-series stage with ordered assignment outputs `Series = sum(V)` and `Axis = Axis`, both owned by the make-series stage and its actual upstream input scope. The step adds no row input, field binding, predicate, inferred type, or evaluated value. A downstream `where Series == 1` binds to the generated `Series` output and remains a positive equality predicate.

For `T | make-series Series=sum(V) on Axis in range(0, 100, 0xA)`, retain the same ordered outputs and exact alternate source. This does not claim main/alternate range equivalence or backend execution.

## Limits

The change proves bounded source shape and lineage only. Numeric range, overflow, coercion, compatible runtime values, bins, arrays, row values, null/missing behavior, and backend execution remain unproved. LEQL's separate boundary remains present scalar strings, positive equality, grouped AND/OR only.
