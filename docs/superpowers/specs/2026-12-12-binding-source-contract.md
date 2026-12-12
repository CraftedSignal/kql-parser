# Authoritative bare-return source binding

## Problem and boundary

Reachable-function binding classifies a return in its declaration scope, but
`appendSelectedFunctionWrappers` independently reconstructs bare physical sources
from body text and rechecks formals. That second semantic authority caused the
recent scalar/alias leaks. Replace the classification flags passed to this
consumer with the resolved optional physical-source name.

The selected-declaration map remains keyed by authored declaration token. Key
presence selects a body for wrapper scanning even when its bare-source payload
is empty. Binding analysis owns the payload: only an unbound, tabular, single-name
function return contributes a physical name. Bound scalars, aliases and formals
never contribute their spelling; existing invocation-aware collection resolves
bound tabular results. Preserve that collector and lexical capture identities.

The wrapper owns authored spans, wrapper scanning and ordering. It consumes the
resolved name without guessing it from text or repeating formal lookup. Remove
the now-unused duplicate classification helpers. Keep public APIs and grammar.

## Finite coverage contract

| Interaction | Evidence / required outcome |
| --- | --- |
| Captured scalar and tabular alias | Existing 16 bare-return regressions; no binding-name source leaks |
| Own/captured table formal and caller shadow | Existing generated scope fixtures; invocation sources and lexical identity retained |
| Declaration order | Existing physical-before-later-scalar control; physical name retained |
| Compact/spaced/quoted return | Existing controls plus small authored cases; same decoded physical name |
| Function-local let before physical return | Probe the same boundary; local lets do not erase the final return's source |
| Non-bare scalar/tabular return | Existing tests remain unchanged; wrapper dependencies retained |

Microsoft specifies zero or more local lets followed by the function's return
expression, and permits scalar/tabular let bindings and escaped names:

- https://learn.microsoft.com/en-us/kusto/query/functions/user-defined-functions
- https://learn.microsoft.com/en-us/kusto/query/let-statement

No live catalog or server execution claim is made. Unknown physical-name controls
use the parser's existing authored-source inventory contract. Do not start an
adjacent grammar or resolver audit.

## Acceptance and cost

Use the existing eight-API scope assertion helper and independent expected
sources. Capture any newly exposed behavior failure before editing production.
Run focused tests, root Go suite once, and the existing pinned scope oracle if
already available. One review of the frozen change; no new generator or fuzz job.
Keep bulk logs outside the repository. No other parser work in this slice.
