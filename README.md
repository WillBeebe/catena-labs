# Catena Labs

Standalone research labs, historical experiments, and multi-megabyte replay datasets migrated out of the active [Catena](https://github.com/WillBeebe/catena) leaf repositories so core codebases stay small and focused.

## Held Research Gate: `live-cpu-llm-gate`

Per the Cogitamus Pkg 13 Ship Accord (`gate-prereg-freeze-v3`), keep `live-cpu-llm-gate` on **`hold_gate`** (zero live calls) until a **second, independent non-local-GGUF provider failure domain** is wired and reachable alongside the local Qwen3 endpoints (which share a single `local-gguf` failure domain). Do not fund the sealed `N=128` (`<=79,360` calls, Bonferroni `alpha=0.01`) confirmation run or claim live LLM resilience gains before that second failure domain passes pre-flight probing.

## Contents

### From [`WillBeebe/cogitamus`](https://github.com/WillBeebe/cogitamus)

| Directory | Description |
| --- | --- |
| `cogitamus/resilience/` | Resilient-intelligence lab, sweep results (`matrix21`, `screen113` summary, `baselines`, `manifest`, `topology`, `visual`, `transfer`), and Pkg 13 evidence catalog (`live-cpu-llm-gate` on `hold_gate`). |
| `cogitamus/ada/` | Ada voice/listen/plan/memory/runtime study suites and recorded results. |
| `cogitamus/living/` | Living-vocabulary eight-stream experiment and replay fixtures. |
| `cogitamus/decision-pilot/` | Source-selection and selector-routing study comparing Thompson sampling, Cogitamus Base/Adapt, GRU, and hosted Ada choices with offline replay datasets. |

### From [`WillBeebe/nectere`](https://github.com/WillBeebe/nectere)

| Directory | Description |
| --- | --- |
| `nectere/resilience/` | Resilient multi-agent recall bridge, continuity cluster, modeldir, and drills. |
| `nectere/shared-prediction/` | Shared-prediction replay experiment. |
| `nectere/inline-inquiry/` | Bounded inline inquiry replay (pure Go). |
| `nectere/agy-compact/` | Historical compaction trials (quarantined read-only Python). |
| `nectere/context-elasticity/` | Context-elasticity experiment notes. |
| `nectere/cogito-continuum/` | Cogito Continuum voice lab, clips/recordings, roundtable discussion & world/personal memory, lookahead, scale, and speakers suite. |

### Across the Catena repositories

| Directory | Description |
| --- | --- |
| `proving/miner/` | Finds fix commits whose own Go tests truly fail before the change and pass after it, with three runs per side. `macos.sb` sandboxes old test suites on a Mac. |
| `proving/ladder/` | Scores local models on those commits: write the failing test, then write the fix. Only test runs decide. |

## Build & Verification

Run with `GOWORK=off` and Go 1.27+:

```sh
GOWORK=off go build -mod=readonly ./...
GOWORK=off go vet -mod=readonly ./...
GOWORK=off go test -mod=readonly -count=1 ./cogitamus/ada/... ./cogitamus/decision-pilot/... ./cogitamus/living/... ./nectere/cogito-continuum/... ./nectere/inline-inquiry/... ./nectere/resilience/...
```

> [!NOTE]
> `cogitamus/resilience/catalog/results/evidence_catalog.json` is preserved verbatim from Pkg 13 (including `live-cpu-llm-gate: hold_gate` and all recorded `SHA256SUMS`). `TestCheckedInResultsParity` compares against live sibling `../cogitamus/go.mod` and `../nectere/go.mod` dependency pins, so run with `-skip '^TestCheckedInResultsParity$'` unless refreshing the catalog snapshot with `gencatalog` after sibling dependency bumps.

## Policy

- **Go + Fari only (no new Python):** Existing `.py` files moved here from `nectere/experiments` are quarantined historical research artifacts preserved read-only for reproducibility. Do not add new `.py` files or inline `python3` blocks.
- **Public repository hygiene:** Do not commit credentials, private hostnames, internal codenames, or local filesystem paths.
- **License:** Apache-2.0 (see [LICENSE](LICENSE)).
