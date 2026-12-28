# AGENTS.md — `catena-labs`

`catena-labs` (`github.com/WillBeebe/catena-labs`) holds standalone research labs, experiments, and large archived study datasets split out of core Catena leaf repositories.

## Language & Tooling Policy (Go + Fari Only — No New Python)

- **Zero new Python:** Never create new `.py` files or inline `python3` blocks in scripts, CI workflows, Makefiles, validation helpers, or tests.
- **Default to Go + Fari:** Write all new experiments, replay harnesses, and verification helpers in pure stdlib Go (plus Fari 4/5 `.fari` policies where supported).
- **Quarantined legacy research:** Pre-existing `.py` scripts under `nectere/shared-prediction/`, `nectere/agy-compact/`, and `nectere/cogito-continuum/` are archived read-only artifacts preserved for reproducibility. Do not extend them or use them as precedent.

## Held Research Gate: `live-cpu-llm-gate`

- Keep `cogitamus/resilience` Pkg 13 `live-cpu-llm-gate` on **`hold_gate`** (zero live calls) until a second, independent non-local-GGUF provider failure domain is wired and passes pre-flight probing.
- Preserve all recorded `SHA256SUMS`, `MANIFEST.json`, and canonical JSON evidence artifacts under `cogitamus/resilience/` intact.

## Public-Repo Hygiene & Size Limits

- This repository is **public**. Never commit secrets, API keys, private hostnames, internal model codenames, internal filesystem paths, or files from private repos (such as `origin-comlink`).
- Do not commit files exceeding GitHub's 100 MiB hard limit (keep new artifacts well under 50 MiB).

## Build & Verification

```sh
GOWORK=off go build -mod=readonly ./...
GOWORK=off go vet -mod=readonly ./...
GOWORK=off go test -mod=readonly -count=1 ./cogitamus/ada/... ./cogitamus/decision-pilot/... ./cogitamus/living/... ./nectere/cogito-continuum/... ./nectere/inline-inquiry/... ./nectere/resilience/...
```
