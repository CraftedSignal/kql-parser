# Fuzzing

The independent `Scheduled fuzzing` workflow runs nightly at 03:17 UTC or
via **Actions → Scheduled fuzzing → Run workflow**. Each root target gets its own
60-second mutation run with two workers and a three-minute test timeout. Matrix
jobs run at most two at a time; each job has a ten-minute limit. Existing PR and
release checks are unchanged.

Targets: `FuzzKQLParser`, `FuzzKQLScalarScopeConformance`.

`FuzzKQLParser` runs both `ExtractConditions` and
`AnalyzeQueryWithDeclarations` on every arbitrary input. The latter also reaches
semantic conversion of independent declaration-local results and recursive join
children. Nil results and reserved `parser panic: ` diagnostics at either public
boundary fail; malformed syntax, cancellation and resource-limit diagnostics are
ordinary outcomes. Public context panic-injection controls exercise the shared
diagnostic detector for extraction and both semantic context variants. The
injection occurs during context setup, not inside semantic conversion.

Declaration-local unexpected panics propagate to the outer semantic boundary;
child diagnostics are otherwise retained in their owned semantic results. This
harness checks top-level reserved diagnostics, not every nested diagnostic or
panic swallowed by an internal best-effort helper. These are robustness checks,
not execution-equivalence or semantic-value oracles. The separate
`FuzzKQLScalarScopeConformance` target keeps its bounded authored expectations.

`TestJoinAliasRecoveryUnexpectedPanic` directly supplies a private alias decoder
context and records decoder entry before injecting unexpected values. It requires
exact panic identity to propagate, including ordinary errors or strings resembling
budget diagnostics. Only concrete `budgetAbort` values leave alias proof unknown.
Independent name and limit controls retain valid and malformed aliases, proof
work/text bounds, decoder work/input bounds, cancellation and expired deadlines.
Direct `ClassifyFieldProvenance` callers observe unexpected decoder panics without
a diagnostic return channel. During extraction, those panics can reach the existing
outer parser recovery. The private injected state is not reachable through ordinary
public input; these controls do not establish public semantic-conversion recovery
coverage or a public-input failure. Other helper and nested-diagnostic coverage
remains bounded.

Go 1.26.12 includes the fix for the fuzz coordinator race that could report a
false `context deadline exceeded` when `-fuzztime` expires
([Go issue #75804](https://github.com/golang/go/issues/75804)).

Use the workflow's Go 1.26.12 toolchain. List targets and reproduce a run locally:

```sh
export GOTOOLCHAIN=go1.26.12 GOWORK=off GOFLAGS=-mod=readonly
# Keep local build/module caches writable and isolated.
export GOCACHE="$(mktemp -d)" GOMODCACHE="$(mktemp -d)"
go test . -run='^$' -list='^Fuzz' -timeout=3m
target=FuzzKQLParser # choose one target listed above
go test . -run='^$' -fuzz="^${target}$" -fuzztime=60s -parallel=2 -timeout=3m
```

A crash fails CI; no bot commits or pushes inputs. Download that target's
`fuzz-<target>-<run>-<attempt>` artifact, retained for seven days, and extract it
to a temporary directory. It contains `testdata/fuzz/<target>/` failing/seed
inputs (when present) and `cache/<target>/` useful mutation inputs. From the
repository root, copy these into Go's seed corpus and replay without mutation:

```sh
artifact=/absolute/path/to/extracted-artifact
target=FuzzKQLParser # use the artifact's target
mkdir -p "testdata/fuzz/$target"
# Copy whichever directories exist in this artifact.
if [ -d "$artifact/testdata/fuzz/$target" ]; then
  cp -R "$artifact/testdata/fuzz/$target/." "testdata/fuzz/$target/"
fi
if [ -d "$artifact/cache/$target" ]; then
  cp -R "$artifact/cache/$target/." "testdata/fuzz/$target/"
fi
go test . -run="^${target}$" -count=1 -timeout=3m
# Replay only one minimized failure (hash is the input's filename):
go test . -run="^${target}/<hash>$" -count=1 -timeout=3m
```

Keep failing inputs for diagnosis; do not delete seeds to make the check pass.
The workflow restores and saves only the mutation corpus, scoped by repository,
OS, Go version and target. Unique run keys with a stable restore prefix retain
coverage between runs. Before saving, recent cache entries are capped at 4,096
files / 32 MiB per target; failing/checked-in inputs are never pruned. GitHub
expires caches after seven days without access and applies repository storage
limits. Artifacts retain the bounded cache independently, including on failure.

## Contract evidence and failure triage

The protected Go check first validates `.github/parser-contract.json` against
its source hashes and named tests using the immutable-pinned
[parser-testkit](https://github.com/CraftedSignal/parser-testkit). The manifest
separates semantic, structural, syntax and robustness evidence and records each
bounded claim's remaining limits. This anchor check does not execute queries;
the existing Go and reference suites remain responsible for their assertions.

Each fuzz artifact also contains the raw `fuzz.log` and `report.json`: target,
actual Go version, source revision, workflow URL, exit status, corpus counts and
verified native Go reproducer paths with replay commands. Counterexample
fingerprints depend on target and input bytes, so the same input groups across
runs. A failure without a verified reproducer stays an explicit unclassified
failure; a timeout alone is not evidence of a parser bug. Every failing mutation
still fails its job.

Download and extract reports before model-led investigation. From a checkout of
the pinned testkit, group multiple reports without running their content:

```sh
python3 scripts/fuzz_report.py summarize /path/to/first/report.json /path/to/second/report.json
```

Start one scoped fix from a unique reproducer or a documented contract gap.
Reuse existing evidence before adding a new corpus or oracle. Exhaust a finite
query domain deterministically when practical; reserve mutation for broader
input domains. Preserve original failures and exact toolchain details.
