# Can Cogitamus learn when to use Base or Adapt?

**Yes, with a cost in stable worlds.** After 96 observations, the trained selector made 631 more correct decisions than Adapt in 49,152 cases. It gained 1,301 decisions after a switch and lost 670 when the best source stayed put. Over 1,000 turns, a simpler rule based on four recent observations achieved the lowest average regret among the tested policies. That result held on a second panel.

[Explore different switch frequencies](mix.html) · [All scores](scores.csv) · [Original plan](protocol.md) · [Replication plan](replication-plan.md)

## One decision after 96 observations

Five sources generate successes and failures. The best source succeeds 20 percentage points more often than each other source. Each system sees the same randomly sampled history. In half the cases the winner changes after observation 64, leaving 32 observations before the decision. The primary test uses 8,192 fresh worlds with six variants per world. Chance accuracy is 20%.

| Policy | Stable | Switch | Both |
|---|---:|---:|---:|
| Trained on short histories (Short) | 69.26% | 37.21% | **53.24%** |
| Always Adapt | **71.99%** | 31.92% | 51.95% |
| Recent | 62.87% | 40.33% | 51.60% |
| Always Base | 51.99% | **42.57%** | 47.28% |

- Short beat Adapt by **1.28 percentage points** (paired 95% interval +1.06 to +1.50) and Base by **5.95 points** (+5.57 to +6.34). It also beat Recent by 1.64 points (+1.36 to +1.92). Choosing randomly between the two proposals scored 49.72%. Perfect hindsight restricted to the same proposals could reach 61.99%.
- Base and Adapt disagreed on 35.94% of cases. Among disagreements Short chose Base 19.01% of the time in stable worlds and 28.05% after a switch. Relative to Adapt, it sacrificed 2.73 points on stable cases and gained 5.29 on switched cases. Weighting those results equally across rate pairs gives an estimated break-even switch frequency of 34%.
- A second set of 8,192 fresh worlds varied the switch time from 24 to 88. Without retraining, Short scored **54.87%** against Adapt's 54.45%, a gain of 0.43 points (+0.21 to +0.64). The break-even frequency rose to 43%. These thresholds reweight the tested conditions and may change in other environments.

### Comparison with the previous Ada benchmark

On the original 384 histories, Short got **195** correct, Adapt 191, Gemini Decision 2 179, Base 178 and Jev 1.16 168. The margin over Gemini was +4.17 points (−0.98 to +9.31) and over Jev +7.03 (+1.69 to +12.37). These are exploratory comparisons on previously examined cases. The scorer checked the IDs and labels against [December 27's saved Ada responses](../2026-12-27/README.md). No new hosted calls were made. The fresh panels compare local policies only.

## A thousand decisions with feedback

Each policy selects its own sources, changing what it can learn next. Regret measures expected successes lost compared with always choosing the current winner. Lower is better. The two panels each have 2,048 new worlds and 12,288 trajectories per policy. Half switch between turns 250 and 750. The first panel led to the separate replication with a new random control.

| Policy | First panel | Replication | Replication stable | Replication switch |
|---|---:|---:|---:|---:|
| Recent | **44.86** | **44.72** | **24.32** | **65.11** |
| Short, used unchanged | 47.32 | 47.52 | 28.87 | 66.17 |
| Blind10 | — | 50.25 | 28.82 | 71.67 |
| Trained on 1,000 turns (Long) | 52.13 | 52.68 | 33.14 | 72.22 |
| Fair coin | 57.76 | 58.00 | 42.18 | 73.82 |
| Adapt | 58.47 | 59.88 | 40.34 | 79.42 |
| Base | 85.21 | 85.18 | 82.95 | 87.42 |

**Recent** asks each mind for its preferred source. If they disagree, it compares the last four observed results for each proposed source using (wins + 1) / (observations + 2). Base must score strictly higher to override Adapt. Using that same recent score to choose freely among all five sources had 91.77 regret on replication. Restricting the choice to the two proposals mattered.

**Timing mattered too.** On replication, Recent fell back to Base on 9.73% of disagreements. Blind10 did so randomly on 9.99%. Recent saved 5.53 expected successes compared with Blind10 (paired 95% interval 4.49 to 6.57), 2.80 compared with Short (1.68 to 3.93), and 15.17 compared with Adapt (13.76 to 16.57). Its advantage over Short on switched worlds alone was uncertain (−0.15 to +2.26).

| Success rates | Recent | Short | Long | Blind10 | Adapt | Base |
|---|---:|---:|---:|---:|---:|---:|
| 20% and 40% | 37.41 | 36.49 | **35.94** | 46.69 | 36.66 | 126.09 |
| 40% and 60% | 49.72 | 44.87 | 48.98 | **43.39** | 58.14 | 81.79 |
| 60% and 80% | **47.01** | 61.20 | 73.12 | 60.66 | 84.84 | 47.67 |

Recent's fallback rate among disagreements varied from 1.70% at low rates to 78.72% at high rates. Blind10 matched the overall rate only. Its better performance at the center rates cautions against assuming Recent can always detect a change.

**Fast recovery remains a weakness.** In the first 100 turns after a switch on replication, Base lost 11.60 expected successes, Short 16.19, Recent 16.42, Long 16.81 and Adapt 17.06. On the first panel, Recent chose the original winner 92.74% of the time in the matched stable window and 65.76% after a switch. Base chose it 59.41% and 20.97% respectively. Base also abandoned many still-good sources. Recent's overall advantage came in part from exploiting stable periods more effectively.

## Learning and verification

Both minds use the same frozen Cogitamus lesson and observe just the chosen source and outcome. Each trained selector fits 18 linear coefficients on disagreements. The inputs include forecast margins, Adapt's reliance, source ages, observed success rates and sample counts. During training a coin selected one proposal. Its outcome minus the running average was doubled and given a positive sign for Base or a negative sign for Adapt. Averaging this quantity estimates the reward advantage of choosing Base. Ridge regression predicts that advantage. A positive prediction selects Base. No selector receives the true winner, switch indicator, hidden rates or unchosen outcomes.

Short trained on 84,226 disagreements across 262,144 histories. Long trained on 1,270,677 disagreements from 4,096 trajectories. Both optimize immediate reward at a disagreement. The training objective does not directly value information acquired for future decisions. Cogitamus itself stayed frozen at revision e55669d9bf3e1d17aef06136158f3f38b0f72fa7. All additions are in the pilot.

The scorer averages paired differences within each world before computing normal 95% intervals over independent worlds. Intervals condition on the fitted weights and have no multiple-comparison adjustment. The six variants use three success-rate pairs and stable or switched outcomes. The tests cover one change at most. Assessing repeated changes or real routing traffic requires another experiment.

[Training code](../../selector.go) · [Evaluation](../../selector_eval.go) · [Tests](../../selector_test.go) · [Scorer](../../cmd/scoreselector/main.go) · [Weights](weights.json) · [Short decisions](short.csv.gz) · [Sequential runs](online.csv.gz) · [Replication](repeat.csv.gz)

### Offline replay

From the `cogitamus/decision-pilot` directory, using Bash and Go 1.26+, the following commands reproduce the files without replacing them.

```bash
set -euo pipefail
dir=runs/2026-12-28
GOWORK=off go vet -mod=readonly ./... && GOWORK=off go test -race -mod=readonly ./...
./run.sh selector-fit | cmp - "$dir/weights.json"
for part in short online repeat; do
  ./run.sh "selector-$part" < "$dir/weights.json" | gzip -n | cmp - "$dir/$part.csv.gz"
done
GOWORK=off go run -mod=readonly ./cmd/scoreselector "$dir" | cmp - "$dir/scores.csv"
```
