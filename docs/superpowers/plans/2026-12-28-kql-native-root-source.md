# KQL Native Root Source Implementation Plan

**Goal:** Publish an additive `ParseResult.RootSource` only when the native root AST, authored source mapping, and complete root input scope prove one physical unqualified table identity.

**Architecture:** Reuse the parser's table-name AST, exact authored-context/origin mapping, selected query owner, and dataflow input scope. Keep `DataSources` out of the proof. Carry the value into semantic output by value with the existing parse budget. Frozen independent expectations live in `testdata/root_source_identity_expectations.json` and the workspace evidence directory.

**Tech Stack:** Go, generated ANTLR KQL parser, existing source-owner and dataflow APIs.

**Spec:** `/Users/niels/Source/craftedsignal/.Codex/coverage-to-100-20261228/native-kql-root-source-design.md`

## Global Constraints

- Start from `f4563f6c499e483a53ab9156cd3263379c76f083` in the isolated `codex/kql-native-root-source-20261228` worktree.
- Omit the fact for ambiguous, incomplete, generated, let-bound, union-root, subquery-root, qualified, call, or uncertain source forms.
- Do not infer identity from aggregate `DataSources` or add consumer decoding/scanning.
- Reserve parse, walk, source, output, and semantic-copy work through existing budgets.
- Do not modify scalar predicate files or the separate relative-time/finalize worktrees.
- Run `GOWORK=off go test ./...` once at the first complete compiling checkpoint and retain its artifact.

## Review Focus

- Normalization must not turn a generated constructor placeholder into a physical root: the fixture rejects datatable and print constructors.
- A literal or child source must not take ownership of the root: the fixture keeps `T` for a string-literal predicate and root/child join case.
- Let aliases and union expressions must not claim one physical root: the fixture expects no fact for either.
- The root scope reference must name the unique root `input` scope and remain independently cloned into semantic output.

### Task 1: Freeze and assert root source examples

**Files:**
- Create: `testdata/root_source_identity_expectations.json`
- Create: `root_source_identity_test.go`

- [ ] Copy the frozen workspace expectation fixture into `testdata` before implementation.
- [ ] Add one public-API fixture driver for extraction, context extraction, declaration extraction, semantic analysis, and JSON round trips. Assert exact name, pipeline, input scope ID, authored span, and omitted cases from the independent fixture.
- [ ] Add a semantic ownership check: mutating `ParseResult.RootSource` leaves `SemanticQuery.RootSource` unchanged.

### Task 2: Publish and clone the fact

**Files:**
- Modify: `extractor.go`
- Modify: `semantic.go`
- Create: `root_source.go`

- [ ] Add the public `RootSource` value and optional fields on parse and semantic results.
- [ ] Authenticate the root `TableName` through its selected query owner and exact authored source span; reject qualified/call/constructor/let/union-root forms.
- [ ] Resolve the unique input scope from the root pipeline's dataflow entry, require complete dataflow, and reserve fact output/metadata before publication.
- [ ] Clone the fact independently into semantic results with existing budget accounting.

### Task 3: Document the bounded contract and run the first full check

**Files:**
- Modify: `README.md`
- Modify: `.github/parser-contract.json`

- [ ] Document that `RootSource` is authenticated root identity only and proves no table existence, schema, logsource, or execution behavior.
- [ ] Add the new test fixture and evidence anchor to the parser contract without widening unrelated capability claims.
- [ ] Run `GOWORK=off go test ./...` once at the complete compiling checkpoint and retain the command output artifact.
- [ ] Freeze the candidate for independent review; do not run reference, corpus, or mutation sweeps.
