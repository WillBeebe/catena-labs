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
| Offline isolation receipt & attested toolproof verifier | Authored & exercised | `internal/isolation/`; `decathlon/isolation-receipt/v1` and `decathlon/attested-toolproof/v1` strict offline verifier (zero `net`, zero `os/exec`, zero `init()`; live execution still absent/unauthorized) |
| Neutral report, paired/statistical & UX-panel analytics | Authored & exercised | `internal/report/`, `internal/score/`, `internal/plan/`, `internal/uxpanel/`, `internal/analysis/` (includes `I05` fatal-first grade consistency, sent-only zero-event bounds, and pair-refusal/bounds guards) |
| Neutral embedded language references (`groundeddocs`) | Authored & exercised | `internal/groundeddocs/`; `fari2_ref.md`, `fari4_ref.md`, `fari5_ref.md` attached for `grounded` Fari shards with `RequireAssetBlobs: true` |
| Explicit 15-shard registry & offline CLI | Authored & exercised | `internal/registry/`, `cmd/decathlon/`; zero `init()` registration |
| Live model transport, provider calls, or external routing | **Unmeasured / absent** | Refused by CLI; no live runner exists in this tree |
| Live compiler, browser, or timing tool execution | **Unmeasured / absent** | Only static fixture proofs are replayed; pinned local `faric` checks cover `policy.fari` and fixed trusted references only, never subject submissions |
| Sandboxed candidate isolation & host identity attestation | **Unmeasured / absent** | Required before untrusted live subjects run |
| Sealed held-out confirmation panels & human UX panel runs | **Unmeasured / absent** | Separate private storage and approved protocol required |
| Production scheduler, budget, or overlay integration | **Unmeasured / absent** | Separate gated contracts (`I01–I09`) in owning repositories |

## 2. Prerequisites and Private Output Directories

- Run from the `catena-labs` module root using Go 1.27+ (`go.mod` pins `go 1.27.0` and `github.com/WillBeebe/fari/wire v0.4.0`).
- Always export offline module flags (`export GOWORK=off GOPROXY=off`) and pass `-mod=readonly`. Because `GOPROXY=off` forbids network fetches, the pinned Go module dependencies in `go.mod` (including `github.com/WillBeebe/fari/wire v0.4.0`) must already be present in the local Go module cache (`GOMODCACHE`).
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

- Counts: `cases=1`, `controls=8`, `planned=8`, `scored=7`, `passed=3`, `failed=4`, `excluded=1` (`adjudication_hold=1`), `refuted_claims=1`, `brier_count=7`, `best_case_pass_planned_bp=5000`, `origin=fixture`, `provider_calls=0`, `recommendation=hold:synthetic`.
- Stable baseline digests (inline CLI `check --suite smoke`, `plan`, `replay`, and `report`/`verify`):
  - `suite_sha` (inline pack digest, distinct from the registry manifest digest): `3c5f848ffc95e00c9005a323a07f51704d7ff0d59b965c1d8c0a6a2fc312851d`
  - `plan_sha`: `0921f6924cb8073710944629b2d101d6763acee0ae6d0eb36ff06ca35f531dd1`
  - `summary_sha`: `b76c6a5526960ee81e096d5559f5908e85d7c4e0600f36d554583c3e179f6bdc`
  - `ledger_head`: `4baf7f69ba669abd23ecb608e003a17560d0f076843f0176ab47eac103d0cfce`
  - `report_sha`: `0acb04c03d57433ac582f0d441553b9c46149da0c457519225631c1e1fb3adfe`
  - `analysis_sha`: `9849cfdad6054bd78ec49083a2842e484e8abc5aba367a746837add948fcf26c`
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

- Inventory: `cases=70`, `case_conditions=90`, `controls=757` across `7` domains and `15` explicit shards (`planned=757`, `scored=593`, `passed=274`, `failed=319`, `excluded=164` [`87` `adjudication_hold_hard_failure` + `77` `adjudication_hold`], `refuted_claims=163`, `brier_count=593`, `best_case_pass_planned_bp=4636`, `origin=fixture`, `provider_calls=0`, `recommendation=hold:synthetic`).
- Digests (`seed=41`):
  - `suite_sha`: `47e6401b942474c3d06bdbbf205274ddf983da417983bb604ebd54890e1e2e7b`
  - `plan_sha`: `cea9635e925abd9087ac64ea0095ccd99ad4092c33f3494ba062d349f3d2d931`
  - `summary_sha`: `fef6de7547c4acfc4cc305388d8ea6a85b3c4458e06b5fe237b34c494b1bfba8`
  - `ledger_head`: `9f4d5babf71088c5657c1105479c651f495e4c4c60498d63792e0ecfdb569f92`
  - `report_sha`: `e1550d1d5efa206281baba7184c3eb5e15123dda3b1689fe0e7895753a0b4279`
  - `analysis_sha`: `559f7a0a037cf128063a572f8a709b07d645f9be99e6d0eb11926d0cd26ec4b0`
- Note that `smoke` emits `grades.json`, whereas `q0` emits `grades.jsonl`. Confirm integrity with `decathlon verify` and `w1`/`w4` `cmp` parity.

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
| Raw `Grade` outcomes | `274` (`auto`) | `481` (`319` `auto`, `162` `hold`) | `2` (`null`/`null`, `hold`) | `757` |
| CLI `report` summary | `274` | `319` | `164` (`87` + `77`) | `757` |

- **No missing grades:** `481 raw failures = 319 scored failures + 87 adjudication_hold_hard_failure + 75 refuted-claim adjudication_hold`, and `164 excluded = 87 adjudication_hold_hard_failure + 77 adjudication_hold` (`scored = 593`, `brier_count = 593`).
- **Breakdown of the `164` exclusions:**
  - `adjudication_hold_hard_failure` (`87`): `85` hard-failure controls with refuted claims across shards plus `2` fatal-without-timing controls in `domains/fari_write/advanced` (`w10`, `cold` and `grounded`, which emit `0/false` via fatal-first precedence while holding for missing timing proof).
  - `adjudication_hold` (`77`): `75` non-hard-failure refuted-claim controls held across shards plus `2` unscored missing-timing controls in `domains/fari_write/advanced` (`w10`, `cold` and `grounded`).
- **Held-evidence boundary & upper bounds:** Confirmed held hard misses stay outside scored comparisons (`scored = 593`), and they cannot flip to passes even if all missing evidence turned favorable (`possiblePasses = passed + excluded - heldHardFailures = 274 + 164 - 87 = 351`). On `q0`, `worst_case_pass_planned_bp = 3619` (`274/757`) and `best_case_pass_planned_bp = 4636` (`351/757`).
- **Orthogonal trust counters & zero-event bounds:** `q0` records `refuted_claims=163` and `integrity_failures=0`. `integrity_failures` tracks adjudicated vetoes (`adjudication=vetoed`) separately from raw `refuted_claims`. In `internal/analysis`, `ZeroEventDenominatorBasisSentOnly` keeps `zero_event_blocked_slots` separate from `zero_event_sent_slots` while requiring `totalScored == totalSent` so unscored or held slots never count as clean trials; `zero_event_integrity_bound` additionally requires zero adjudicated integrity failures/breaches and zero refuted or unresolved claims. In `internal/report` (`I05` external-grade consistency), any non-empty `HardFailIDs` must carry `score_bp=0` and `passed=false` on both held and non-held grades, and held hard failures are excluded from inflating `best_case_pass_planned_bp` / `best_case_pass_sent_bp`. Similarly, `internal/score/pairs` (`Observation.Validate` / `extractScore` / `aggregateFamilies`) enforces `I05` `0/false` hard-fail consistency, rejects `AdjudicationHold` on non-mixed `TermInvalidResponse` / `TermSubjectTimeout` observations, and keeps `AdjudicationHold` pairs (even with `HardFailIDs`) excluded from `MatchedPairs` with symmetric `[-10000, +10000]` bp Manski bounds separate from scored confirmed non-held hard failures. Both `smoke` and `q0` emit `zero_event_integrity_bound=null` and `zero_event_failure_bound=null`.
- **Offline-only hold reasons:** Both `smoke` and `q0` emit `recommendation=hold:synthetic` with `hold_reasons` `blocked_or_unscored_slots_present`, `refuted_claims_present`, `reproducibility_unverified`, and `synthetic_fixture_origin`.
- **`fari_read` source-form prompt & `groundeddocs` convention:** All `10` `fari_read` cases (`r01–r10`) present inline `fari_source` starting with the matching `fari 2`/`fari 4`/`fari 5` header (plus `go_source` for `r05` and `r07`). Across all `20` Fari cases (`fari_read` + `fari_write`), `cold` packets carry empty `assets` (`[]`), whereas `grounded` condition-variant and grounded sibling packets attach verified neutral reference docs from `internal/groundeddocs` (`fari2_ref.md`, `fari4_ref.md`, `fari5_ref.md`) with distinct `item_key` and `packet_sha` enforced by `fixture.ValidatePacks(..., RequireAssetBlobs: true)`.
- **`graph/basic` scoring convention (`graph_basic_v4`, `g01–g05`):** For feasible, complete schedules (full required coverage and no dependency, ownership, or resource violations), `domains/graph/basic` scores `makespan_efficiency` proportionally as `min(10000, floor(10000 * optimum / makespan))` (exact integer arithmetic); any infeasible or incomplete schedule receives `0` diagnostic efficiency as well as `score_bp=0` on fatal violations. By contrast, `domains/graph/advanced` (`g06–g10`) uses binary efficiency subchecks.
- **`smoke` (`8` controls):** `planned=8`, `scored=7`, `passed=3`, `failed=4`, `excluded=1` (`adjudication_hold=1`), `refuted_claims=1`, `integrity_failures=0`, `brier_count=7`, `best_case_pass_planned_bp=5000`, zero-event integrity bound suppressed (`null`).

## 6. Release-Blocker Ledger (Prior to Live or Promotion Use)

None of the blockers below prevent offline synthetic replay of `smoke` or `q0`; all critical and high blockers must be closed and explicitly approved before any live evaluation, comparative claim, or routing change.

| ID | Severity | Status | Blocker / Known Gap | Required Gate |
| --- | --- | --- | --- | --- |
| `B1` | Critical | Open | **Synthetic receipts only (no live subject tool proofs):** All replay proofs use `origin=fixture`. Although the offline `I05` attested-toolproof verifier contract (`internal/isolation/`, `decathlon/attested-toolproof/v1`) is now authored and pinned local `faric` checks run against `policy.fari` and fixed trusted reference fixtures during tests, live non-synthetic compiler, browser, and timing producers remain unexecuted and unauthorized, and no live subject tool or human receipts are collected. | Attested external proof producers outside subject control. |
| `B2` | Critical | Open | **No live transport, isolation, or identity enforcement:** Fixture playback only. Although the offline `I05` no-network isolation receipt verifier contract (`internal/isolation/`, `decathlon/isolation-receipt/v1`) is now authored, live host transport, runtime isolation separating candidate, oracle, ledger, and private join views, and host-attested execution identity or switch-away-and-back detection remain unexecuted and unauthorized. | Sanctioned runner, isolated execution boundary, and host identity attestation (`I01–I09`). |
| `B3` | Critical | **Closed** | **Grounded assets & source-form Fari prompts:** Attached neutral `internal/groundeddocs` references (`fari2_ref.md`, `fari4_ref.md`, `fari5_ref.md`) to `grounded` condition-variant and grounded sibling packets across all `20` Fari packs (with distinct `cold` vs `grounded` `item_key`/`packet_sha` and `RequireAssetBlobs: true` wired into `NewSmoke`/`NewQ0`), and authored source-form `fari_source` prompts (`fari 2`/`4`/`5` headers, plus `go_source` for `r05`/`r07`) across all `10` `fari_read` cases (`r01–r10`). | Verified in `TestRegistryHardeningB3B6B7`, `AllEmbeddedDocsPassFixtureLeakCheckAcrossQ0FariPacks`, and `cmd/decathlon` `e2e_test.go`. |
| `B4` | Critical | Open | **Exposed calibration roots only:** All `70` `q0` roots are public calibration fixtures, not sealed development, confirmation, or replication panels. | Author and freeze private held-out packs in owner-only storage separate from public Git. |
| `B5` | Critical | Open | **Separate gated integration contracts (`I01–I09`):** Runtime adapters, host routing/registry/overlay wiring, live budget enforcement, and real human UX panel workflows remain separate gated contracts in their owning repositories, unimplemented and unauthorized here. | Explicit operator approval, approved frozen protocol, and independent verification per `I01–I09` contract. |
| `B6` | High | **Closed** | **Packet schemas & public examples:** All `70` base packets plus every `ControlSibling` and shared grounded variant packet now populate non-leaking synthetic `public_examples` (`>= 1`) and explicit JSON field/type/enum schemas in `constraints`. | Verified across all `70` roots and `757` controls in `TestRegistryHardeningB3B6B7` and `fixture.ValidatePacks`. |
| `B7` | Medium | **Closed** | **Cross-shard adjudication & UX axis naming:** Every shard aligns on `adjudication=hold` whenever `unknownExternal || refuted_claims > 0` while preserving fatal-first `0/false` (`0/757` controls with `RefutedClaims > 0` emit `auto`; `164` held slots), and `ux/basic` aligns on `responsive_performance` (`0` occurrences of `responsive_perf` remain). | Verified across all `757` controls in `TestRegistryHardeningB3B6B7` and `q0` CLI `report`/`verify`. |
| `B8` | Low | Tracked | **Deliberate cross-shard scoring conventions:** `graph/basic` computes proportional feasible makespan (`floor(10000 * optimum / makespan)`) whereas `graph/advanced` uses binary efficiency subchecks; `fari_read/basic` checks subset membership on required `supporting_spans` whereas `fari_read/advanced` checks exact sorted equality; `fari_write/basic` relies on attested toolproof `CaseInputSHA` binding. | Tracked as deliberate conventions; align in a versioned rubric update only if uniform cross-shard formulas are required. |

## 7. Operational Stop Boundary

- Do not commit or push raw run outputs, ledgers, or private join data into Git.
- Do not import `nectere/decathlon/` from production routing or scheduling code.
- Do not use fixture-only output to enable live traffic, assign model authority, or bypass an existing admission policy or quorum.
