# KQL make-series hexadecimal step Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Preserve bounded lineage for positive unsigned hexadecimal numeric step atoms in both supported make-series forms.

**Architecture:** Extend the existing shared `makeSeriesOutputs` step-token gate and keep source retention, binding publication, and completeness ownership unchanged. Public API tests use independent expected output identities and explicit zero controls.

**Tech Stack:** Go, ANTLR-generated KQL lexer/parser, repository Go test suite.

**Spec:** `docs/superpowers/specs/2026-12-24-kql-make-series-hex-step.md`

## Global Constraints

- Admit only one unsigned, nonzero `HEX_NUMBER` token at the existing step position.
- Keep exact source; do not evaluate step values or infer types.
- Preserve main/alternate syntax distinction and all existing ownership proofs.
- Truth remains positive equality with grouped AND/OR only.

## Review Focus

- Lowercase and uppercase prefix/digit spellings: both must preserve exact authored source.
- Hexadecimal zero (`0x0`, `0X00`): must not produce authoritative lineage.
- Main and alternate forms: both use the same step gate, but preserve their own stage source.
- Downstream equality: must bind to the generated output with no physical-row source attribution.

---

### Task 1: Pin public source lineage behavior

**Files:**
- Modify: `make_series_lineage_test.go`

- [ ] Add independent public-view cases for main `step 0xA`, main `step 0Xf`, and alternate `in range(0, 100, 0xA)`, asserting exact source and ordered `Series`/`Axis` assignments.
- [ ] Add public-view negative controls for `step 0x0`, `step 0X00`, and computed `step decimal(10.0)`, asserting that no authoritative complete make-series lineage is published.
- [ ] Add downstream positive equality for a hexadecimal-step result, asserting generated `Series` binding ownership and empty physical `SourceField`.
- [ ] Run `GOWORK=off go test . -run '^TestMakeSeriesHexStepLineage' -count=1` and confirm failure specifically because `HEX_NUMBER` is not admitted.

### Task 2: Admit positive hexadecimal step atoms

**Files:**
- Modify: `make_series_lineage.go`

- [ ] Extend the existing step token gate for `KQLLexerHEX_NUMBER`; recognize a nonzero hex digit after the `0x`/`0X` prefix without evaluating numeric magnitude. Keep zero rejected and all other token types unchanged.
- [ ] Rerun `GOWORK=off go test . -run '^TestMakeSeriesHexStepLineage' -count=1` and verify all positive, zero, alternate, and downstream binding cases pass.

### Task 3: Verify the full parser boundary

**Files:**
- No additional source changes unless verification exposes a regression.

- [ ] Run `GOWORK=off go test -count=1 -timeout=15m ./...`.
- [ ] Run `python3 ../../parser-testkit/scripts/verify_contract.py --root .`.
- [ ] Run `git diff --check` and inspect the final diff for unrelated changes.
