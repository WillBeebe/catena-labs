# How much does the neural policy rely on its training environment?

A 101-parameter gated recurrent unit (GRU) beats frozen Cogitamus at the success rates it trained on. Changing the overall success rate while keeping the gap between sources fixed reverses some of that advantage. The second GRU trained across many environments and had mixed results.

## Fresh comparison

Each condition contains 2,048 worlds with five sources and 1,000 turns. The best source changes once, without warning, after a random number of turns from 250 through 750. The rows use the same worlds, switch times and underlying random draws. Four sources have the lower success rate and one has the higher rate. All policies receive only the reward of the source they selected.

Mean regret counts expected successes lost relative to always selecting the best source. Lower is better. Each GRU column averages three separately trained models. Each makes its own decisions.

| Success probabilities | Cogitamus Base | Cogitamus Adapt | GRU trained at 40% and 60% | GRU trained across rates | Thompson with change detection | Bayesian model given the original training distribution |
|---|---:|---:|---:|---:|---:|---:|
| 20% and 40% | 126.39 | 59.11 | 118.02 | **57.28** | 70.16 | 115.86 |
| 40% and 60% | 82.80 | 78.68 | 33.30 | 124.54 | 73.71 | **29.76** |
| 60% and 80% | **52.64** | 101.35 | 146.35 | 148.27 | 60.52 | 141.31 |

[See the complete scores and paired intervals](neural.csv). The fresh comparison uses rows rep_low, rep_center and rep_high.

- **The specialist won the neural comparison at its training rates.** It lost 45.38 fewer expected successes than Adapt over all 1,000 turns (paired 95% interval 43.21 to 47.55). The informed Bayesian policy did slightly better than the specialist. Given a uniform initial best source, it updates the probability of each source being best before and after a possible switch and greedily picks the most probable. Its assumptions stay fixed at the original training distribution throughout.
- **The first 100 turns tell a different story.** At the center rates, Base lost 9.89 expected successes immediately after the switch, compared with 15.59 for the specialist. Over the entire post-switch period Base lost 42.00 and the specialist lost 21.94. Measuring just the first 100 decisions would overstate the advantage of Base.
- **The broader training condition was sensitive to initialization and exploration.** At low rates its three regrets were 55.20, 70.73 and 45.90. Its mean advantage of 1.83 over Adapt is small relative to training variation. At high rates Base lost 93.71 fewer expected successes than the specialist (paired 95% interval 91.37 to 96.06).
- **No one gets to pick a policy after seeing the regime.** Base and Adapt are distinct policies. Selecting the lower of their two scores on each row would require knowing the environment. The same applies to the two training conditions.

## What the GRU learned from

[gru.go](gru.go) defines the network and gradients. [train.go](train.go) fits six models in Go. A shared GRU has four hidden values per source. Its input encodes whether that source was picked and whether the one observed reward was a success. The update, reset and candidate matrices each have 32 weights. A linear head adds five parameters. The decision rule picks the highest predicted success probability with ties going to the first source. State resets between worlds.

Each training run used 600 Adam updates with eight 1,000-turn trajectories per update, or 4.8 million decisions. Half the trajectories allowed a random choice on 5% of turns. The rest were greedy. Training minimized binary cross-entropy of the chosen reward using full backpropagation through time on the observed trajectories. The optimizer received no labels for best source, switch time or unselected rewards. It did not directly optimize cumulative return. A separate validation scorer used true regret for checkpoint selection.

Training used world IDs 10,000,000 through 10,004,799. Half never changed. The remainder had one random switch. Validation used 128 other worlds starting at 20,000,000 with the same split. The specialist always saw 40% and 60%. In the broad condition one uniform offset from −25 to +25 percentage points shifted both probabilities for each world, including validation. Each condition used seeds 109, 263 and 587. The same initialization seeds were used in both conditions. The checkpoint with the lowest mean validation regret across the two types of world was selected every run from ten candidates, spaced 60 steps apart. Selected steps appear in [specialist weights and training histories](weights.json) and [broad weights and training histories](broad.json).

Cogitamus used the existing instrument lesson without fitting to these worlds. Evaluation equalizes the feedback budget. Training exposure and model assumptions differ. These results compare specific systems on synthetic tasks. They cannot establish that one architecture is generally better.

## Evaluation sequence and uncertainty

[compare.go](compare.go) reuses the [original pilot](README.md) scoring loop. The stable, switch and random_switch rows replay the original panels. The first transfer experiment used fresh_switch, low_switch and high_switch with world IDs starting at 2,000,000. After inspecting this transfer result we added broad training and repeated the comparison on the three rep panels starting at 3,000,000. No evaluation world entered training or checkpoint selection.

Differences in the CSV subtract the indicated mean GRU regret from each policy, paired within each world. Negative values favor the row. Normal 95% intervals use the standard error over worlds after averaging each GRU condition's three scores within each world. They exclude additional training uncertainty and do not adjust for multiple comparisons. The stable panel uses a reference cut after 500 turns.

## Reproduce

From the Catena workspace with the [original Cogitamus checkout](README.md#replay) run

```sh
cd cogitamus
go vet -mod=readonly ../decision-pilot/*.go
go test -race -mod=readonly ../decision-pilot/*.go
cd ../decision-pilot
./run.sh neural > replay.csv
cmp neural.csv replay.csv
```

To refit and verify both sets of saved checkpoints on the same Go build and machine run

```sh
./run.sh train > specialist-replay.json
cmp weights.json specialist-replay.json
./run.sh broad > broad-replay.json
cmp broad.json broad-replay.json
```

The tests check numerical gradients for every parameter, the train and evaluation split, checkpoint selection, inference replay, independence from unchosen rewards, Bayesian probability mass and the original scoring controls.
