# Gemini Decision 2, Jev 1.16 and Cogitamus

The hosted contenders are [Google Gemini Decision 2](https://ai.google.dev/gemini-api/docs/models/gemini-decision-2) and [TypeSafe Jev 1.16](https://typesafe.ai/blog/jev-1-16). Both ran through Ada with pinned model identifiers. The [score table](scores.csv) includes confidence intervals for the history task, reported costs, latency and calibration.

**Cogitamus Adapt finished 12 decisions ahead of Gemini and 24 ahead of Jev.** Its 3.13 percentage point lead over Gemini has a paired 95% interval from −1.56 to +8.07 points. Its 6.25 point lead over Jev has an interval from +0.78 to +11.46. The Gemini comparison remains inconclusive. The three specialist GRUs averaged 191.7 correct. These results describe one synthetic selection task with a fixed format and 64 independent worlds.

## Shared decision task

Each system receives the same chronological history of 96 uniformly sampled sources and outcomes and chooses the most reliable of five sources on turn 97. No system chooses its own earlier observations. Hosted models get the history in CSV form with a choice question. Local policies replay those same source and outcome pairs through their update methods before making one decision. The Ada payload contains only the model ID, state and question. Each call is independent.

The 64 world seeds start at 4,000,000. Each has six variants. The lower and higher success probabilities are 20% and 40%, 40% and 60%, or 60% and 80%. For each pair, one variant stays stable and the other changes the best source after observation 64. No switch indicator or rate is provided. The policies have 32 observations after a switch. The same underlying random draws are used across all six variants. A random guess has 20% expected accuracy.

| Policy | Stable correct / 192 | Switch correct / 192 | Total correct / 384 |
|---|---:|---:|---:|
| Cogitamus Adapt | 138 | 53 | 191 |
| Cogitamus Base | 99 | 79 | 178 |
| Gemini Decision 2 | 126 | 53 | 179 |
| Jev 1.16 | 125 | 42 | 167 |
| Four observations per source | 88 | 92 | 180 |
| Lifetime counts | 139 | 34 | 173 |
| Specialist GRU 109 | 116 | 76 | 192 |
| Specialist GRU 263 | 107 | 75 | 182 |
| Specialist GRU 587 | 124 | 77 | 201 |

After a switch, Adapt still chose the former winner in 79 of 192 cases. Gemini did so 71 times, Jev 87 and Base 34. Four recent observations per source gave the best post-switch accuracy, while counting every observation did best on stable cases. These controls make the cost of stale evidence visible. No policy was told which regime it faced.

[Local decisions](history.csv) · [Runner](choices.go) · [Tests](choices_test.go)

The primary score is top-choice accuracy. Differences in scores.csv are row accuracy minus the named comparator in percentage points. For paired 95% intervals we drew 10,000 bootstrap samples of the 64 seeds, keeping all relevant variants together. These descriptive intervals exclude repeated hosted runs and have no adjustment for multiple comparisons. Avoid interpreting small raw differences as established wins. Local forecasts concern individual success probabilities and do not provide a probability distribution over which source is best. Their confidence fields stay blank. The hosted models' chosen-option Brier error is the squared gap between the chosen probability and correctness. Recorded latency includes network time for hosted calls and local history replay for local methods. The two hosted routes have different infrastructure.

## External text task

Both providers assigned the same queue to all 300 tickets and scored **267/300 (89%)**. Of the 33 shared errors, 22 had a general label and received a shipping prediction. That includes 19 instances of the same question about shipping to Canada. The benchmark puts that question under general inquiries. The repeated wording limits how much the raw count says about independent failures. All labels were kept as published.

Gemini's mean confidence was 90.1% with a chosen-answer Brier error of 0.0806. Jev's was 98.0% with an error of 0.0835. Lower Brier error is better. Agreement on the winning class here offered no way to identify which tickets needed review.

The [Microsoft Decision Benchmarks support ticket set](https://github.com/microsoftconnect/Decision-Benchmarks/tree/e0e21c56ac07774238c4a39c8794f774b21df78f/benchmarks/ood_calibration) packages scienthoon's synthetic ticket data. The original compressed file and [license](tickets/LICENSE) are included. The runner selects the 300 choice rows from the 900 entries. These contain 291 distinct serialized ticket states. The other questions assess priority or anger. We passed the ticket as JSON text to both providers with the original choice criteria and instructions. This is a routing subset. We score this separately from the history task. Cogitamus Base has no equivalent raw ticket classifier. A future language adapter would need its own control evaluated without Cogitamus.

## Ada routes and receipts

The 1,368 scored responses cost $0.020461 after $0.027383 in Ada write-offs. Both providers were evaluated on all 384 histories and 300 tickets. Two workers overlapped on [nine additional Gemini histories](gemini-repeat.csv), all written off at $0.000059 each. All nine top choices agreed. The main run supplies one result per case. Repeats and connectivity checks are excluded from the scores and cost totals. The cache now claims each request before dispatch to prevent concurrent duplicates.

The [Ada adapter](ada.go) posts to `/v1/decisions` with a bearer credential. It checks the returned model ID and usage and validates choice probabilities. The public gateway must also send its decision enforcement header. The runner sends at most five calls per batch per process. Each result records request latency in microseconds and the receipt's charged and written-off amounts separately. Totals in the report cover the scored requests only. Local runs incur no API charges. Hardware cost was not measured.

- [Jev histories](jev-history.csv) and [Jev tickets](jev-tickets.csv) used `typesafe/jev-1.16.0` through `https://ada.containerlabs.io/v1/decisions`.
- [Gemini histories](gemini-history.csv) and [Gemini tickets](gemini-tickets.csv) used `gemini-decision-2` through an authenticated local Ada Go API slot (published on loopback port 18081). Its receipts report the written-off amount separately from actual charges.
- During collection, a gateway fix was deployed on December 26, 2026 so Gemini state is converted to text under `input` before checking size and cost, while Jev continues to receive structured `state`.
- After deployment, Gemini routed the duplicate-charge case to billing with text, object and list state. Both models routed benchmark ticket `ood-0000` to shipping. All five public requests returned HTTP 200 with provider usage and known costs totaling $0.000063. These checks are separate from the scored runs above.

## Replay and validation

From this folder, score the saved files offline and run the tests.

```sh
./run.sh report > replay-scores.csv
cmp scores.csv replay-scores.csv
cd ../cogitamus
go vet -mod=readonly ../decision-pilot/*.go
go test -race -mod=readonly ../decision-pilot/*.go
```

The report rejects missing, duplicated or mismatched rows. It checks the selected option and recomputes correctness and chosen-answer Brier error. To regenerate local predictions run `./run.sh choices local history 384`. Elapsed times vary.

### New hosted runs

The client uses `ADA_API_KEY` or a local Ada credential file (`~/.config/opencode/ada-key`). No direct provider keys are required. New hosted calls may incur charges. The default for both models is the public Ada gateway. First run a single case to check the route. The following commands write to a fresh folder and reuse successful calls on restart.

```sh
export DECISION_CACHE="$(mktemp -d)"
for model in jev gemini
do
  ./run.sh choices "$model" history 1 > "$DECISION_CACHE/$model-check.csv" || break
  ./run.sh choices "$model" history 384 > "$DECISION_CACHE/$model-history.csv" || break
  ./run.sh choices "$model" tickets 300 > "$DECISION_CACHE/$model-tickets.csv" || break
done
```

For a run against an independently verified local Ada Go slot, `ADA_LOCAL_API_PORT` selects port 18080 or 18081 for Gemini only. The optional `DECISION_START` is a zero-based start index for a partial run. The count argument remains the exclusive end index. Use a dedicated cache per trial. The key covers the route, case ID, model, state and question. A partial run stops at the first failed batch. Score complete files only.
