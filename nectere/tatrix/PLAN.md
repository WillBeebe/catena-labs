# Nectere Tatrix · Experiment Atlas Plan (v2)

- **Interactive viewer:** [`atlas.html`](atlas.html) (self-contained, offline, zero external dependencies; open directly in any browser)
- **Catalog & generator:** [`catalog.txt`](catalog.txt), [`main.go`](main.go), [`README.md`](README.md)

**Start with one question:** for eligible standard tasks, is it cheaper to catch defects before review, to change the verifier mix, or to do both? These two studies already have scheduled allocations. Verify live registry state and existing evidence first — changing traffic is not part of the pilot.

**Status:** Draft research catalog only. The catalog, generator, read-only pilot evaluator (in `ada`), and interactive viewer are implemented locally, and all 64 emitted manifests pass `ada -mode=tatrix plan`. Nothing is activated or queued in Nectere. The atlas is a menu of research options, not 3,140 queued jobs.

## 1 · The shape of the sky

| Element | Calculation | Count |
|---|---|---:|
| Research ideas | 16 areas × 8 distinct proposals | 128 |
| Conditions | Reference, pressure, and distribution shift per idea | 384 |
| Within-study comparisons | Primary, independent hedge, smaller variant, compatible combination per condition | 1,536 |
| Cross-study comparisons | Dual + precheck; rework + evidence critic | 2 |
| Independent confirmations | One for each comparison | 1,538 |
| Protocol freezes | One per two-study campaign | 64 |
| **Total** | **64 + 1,538 + 1,538** | **3,140 nodes, 3,462 edges** |

This is a **108.3×** expansion over the initial 29-node proposal. It is a forest of DAGs, not one oversized graph. Ada Tatrix caps each graph at 256 nodes (`ada/tatrix/graph.go`), with 64 open nodes by default (`ada/tatrix/policy.go`). Each campaign holds 49 or 51 nodes with no cross-file dependency; the two planned cross-study joins are colocated with their parents. Maximal topology is not a spending target.

[`catalog.txt`](catalog.txt) defines the treatments and guardrails, and [`main.go`](main.go) builds a reproducible ZIP archive of all 64 campaign manifests. All manifests deny execution and data access. Their one-millicent values satisfy schema validation only; they are neither cost estimates nor authorization.

## 2 · What to explore, in order

Priorities below are a proposed ordering, not runtime settings. Begin each area with the cheapest discriminating test. Promote a mechanism only for the population in which it works.

| Wave | Constellation | First discriminating test | Reason to leave it out |
|---|---|---|---|
| A | Verification | Dual checkpoints vs early Flash screening, then a 2×2 comparison | Savings vanish after counting precheck work or independent review weakens |
| A | Evidence | Rework advice plus critic vs the better standalone adviser | Better forecasts do not reduce actual repairs |
| A | Telemetry | Restore assignment-stage attribution on delayed completions | A replay moves a late task into a newer arm or counts it twice |
| A | Continuity | Interrupt a settled task between receipt and journal recovery | Any duplicate effect or lost obligation |
| B | Deliberation | Spend an extra challenge only on an uncertain or unclaimable turn | Fewer wakes but more masked blockers |
| B | Memoria | Specialist cold starts vs recent local history under sudden shift | A prior persists after local evidence should take over |
| B | Context | Factor taper, working-set management, and admission, with hidden late constraints | Savings cost a pin, a tool group, or a required fact |
| B | Model routing | Compare the cost of switching models with the destroyed prefix cache | Nominally cheaper calls increase total accepted-root cost |
| C | DAG design | Flat, fractal, and reducer alternatives vs T4; test DAG surgery separately | Tail latency, graph churn, or failed reflex gates |
| C | Scheduling | Use slack to prioritize critical work; hedge only safe stragglers | A faster median hides starvation or duplicate work |
| C | Mesh | Compare locality-aware placement with first compatible slot | Transfers eat the queue-time advantage |
| C | Coordination | Ask a challenger only where solo recall is uncertain | Responsive solo matches it at lower cost |
| D | Tool use | Compare targeted build selection with the mandatory gate inventory | A required check is omitted |
| D | Planning | Replan the affected dependency cut instead of the full graph | An acceptance criterion loses its owner |
| D | Resource use | Keep prefixes by expected reuse instead of recency | Memory growth or eviction churn outweighs savings |
| D | Frontier | Compare information gained per unit cost with round robin, including exploration debt | Easy-to-measure families crowd out harder questions |

Keep the [`live-cpu-llm-gate`](../../README.md) closed. Frontier probes stay local, offline, and advisory. Respect the `t09_topology` kill criteria (`nectere/benchmarks/t09_topology/README.md`) and [`context-elasticity` promotion rules](../context-elasticity/README.md); a generic success score cannot override them.

## 3 · A branch is a falsifiable question

```mermaid
flowchart TD
 F["Freeze eligibility, reference, costs and thresholds"] -->|interface only| P["Primary"]
 F -->|interface only| H["Independent hedge"]
 P -->|tier 1| PH["Sealed holdout A"]
 H -->|tier 1| HH["Sealed holdout B"]
 PH -->|tier 2| T["Trim the primary"]
 PH -->|tier 2| J["Compatible pair vs best single"]
 HH -->|tier 2| J
 T -->|tier 1| TH["Fresh trim holdout"]
 J -->|tier 1| JH["Fresh pair holdout"]
```

- **Hedge independently.** Cheap deterministic completeness checks can challenge Flash screening. They are not downstream of Flash. A loss closes only the edges requiring that winner.
- **Trim the mechanism.** Ask whether screening only missing-evidence reports retains the benefit. Compare directly against the confirmed primary, not just the old control. A smaller result with worse quality is not a win.
- **Combine selectively.** Test complementary mechanisms on fresh evidence. For mutually exclusive alternatives, mark the proposed join ineligible unless a separately specified routing policy makes it meaningful. Never force all 384 potential joins to run.
- **Branch on evidence, not every fluctuation.** A win on routine work and a loss under load suggests an eligibility rule. Propose a new restricted policy, a counterexample cohort, and an independent confirmation. Do not relabel the old winner or use the losing holdout to validate its replacement.
- **Retire, pause, or reverse.** Harm ends the treatment and preserves its history. A gap or missing assignment blocks; inadequate power holds. A failed joint test does not invalidate either single. A revoked input invalidates only descendants that consumed that input. Do not turn a research loss into an automatic rollback of existing production behavior.

**How the atlas grows next:** Tatrix should listen for settled evidence, not spin a cron job. On each affected branch, propose at most one reduced variant, one different mechanism, and one discriminating stress test. Check canonical treatment identity, prior retirements, overlap, eligibility, and remaining budget before adding a node. Existing shards leave 13–15 open-node slots; start a successor shard when depth or capacity would overflow, using a pinned predecessor receipt rather than a bare string reference. Cross-shard admission, automated descendants, and the global budget broker are design work, not implemented by generating these files.

**Proposed operating limit after approval:** two active shards, four offline trials total, one paid cohort at a time only if separately authorized. Reserve half the approved budget for independent confirmation and rollback, 30% for mature candidates, 15% for underexplored branches, and 5% for new ideas. Until actual prices and quotas are approved, the paid budget is zero. Rank within each pool by expected reduction in decision error per unit of cost, with a minimum exploration share, and backtest that scheduler against round robin before trusting it.

## 4 · Pilot: use the evidence we already have

1. **Inventory and freeze.** Read back live registry state and compare with the Fari schedule (`nectere/internal/decisions/experiment_schedule.fari`). Scheduled allocations are not observations. Pin source revision, evaluator binary and policy, runtime epoch, flags, slice, stage timestamp, decision time, eligibility, approval for data use, and both raw status exports outside the public repos.
2. **Check attribution.** Product jobs only. Deduplicate by assignment and terminal generation, reconcile incomplete and late jobs to their original stage, and retain failures and unfinished units in the denominator. Separate cohorts, development roots, holdout roots, and any previous tuning. Reject open gaps, missing WTU, sample-ratio mismatch, mixed epochs, and unknown rights. A feed completion is not an experiment verdict.
3. **Run the two offline previews.** Use `ada -mode=tatrix assess-nectere` (`ada/cmd/ada/tatrix.go`) once per approved raw status response with its independent inventory digest. The Go trial adapter (`ada/adapters/tatrix/pilot.go`) and Fari policy (`ada/adapters/tatrix/internal/pilot/pilot.fari`) require Nectere's own positive ramp or bake recommendation, both arm floors, complete stage/WTU coverage, lower WTU, and a two-study screen at `min(configured alpha, 0.05) / 2`. Output is at most a tier-1 nomination. No new traffic, feed polling, or state writes occur in the preview.
4. **Verify the holdout independently.** The raw status API aggregates historical trials. Count parity alone cannot prove root independence or balanced joint exposures. Require a separately audited split before tier 2. Verify all four cells (neither, dual only, Flash only, both) on common eligibility, not the product of headline percentages. If no valid untouched cohort remains, hold.
5. **Freeze numerical gates before looking.** Suggested confirmation criteria (not active policy): at least 5% lower WTU per accepted eligible root after charging prechecks, first-pass and eventual acceptance each no worse than −1 percentage point, end-to-end p95 no worse than +5%, no increase in critical misses, and zero independence violations. Require corrected confidence bounds clearing every threshold, not just point estimates.
6. **Keep lifecycle decisions separate.** Require distinct evidence for registration, traffic ramp, bake/graduation, code fold, and flag cleanup. Verify a reversible path before each live step. Attribute realized value to distinct exposed roots; do not add a hedge, its parent, and their interaction as three savings streams.

## 5 · Tatrix as sole autonomous controller & living atlas overlay

When authorized and initialized via `ada -mode=tatrix nectere-init`, **Ada Tatrix** (`ada/tatrix` + `ada/adapters/tatrix`) serves as the sole autonomous experiment controller for Nectere campaigns (`managed_by="tatrix"`), while preserving `ada07` untouched as a standalone offline reference and preserving Nectere's instant hard-guardrail emergency rollback path:

- **Single-controller cutover (`nectere/internal/decisions`, `nectere/internal/swarm/experiments.go`):** For `managed_by="tatrix"` experiments, Nectere skips legacy Cogitamus promotion holds, inline auto-evaluation, scheduled-wake `ApplyEval`, and schedule auto-sync so only Tatrix schedules ramps and graduations, while instant hard-guardrail emergency rollback remains armed.
- **24h cadence & soak gate:** Live Nectere rollouts use `10 -> 25 -> 50 -> 100%` ramp steps with a 24h (`86400s`) cooldown, 24h bake, and 24h (`86400s`) soak gate (`DefaultNectereCooldownSec`, `DefaultNectereBakeHours`, `DefaultNectereMinSoakSec`). Soft guardrails (such as cost, Gen1, or p95) wait out the full 24h soak; hard guardrail breaches trigger immediate emergency rollback; non-holdout studies without positive lift after 7 days expire cleanly (`bounded_no_win_expiry`).
- **Source-kind isolation:** Both Nectere and Tatrix accept `"product"` (the preserved default) and `"coding"` cohorts while strictly excluding `"tatrix_self"`, `"eval"`, and `"doc"` traffic.
- **Cross-shard portfolio & bounded evolution:** `PortfolioState` (`ada/tatrix/portfolio.go`) seeds wave-ordered shards (`A -> D`) under bounded active-shard, concurrency, and 24h launch limits (`DefaultPortfolioLimits`). `NectereEvolutionAdvisor` (`ada/tatrix/evolution_advisor.go`) retires hard safety breaches immediately without pruning sibling hedges and adds at most one bounded offline cohort follow-up (`<parent>.cohort.<slug>`) when divergent cohorts appear.
- **Living `?live=` atlas overlay (`nectere-atlas-live/v1`):** `BuildAtlasLiveSnapshot` (`ada/tatrix/atlas_export.go`) exports an atomic JSON snapshot read by `atlas.html?live=<url>`. The viewer accepts only same-origin relative paths (starting with `/`, never `//`) or explicit loopback URLs (`127.0.0.1`, `localhost`, `[::1]`), polls every 60s, falls back fail-closed to the self-contained offline draft if unreachable, overlays node statuses (`graduated`, `running`/`baking` with ramp `%`, `rolled_back`/`retired`, `pruned`, `held`/`blocked`), renders Tatrix-added follow-ups as hollow-ring satellite stars, defaults Level 3 to `"Live Tatrix state"` when live data is present, and integrates with the private `nectere-exp-dashboard` `/atlas` route.

### What is implemented vs still needed

| Implemented and checked locally | Not yet authorized or implemented |
|---|---|
| Deterministic ZIP, campaign topology tests, 64 valid `ada -mode=tatrix plan` manifests | Global cross-shard economic broker and automatic multi-cohort production budget |
| Nectere single-controller cutover (`managed_by="tatrix"`), `"product"`/`"coding"` filter with `"tatrix_self"` exclusion, instant hard rollback | Independent operator approval & real spend caps before enabling any draft catalog campaign |
| `ada/adapters/tatrix` 24h cooldown/bake/soak gate, `10->25->50->100%` ramp, `offline_nectere.go` pure-Go replay wrappers | Adapters, feature flags, and sealed holdout evaluators for the remaining catalog studies |
| `ada/tatrix` cross-shard `portfolio.go`, `evolution_advisor.go`, `atlas_export.go` (`nectere-atlas-live/v1`), and Ada CLI `nectere-init`/`nectere-tick`/`watch-jobs` | Live production traffic rollout beyond operator-configured studies |
| Living `atlas.html` (`?live=` overlay + offline mode) and private dashboard `/atlas` + `/api/tatrix/atlas-live` | Multi-host cross-repo production federation telemetry |
