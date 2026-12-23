# KQL `make-series` `strcat` Group Lineage Implementation Plan

> **For agentic workers:** Implement the bounded spec in `docs/superpowers/specs/2026-12-23-kql-make-series-strcat-group-lineage.md` in one task. Write and run the failing regression before implementation, then run the focused and configured repository checks.

**Goal:** Preserve source ownership for one documented `make-series by` scalar call shape under `count()`: `Alias=strcat(Column, StringLiteral)`.

**Architecture:** Extend the existing make-series group-expression scanner and lexical builtin guard. Keep the output projection in the existing `makeSeriesOutputs` path; use the existing public/JSON dataflow fixtures for source, scope, ordered leaf, completeness, and negative controls. Preserve the call text and do not compute values.

**Tech Stack:** Go, ANTLR-generated KQL lexer, existing parser public APIs and typed JSON views.

**Spec:** `docs/superpowers/specs/2026-12-23-kql-make-series-strcat-group-lineage.md`

## Global Constraints

- Base revision: `4797798c8ab56b89942f6e0c4017d995f45d833d`.
- Keep existing positive equality with grouped AND/OR as the only truth-coverage domain.
- No evaluation, value/type/row claims, null/missing semantics, or backend equivalence.
- Do not weaken existing completeness or arithmetic/`bin()` controls.
- A shadowed `strcat` callee must not be admitted as the builtin.

## Review Focus

- Exact expression bytes and output alias survive across public and typed JSON views.
- The direct row leaf `G` belongs to the actual make-series input scope, not the output or a sibling scope.
- A lexically shadowed `strcat` does not yield complete projection authority.
- Existing arithmetic and `bin()` positive controls remain represented.
- The downstream grouped equality structure remains structurally owned without being evaluated.

### Task 1: Add one bounded scalar-call group shape

**Files:**

- Modify: `make_series_group.go` to recognize only the explicit raw builtin call shape from the spec and return its direct row-field leaves.
- Modify: `make_series_lineage.go` only if a narrow group-callee field/lexical guard is needed to reject a shadowed builtin.
- Create: `make_series_scalar_call_group_lineage_test.go` for the public and typed JSON expectation, row-leaf ownership, grouped positive equality, shadowed-call negative control, and existing arithmetic/`bin()` neighboring controls.

- [x] Write the independent public-query regression with exact `Bucket` expression, `Series` and `TS` bindings, input scope, `G` dependency, and AND-of-equality structure.
- [x] Run the targeted regression and capture its pre-fix failure.
- [x] Implement the minimal source-lineage extension and lexical shadow guard.
- [x] Run the focused new test and existing make-series lineage tests.
- [ ] Run the configured full KQL Go gate, capability verifier/finalization checks as appropriate, and freeze the diff for independent review.
