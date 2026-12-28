# When should Cogitamus stop trusting yesterday’s best source?

[December 28 selector experiment](runs/2026-12-28/README.md) · [Explore the switch frequency](runs/2026-12-28/mix.html)

[December 27 rerun through the public Ada gateway](runs/2026-12-27/README.md) · [Scores](runs/2026-12-27/scores.csv)

[Gemini Decision 2 and Jev 1.16 comparison](CHOICES.md) · [GRU comparison](NEURAL.md)

A local pilot using the signed [Cogitamus Base lesson](../cogitamus/lab/base/README.md) and the original Go and Fari decision path. Cogitamus stayed frozen. The [neural comparison](NEURAL.md) adds two training conditions for a 101-parameter GRU. The experiment tests source selection with binary feedback. The public ticket subset covers hosted text routing only. The production handoff scorer and communication between agents remain untested.

## Initial findings before adding neural policies

Mean expected successes lost relative to always selecting the current best source. Lower is better. The first three columns cover 1,000 decisions each.

| Policy | Stable | Switch after 500 | Random switch | First 100 after random switch |
|---|---:|---:|---:|---:|
| Thompson sampling | **31.48** | 100.89 | 91.81 | 18.93 |
| Thompson sampling with change detection | 39.85 | **74.57** | **73.76** | 16.77 |
| Cogitamus Base | 81.39 | 82.32 | 82.16 | **9.74** |
| Cogitamus Adapt | 38.40 | 80.21 | 77.68 | 17.06 |
| Adapt with the inherited model zeroed | 79.24 | 130.36 | 129.85 | 17.96 |

[All nine policies, rewards and paired differences](results.csv)

The change detector was added after inspecting the stable and midpoint runs. The random switch used fresh seeds and unchanged policies. On that panel, Adapt lost 3.92 more expected successes than the change detector over the full run (paired 95% interval 1.61 to 6.23). In the first 100 decisions after the change, Base lost 7.02 fewer (6.80 to 7.25). Base can benefit here simply by being less committed to the old winner. To measure actual detection, record the old winner's selection rate before and after each switch and compare with an identical stable run.

Zeroing the inherited model hurt Adapt. The comparison doesn't tell us if training on instruments beats a generic persistence prior. A fixed prior and an equally tuned prior from unrelated data are necessary controls for that claim.

## Replay

Keep this folder beside the cogitamus checkout. The pilot used Go 1.27.4 on Linux amd64 and Cogitamus commit e55669d9bf3e1d17aef06136158f3f38b0f72fa7. The local checkout also had unrelated synthesis and README edits. The lesson file SHA-256 was 58f5e3f56287aea9ccbcabcb380c4fb217f9f692b3cb3cdfcbb4e78fe2c26310.

From the Catena workspace run

```sh
cd cogitamus
go test -race -mod=readonly ../decision-pilot/*.go
go vet -mod=readonly ../decision-pilot/*.go
../decision-pilot/run.sh > ../decision-pilot/replay.csv
diff -u ../decision-pilot/results.csv ../decision-pilot/replay.csv
```

## Protocol

- Adapt the [BanditBench small-gap Bernoulli generator](https://github.com/allenanie/EVOLvE/blob/d9143f762e9724b857ae076d480acdb3067effff/banditbench/tasks/mab/__init__.py) and [five-source, 1,000-turn configuration](https://github.com/allenanie/EVOLvE/blob/d9143f762e9724b857ae076d480acdb3067effff/banditbench/bench.py). This is an independent numerical simulation. It omits the verbal interface and uses its own seeds, coupling and switch conditions. These scores are specific to this pilot.
- Randomize the best source, which succeeds with probability 0.6. The other four succeed with probability 0.4. Give every policy just its chosen source's success bit. The simulator keeps a uniform draw per world, turn and source so policies making the same choice get the same outcome. Use separate random streams for policy sampling and the environment. Reset between worlds.
- Stable and midpoint panels share seeds 0 through 2,047. The midpoint panel changes the best source to a different random one after 500 decisions. The random panel uses seeds 1,000,000 through 1,002,047 and switches after a uniformly chosen 250 to 750 decisions inclusive. Policies receive no switch signal. In the stable panel the cut is a reference point after decision 500.
- Score each suboptimal choice as 0.2 expected successes lost. The reward column counts actual successes. Report mean differences by paired world with normal 95% intervals using the sample standard error across worlds. Negative deltas favor the row. Intervals describe simulation uncertainty only. They do not adjust for multiple comparisons.
- Give each source two possible names so the existing Ask method values every success at one bit. Base and Adapt use the same recorded lesson (contrast 0.694810, persistence 0.980004). Adapt blends inherited predictions with lifetime frequencies and chance. Adapt_null uses a zero model. The lifetime and four-observation controls greedily choose the highest smoothed success frequency with the same Fari tie break.
- Thompson sampling uses independent Beta(1,1) priors. The discounted version multiplies accumulated successes and failures for all arms by 0.99 per turn. UCB1 tries each source and uses a bonus of sqrt(2 log(t)/n). The change detector maintains a Bayesian posterior over the time of the last global reset with constant hazard 0.001. It samples a segment start and then samples each arm's rate given observations in that segment. It knows neither the true rates nor the switch time. Compute was unrestricted and differs across policies.

## Next experiment

1. Freeze the score and controls before opening fresh worlds. Vary number of sources, success gaps, gradual drift, multiple switches, returns to old regimes and changes to unchosen sources only. Include stable twins and permuted source identities. Measure total regret, first 100 post-change decisions, old-winner selection frequency, latency and memory. Keep the stable cost visible.
2. Compare the [trained recurrent policies](NEURAL.md) with a learned exploration rule using the same forecasts to isolate the value of exploration.
3. For external validation, use [RouterBench](https://huggingface.co/datasets/withmartian/routerbench) rows with binary scores and complete coverage for the chosen models. Hold out entire task families. Hide responses, costs and scores before routing. Reveal only the selected model's result and cost. Compare correctness at matched total spend, including the best fixed router chosen on development data. Any engineered change in task mix is synthetic. For a second task, [AFABench](https://github.com/MachineLearning-DecisionMaking/AFABench) tests which evidence to buy before committing to a prediction.
