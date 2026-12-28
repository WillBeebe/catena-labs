# Cogitamus and Ada decision benchmarks, December 27, 2026

**Cogitamus Adapt led Gemini by 12 correct decisions and Jev by 23 across 384 histories.** The entire margin over Gemini came from stable histories. After a switch, Adapt tied Gemini and trailed Cogitamus Base by 26 decisions.

## Choosing the best source

All policies saw the same 96 observations and chose the source most likely to succeed next. In the switch condition the best source changed after observation 64. Random choice would average 20%. Each column below counts correct decisions.

| Policy | Stable / 192 | Switch / 192 | Total / 384 | Accuracy |
|---|---:|---:|---:|---:|
| Cogitamus Adapt | 138 | 53 | 191 | 49.74% |
| Cogitamus Base | 99 | 79 | 178 | 46.35% |
| Gemini Decision 2 | 126 | 53 | 179 | 46.61% |
| Jev 1.16 | 127 | 41 | 168 | 43.75% |
| Specialist GRU 109 | 116 | 76 | 192 | 50.00% |
| Specialist GRU 263 | 107 | 75 | 182 | 47.40% |
| Specialist GRU 587 | 124 | 77 | 201 | 52.34% |
| Four recent observations per source | 88 | 92 | 180 | 46.88% |
| Lifetime counts | 139 | 34 | 173 | 45.05% |

Adapt's lead over Gemini was 3.13 percentage points (paired 95% interval −1.56 to +8.07). Against Jev it was 5.99 points (+0.78 to +10.94). The Gemini interval includes a tie. The three specialist GRUs averaged 49.91%, close to Adapt. The strongest switch result came from the four-observation control.

The [scorer](../../report.go) resampled the 64 worlds 10,000 times, keeping each world's six variants together. These descriptive intervals cover variation across worlds, with no adjustment for multiple comparisons. This run reused the [original cases and frozen policies](../../CHOICES.md), so it tests repeatability on those cases. Gemini repeated all 384 previous choices. Jev changed 30, correcting 11 errors, losing 10 previously correct decisions and changing 9 wrong answers to other wrong answers.

## Routing support tickets

Gemini and Jev agreed on all 300 tickets and each scored **267/300 (89%)**. They routed 22 general inquiries to shipping, accounting for two thirds of their 33 mistakes. Gemini's mean confidence in its selected queue was 90.05% and Jev's was 97.95%. Chosen-answer Brier errors were 0.08061 and 0.08268 respectively. Lower is better. Cogitamus lacks a raw ticket classifier and only participated in source selection.

## Sequential benchmarks

The [classical](results.csv) and [neural](neural.csv) results reproduced the saved CSVs byte for byte using the existing weights. In these experiments the policy chooses its own observations over 1,000 turns. Lower mean regret means fewer expected successes lost to choosing a suboptimal source. Each random-switch condition below contains 2,048 worlds. The neural columns average three separately trained models per condition.

| Source success rates | Base | Adapt | Specialist GRU | GRU trained across rates |
|---|---:|---:|---:|---:|
| 20% and 40% | 126.39 | 59.11 | 118.02 | 57.28 |
| 40% and 60% | 82.80 | 78.68 | 33.30 | 124.54 |
| 60% and 80% | 52.64 | 101.35 | 146.35 | 148.27 |

## Verification and cost

Both hosted models used `https://ada.containerlabs.io/v1/decisions` with a fresh cache. The first history for each model served as its connectivity check and counted once. All 1,368 hosted responses passed the [adapter's checks](../../ada.go). Gemini cost $0.028480 and Jev cost $0.020048, totaling **$0.048528** with zero write-offs. The [score table](scores.csv) includes network latency, confidence and cost by condition. Four batches ran concurrently with up to five calls each.

Go vet and race tests passed. The scorer validated case order, labels, choices, probability distributions and correctness. Repeating scoring produced identical output. The [input hashes](inputs.sha256) are relative to the [Cogitamus checkout](cogitamus-revision.txt).

[Local choices](history.csv) · [Gemini histories](gemini-history.csv) · [Jev histories](jev-history.csv) · [Gemini tickets](gemini-tickets.csv) · [Jev tickets](jev-tickets.csv)
