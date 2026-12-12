# Fuzzing

The independent `Scheduled fuzzing` workflow runs nightly at 03:17 UTC or
via **Actions → Scheduled fuzzing → Run workflow**. Each root target gets its own
60-second mutation run with two workers and a three-minute test timeout. Matrix
jobs run at most two at a time; each job has a ten-minute limit. Existing PR and
release checks are unchanged.

Targets: `FuzzKQLParser`, `FuzzKQLScalarScopeConformance`.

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
