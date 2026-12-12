# Automated parser conformance

The user resumed implementation after the structural review, retaining the full
six-parser maturity objective and asking for lower token costs. This round builds
reusable detectors; broader semantic completeness remains ongoing work.

## Approach

Extend the existing pinned Microsoft reference and Go semantic fixtures with a
bounded, deterministic scope-interaction matrix. Share fixture queries between
the reference checker and Go tests. Assert actual source inventories and hidden
dependency/dataflow completeness, including negative controls. Add a semantic
fuzz target that selects bounded generated cases and checks those contracts.

Separately, add scheduled/manual mutation fuzzing to all six parser repositories.
Each target gets a fresh bounded invocation, two workers at most, explicit
timeouts, and failure artifacts containing reproducible inputs. Preserve the
existing PR/release workflows. Include semantic targets wherever available.

## Constraints and acceptance

- Keep production behavior and public APIs unchanged unless a generated case
  proves a defect; report that defect before broadening implementation.
- Use pinned existing dependencies and actions. No paid services or live queries.
- Scope generation must be finite and deterministic, with distinct identities,
  both hidden-dependency outcomes, lexical variation and nested shadowing.
- Microsoft acceptance is syntax/binding evidence, not execution equivalence.
  Expected Go semantics require independent reasoning, not parser snapshots.
- Wire the existing nested-scope checker into the mandatory npm check chain.
- Show that detectors reject a deliberately incorrect expectation/output.
- Verify Go seed/deterministic suites, the pinned oracle, and bounded mutation.
- Retain useful fuzz inputs as artifacts; do not automatically commit failures.

## Alternatives

Individual query audits have already exposed recurring interaction families.
A wholesale compiler rewrite adds substantial cost before stronger detectors
exist. This bounded extension builds on the current reference infrastructure
and supplies evidence for the next architectural change.
