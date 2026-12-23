# KQL `make-series` `replace_string` Group Lineage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Preserve bounded source ownership for `Alias=replace_string(Column, StringLiteral, StringLiteral)` in `make-series by`.

**Architecture:** Extend the existing make-series group-expression scanner and lexical builtin guard. Reuse the current public and typed JSON lineage views, preserving authored text and direct input-scope dependency without evaluating the call.

**Tech Stack:** Go, KQL ANTLR lexer, public parser APIs, typed JSON lineage views.

**Spec:** `docs/superpowers/specs/2026-12-23-kql-make-series-replace-string-group-lineage.md`

## Global Constraints

- Exact lowercase raw call with exactly three arguments: identifier, string literal, string literal.
- Preserve metric families already admitted for `tolower`/`toupper`; do not expand metric support.
- Keep lexical shadow rejection and incomplete outcomes for all excluded shapes.
- Truth projection remains positive equality with grouped AND/OR only.
- No value, type, row, null/missing, or backend claims.

## Review Focus

- Exact authored call and alias survive all public views.
- Only `G` is recorded as a direct group dependency in the actual input scope.
- Malformed arity, nested/computed first arguments, and nonliteral lookup/rewrite remain incomplete.
- A shadowed `replace_string` callee remains incomplete.
- A supported non-count metric retains the same group lineage behavior.

### Task 1: Add one bounded scalar-call group shape

**Files:** `make_series_group.go`, `make_series_lineage.go`, `make_series_scalar_call_group_lineage_test.go`.

- [ ] Add independent public and typed-JSON positive cases for `replace_string(G, "_", "x")`, exact bindings, actual input scope, `G` dependency, and grouped positive equality predicates.
- [ ] Add a supported non-count metric case and fail-closed controls for malformed arity, nested/computed arguments, nonliteral replacement arguments, and lexical shadowing.
- [ ] Run the targeted tests and confirm they fail because this call form is not admitted.
- [ ] Extend the exact-call owner and builtin-shadow guard only for this signature.
- [ ] Run focused lineage tests, configured full KQL Go gate, capability/evidence checks, and lint before freezing for independent review.
- [ ] Commit and push the reviewed branch; merge only after review and required CI pass.
