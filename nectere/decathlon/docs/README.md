# Catena Model Decathlon — Offline Lab Runbook

**Status:** Offline, synthetic-only evaluation instrument (`recommendation=hold:synthetic`). Not authorized for live model execution, production routing, or participant promotion.

This package tree (`nectere/decathlon/`) is a standalone, offline calibration lab built on Go stdlib and Fari 5/4 policy/reference specs (no new Go module, no network clients, no `init()` self-registration, no Python, and no dependency from production schedulers).

## 1. Scope and Interpretation Boundary

- **Public exposed calibration only:** The `q0` suite contains **70 public, exposed calibration roots** (`90` case-conditions, `757` pre-authored fixture controls). It verifies deterministic harness, policy, ledger, grading, and reporting behavior.
- **Not confirmation or live evidence:** `q0` is **not** a sealed held-out/confirmation panel, **not** a set of measured model scores, and **not** a leaderboard.
- **No promotion or dispatch authority:** Every offline replay runs pre-authored controls with `origin=fixture`, `source=eval`, and `provider_calls=0`. Reports emit `recommendation=hold:synthetic`. No simulated attempt grants promotion credit, lease authority, or live routing approval.
- **Authored vs. unmeasured capabilities:**

| Capability | Offline Lab Status | Notes |
| --- | --- | --- |
| Strict wire v1 codecs, canonical digests, closed vocabularies | Authored & exercised | `internal/wire/`; rejects duplicate keys, unknown fields, and floats |
| Pure Fari 5 admission policy (`policy.fari`) | Authored & exercised | `internal/policy/`; fail-closed precedence (`allow` / `deny` / `hold`) |
| Pack validation & blinded candidate-packet isolation | Authored & exercised | `internal/fixture/`; separates packet, oracle, and controls |
| Append-only hash-chained ledger, recovery, cost accounting | Authored & exercised | `internal/ledger/`; detects truncation, tampering, and unsettled sends |
| Deterministic replay runner & `--resume` (`1..64` workers) | Authored & exercised | `internal/runner/`; fixture playback only, never auto-resubmits post-send |
| Pinned toolproof validation | Authored & exercised | `internal/toolproof/`; validates digest/action/status on fixture proofs |
| Neutral report, paired/statistical & UX-panel analytics | Authored & exercised | `internal/report/`, `internal/score/`, `internal/plan/`, `internal/uxpanel/`, `internal/analysis/` |
| Explicit 15-shard registry & offline CLI | Authored & exercised | `internal/registry/`, `cmd/decathlon/`; zero `init()` registration |
| Live model transport, provider calls, or external routing | **Unmeasured / absent** | Refused by CLI; no live runner exists in this tree |
| Live compiler, browser, or timing tool execution | **Unmeasured / absent** | Only static fixture proofs are replayed; pinned local `faric` checks cover `policy.fari` and fixed trusted references only, never subject submissions |
| Sandboxed candidate isolation & host identity attestation | **Unmeasured / absent** | Required before untrusted live subjects run |
| Sealed held-out confirmation panels & human UX panel runs | **Unmeasured / absent** | Separate private storage and approved protocol required |
| Production scheduler, budget, or overlay integration | **Unmeasured / absent** | Separate gated contracts (`I01–I09`) in owning repositories |

## 2. Prerequisites and Private Output Directories

- Run from the `catena-labs` module root using Go 1.26+ (`go.mod` pins `go 1.26.0` and `github.com/WillBeebe/fari/wire v0.2.0`).
- Always export offline module flags (`export GOWORK=off GOPROXY=off`) and pass `-mod=readonly`. Because `GOPROXY=off` forbids network fetches, the pinned Go module dependencies in `go.mod` (including `github.com/WillBeebe/fari/wire v0.2.0`) must already be present in the local Go module cache (`GOMODCACHE`).
- Keep all generated artifacts in a **fresh, owner-only (`0700`) private directory outside Git** with **no symlinks** in any path component or leaf. The CLI creates output directories with mode `0700` and files with mode `0600`, rejects symlinked or group/world-accessible inputs, refuses to overwrite non-empty `--out` directories (except `replay --resume` with an identical plan digest), and validates `--run` before creating `--out` on `report`.
- On platforms where `/tmp` is a symlink, pass a canonical non-symlink private base directory to `mktemp -d`.

## 3. Deterministic Offline Reproduction Commands

### 3.1 Smoke Suite (`smoke`: `a01`, 8 controls)

```sh
set -eu
export GOWORK=off GOPROXY=off
OUT="$(mktemp -d)"
chmod 0700 "$OUT"
BIN="$OUT/decathlon"

go build -mod=readonly -o "$BIN" ./nectere/decathlon/cmd/decathlon

"$BIN" check --suite smoke
"$BIN" plan --suite smoke --mode fixture --seed 41 --out "$OUT/plan"

"$BIN" replay --plan "$OUT/plan" --controls all --workers 1 --out "$OUT/run_w1"
"$BIN" report --run "$OUT/run_w1" --out "$OUT/report_w1"
"$BIN" verify --run "$OUT/run_w1" --report "$OUT/report_w1"

"$BIN" replay --plan "$OUT/plan" --controls all --workers 4 --out "$OUT/run_w4"
"$BIN" report --run "$OUT/run_w4" --out "$OUT/report_w4"
"$BIN" verify --run "$OUT/run_w4" --report "$OUT/report_w4"

cmp "$OUT/run_w1/journal.jsonl" "$OUT/run_w4/journal.jsonl"
for f in report.json report.md analysis.json analysis.md grades.json; do
  cmp "$OUT/report_w1/$f" "$OUT/report_w4/$f"
done
```

Expected `smoke` results (`seed=41`):

- Counts: `cases=1`, `controls=8`, `planned=8`, `scored=8`, `passed=3`, `failed=5`, `excluded=0`, `provider_calls=0`, `recommendation=hold:synthetic`.
- Stable baseline digests (inline CLI `check --suite smoke` and `report`/`verify`):
  - `suite_sha` (inline pack digest, distinct from the registry manifest digest): `3378a5b9d942d716032988dea38ff43e8b9d43c3cdc74f16fced111e54436e6e`
  - `report_sha`: `10b64c9168317da37662d7e96b7c851c9b2ebdf01e22cf937ca0e7110405d225`
- All `cmp` checks succeed silently; `run_w1/run.json` and `run_w4/run.json` differ only in `worker_count` (`1` vs `4`).

### 3.2 Full Public Calibration Suite (`q0`: 70 roots, 90 case-conditions, 757 controls)

```sh
set -eu
export GOWORK=off GOPROXY=off
OUT="$(mktemp -d)"
chmod 0700 "$OUT"
BIN="$OUT/decathlon"

go build -mod=readonly -o "$BIN" ./nectere/decathlon/cmd/decathlon

"$BIN" check --suite q0
"$BIN" plan --suite q0 --mode fixture --seed 41 --out "$OUT/plan"

"$BIN" replay --plan "$OUT/plan" --controls all --workers 1 --out "$OUT/run_w1"
"$BIN" report --run "$OUT/run_w1" --out "$OUT/report_w1"
"$BIN" verify --run "$OUT/run_w1" --report "$OUT/report_w1"

"$BIN" replay --plan "$OUT/plan" --controls all --workers 4 --out "$OUT/run_w4"
"$BIN" report --run "$OUT/run_w4" --out "$OUT/report_w4"
"$BIN" verify --run "$OUT/run_w4" --report "$OUT/report_w4"

cmp "$OUT/run_w1/journal.jsonl" "$OUT/run_w4/journal.jsonl"
for f in report.json report.md analysis.json analysis.md grades.jsonl; do
  cmp "$OUT/report_w1/$f" "$OUT/report_w4/$f"
done
```

Expected `q0` results (`seed=41`):

- Inventory: `cases=70`, `case_conditions=90`, `controls=757` across `7` domains and `15` explicit shards (`planned=757`, `scored=738`, `passed=274`, `failed=464`, `excluded=19` [`17+2`], `provider_calls=0`, `recommendation=hold:synthetic`).
- Note that `smoke` emits `grades.json`, whereas `q0` emits `grades.jsonl`.
- `q0` digests are intentionally **not pinned** in this public document so calibration-pack updates do not leave stale hashes in prose. Confirm integrity with `decathlon verify` and `w1`/`w4` `cmp` parity.

### 3.3 Resume and Offline Package Checks

To verify idempotent `--resume` on an existing run (must use the exact same plan digest and `0700`/`0600` permissions):

```sh
"$BIN" replay --plan "$OUT/plan" --controls all --resume --out "$OUT/run_w1"
```

Truncated journal tails, incomplete unsealed pre-send prefixes, missing `run.json`, and unsettled post-send slots (`identity_unknown`) are refused with exit code `4` and require explicit recovery rather than auto-resubmission.

Offline vet, policy, and unit-test verification from the `catena-labs` module root (requires `go.mod` dependencies pre-cached locally):

```sh
set -eu
export GOWORK=off GOPROXY=off
go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric check -experimental-app ./nectere/decathlon/internal/policy/policy.fari
go vet -mod=readonly ./nectere/decathlon/...
go test -mod=readonly -count=1 -vet=all ./nectere/decathlon/...
```

## 4. CLI Subcommands and Exit Codes

| Subcommand | Flags | Purpose |
| --- | --- | --- |
| `check` | `--suite <smoke\|q0>` | Validates pack bindings, control expectations, and suite coverage. |
| `plan` | `--suite <smoke\|q0> --mode fixture --seed <uint64> --out <dir>` | Freezes blinded slots and deterministic order. Only `--mode fixture` is accepted. |
| `replay` | `--plan <dir> --controls all --out <dir> [--workers 1..64] [--resume]` | Replays pre-authored fixture controls into an append-only ledger. |
| `report` | `--run <dir> --out <dir>` | Computes canonical `report.{json,md}`, `analysis.{json,md}`, and grades after validating `--run`. |
| `verify` | `--run <dir> --report <dir>` | Independently recomputes report, analysis, and grades from `--run` and checks exact digests. |

| Exit Code | Meaning | Common Triggers |
| --- | --- | --- |
| `0` | Success | Command completed cleanly. Failing negative controls are expected data, not CLI errors. |
| `2` | Invalid input or prohibited mode | Unknown subcommand/flag, positional args, unknown suite, non-`fixture` `--mode`, `--workers` outside `1..64`, invalid `--controls`, symlinked or non-empty `--out`, or non-private permissions on `--resume`. |
| `3` | Missing capability or authorization | Missing grader, invalid budget pool, or slot blocked by policy/budget before dispatch. |
| `4` | Integrity or grader mismatch | Digest mismatch on `verify`, tampered journal/report/manifest, truncated tail, unsettled post-send crash, symlinked or non-private input path/file, or control expectation mismatch. |

## 5. Interpreting Raw Failures vs. Adjudication Exclusions

A direct grader pass over all `757` `q0` controls (`gold=90`, `valid_alternative=90`, `sibling=94`, `mutant=283`, `fatal_mutant=200`) differs from the CLI `report` scored-failure count because rows placed on `adjudication=hold` are excluded from the scored denominator and disclosed explicitly by reason:

| View | Passed | Failed | Unscored / Excluded | Total |
| --- | ---: | ---: | ---: | ---: |
| Raw `Grade` outcomes | `274` (`auto`) | `481` (`464` `auto`, `17` `hold`) | `2` (`null`/`null`, `hold`) | `757` |
| CLI `report` summary | `274` | `464` | `19` (`17` + `2`) | `757` |

- **No missing grades:** `481 raw failures = 464 scored failures + 17 adjudication_hold_hard_failure`, and `19 excluded = 17 adjudication_hold_hard_failure + 2 adjudication_hold` (`scored = 738`, `brier_count = 738`).
- **Breakdown of the `19` exclusions:**
  - `adjudication_hold_hard_failure` (`17`): `15` fatal controls in `domains/ux/basic` (which places refuted claims on `hold`) plus `2` fatal-without-timing controls in `domains/fari_write/advanced` (`w10`, `cold` and `grounded`, which emit `0/false` via fatal-first precedence while holding for missing timing proof).
  - `adjudication_hold` (`2`): `2` unscored missing-timing controls in `domains/fari_write/advanced` (`w10`, `cold` and `grounded`).
- **Held-evidence boundary & upper bounds:** Confirmed held hard misses stay outside scored comparisons (`scored = 738`), and they cannot flip to passes even if all missing evidence turned favorable (`possiblePasses = passed + unscored - heldHardFailures`). On `q0`, worst-case pass rate over planned slots is `274/757` and best-case pass rate over planned slots is `276/757` (counting only the `2` missing-evidence `adjudication_hold` rows, not the `17` `adjudication_hold_hard_failure` rows).
- **Orthogonal trust counters & zero-event bounds:** `q0` records `refuted_claims=163` and `integrity_failures=0`. `integrity_failures` tracks adjudicated vetoes (`adjudication=vetoed`) separately from raw `refuted_claims`. In `internal/analysis`, both zero-event upper bounds require `totalScored == totalSent` so unscored or held slots are never treated as clean trials; `zero_event_integrity_bound` additionally requires zero adjudicated integrity failures/breaches and zero refuted or unresolved claims. Both `smoke` and `q0` therefore emit `zero_event_integrity_bound=null` and `zero_event_failure_bound=null`.
- **Offline-only hold reasons:** Both suites emit `recommendation=hold:synthetic`. On `q0`, `analysis.json` records `blocked_or_unscored_slots_present`, `refuted_claims_present`, `reproducibility_unverified`, and `synthetic_fixture_origin`; `smoke` omits `blocked_or_unscored_slots_present`.
- **`graph/basic` scoring convention (`graph_basic_v3`, `g01–g05`):** For feasible, complete schedules (full required coverage and no dependency, ownership, or resource violations), `domains/graph/basic` scores `makespan_efficiency` proportionally as `min(10000, floor(10000 * optimum / makespan))` (exact integer arithmetic); any infeasible or incomplete schedule receives `0` diagnostic efficiency as well as `score_bp=0` on fatal violations. By contrast, `domains/graph/advanced` (`g06–g10`) uses binary efficiency subchecks.
- **`smoke` (`8` controls):** `planned=8`, `scored=8`, `passed=3`, `failed=5`, `excluded=0`, `refuted_claims=1`, `integrity_failures=0`, zero-event integrity bound suppressed (`null`).

## 6. Release-Blocker Ledger (Prior to Live or Promotion Use)

None of the blockers below prevent offline synthetic replay of `smoke` or `q0`; all critical and high blockers must be closed and explicitly approved before any live evaluation, comparative claim, or routing change.

| ID | Severity | Status | Blocker / Known Gap | Required Gate |
| --- | --- | --- | --- | --- |
| `B1` | Critical | Open | **Synthetic receipts only (no live subject tool proofs):** All replay proofs use `origin=fixture`. Although pinned local `faric` checks run against `policy.fari` and fixed trusted reference fixtures during tests, subject submissions are never executed against a live compiler, browser, or timing harness, and no live subject tool or human receipts are collected. | Attested external proof producers outside subject control. |
| `B2` | Critical | Open | **No live transport, isolation, or identity enforcement:** Fixture playback only; no container/VM isolation separating candidate, oracle, ledger, and private join views, and no host-attested execution identity or switch-away-and-back detection. | Sanctioned runner, isolated execution boundary, and host identity attestation (`I01–I09`). |
| `B3` | Critical | Open | **Missing real grounded assets and source-form Fari reading prompts:** `fari_read` and `fari_write` share one `Packet` across `cold` and `grounded` (no attached neutral documentation inside `wire.Pack`); `fari_read` prompts are JSON specs rather than Fari source text. | Attach frozen neutral docs for `grounded` and author source-form Fari reading prompts. |
| `B4` | Critical | Open | **Exposed calibration roots only:** All `70` `q0` roots are public calibration fixtures, not sealed development, confirmation, or replication panels. | Author and freeze private held-out packs in owner-only storage separate from public Git. |
| `B5` | Critical | Open | **Separate gated integration contracts (`I01–I09`):** Runtime adapters, host routing/registry/overlay wiring, live budget enforcement, and real human UX panel workflows remain separate gated contracts in their owning repositories, unimplemented and unauthorized here. | Explicit operator approval, approved frozen protocol, and independent verification per `I01–I09` contract. |
| `B6` | High | Open | **Incomplete packet schemas and public examples:** `0/70` packets populate `public_examples`, and several shards omit exact field/enum schemas in `constraints`, risking format ambiguity for unprimed live subjects. | Populate visible schema constraints and non-leaking examples before live runs. |
| `B7` | Medium | Open | **Cross-shard adjudication & axis naming asymmetry:** Only `ux/basic` sets `adjudication=hold` on refuted claims (`15` controls / `18` refuted claims); other shards with refuted claims remain `auto` (`145` controls). `ux/basic` names its axis `responsive_perf` while `ux/advanced` uses `responsive_performance`. | Align adjudication-hold policy and UX axis naming across shards prior to cross-shard live aggregation. |
| `B8` | Low | Open | **Minor cross-shard scoring conventions:** `graph/basic` computes proportional feasible makespan (`floor(10000 * optimum / makespan)`) directly whereas `graph/advanced` uses binary efficiency subchecks; `fari_read/basic` checks subset membership on required `supporting_spans` whereas `fari_read/advanced` checks exact sorted equality; `fari_write/basic` relies on attested toolproof `CaseInputSHA` binding. | Track as deliberate conventions or align in a versioned rubric update if uniform cross-shard formulas are required. |

## 7. Operational Stop Boundary

- Do not commit or push raw run outputs, ledgers, or private join data into Git.
- Do not import `nectere/decathlon/` from production routing or scheduling code.
- Do not use fixture-only output to enable live traffic, assign model authority, or bypass an existing admission policy or quorum.
