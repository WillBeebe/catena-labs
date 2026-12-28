# Twelve listeners, one changing transcript

Use one `roundtable.New()` per research session. Send `React` the entire best transcript so far and the chosen listeners in order. Pass `commit=false` for provisional results. A final `commit=true` replaces the selected conversations together. Stop a cancelled turn by discarding its partial output. Call `Reset` to clear all twelve. A panel does no disk I/O and has no access to the personal memory files.

The [twelve listeners](../speakers/speakers.go) share a [frozen intent classifier](../../../../../cogitamus/meaning/README.md). Each runs its own [Go and Fari recall operations](../../../../../cogitamus/recall/dialogue.go) in parallel. Differences reflect their separate experiences. Unsupported requests get an explicit uncertainty reply. The panel never starts a general language decoder. A preview can show a proposed save while its count still reflects the committed bank. A score describes intent classification only, with zero when no score is available.

Try telling Atlas and Lumen “My keys are in the green bag.” Tell Atlas alone “Actually the bag is in the car.” Ask Atlas, Lumen and Nova “Where are my keys?” Atlas can trace the full path, Lumen can cite the bag and Nova should abstain.

## Paired memory experiment

`NewMemories()` gives each listener a fresh [journal](memories.go) with 90 [fictional personal and scene facts](world/personal.go), 10 [reference facts](world/knowledge.go), and 6–8 superseded observations. Earlier positions remain available to history queries and never inflate the current count. The journals include homes, occupations, tools, people, custody and plans. Each listener has an independent conversational state and Memoria routing ledger. All share one frozen interpreter. The [voice lab](../lab/README.md#memory-experiment) provides the live controls.

The first pass runs in parallel. After all independent answers arrive, the [discussion](discussion.go) compares only reports from selected listeners. A common scene covers the truck, passport and travel bag. Other household objects stay personal. A shared human update is eligible for local recall but cannot supply multiple independent witnesses. The reference reader recognizes a bounded English vocabulary and looks up the value in each current journal. Adding a new reference subject needs a matching prompt.

Each reader saw eleven complete, previously scored fictional practice rounds per topic, missing a different day. The [Memoria routing library](https://github.com/WillBeebe/memoria/tree/0849937fa589/routing) is pinned in the module. Its ledger ranks peers by topic. Equal top scores on incompatible proposals leave the answer alone. A new lead needs better than even practice performance and remains attributed. On a conflict, Memoria can promote an alternative only if the reader remembered it before hearing advice and the advisor won at least three past disagreements and at least twice as many as the reader. The lab additionally requires a different first-hand witness via [reconsideration](../../../../../cogitamus/reconsider/consult.go). A missing link can prompt one further location question. Only current, traceable, noncyclic links qualify. The added comparison logic is specific to this lab.

### Replay

From this directory, run

```sh
go test -count=1 -v . -run 'TestPairedMemoryExperiment|TestTruckCounterfactuals|TestReferenceCoverageAfterDiscussion|TestMissingLink|TestSpeakerEchoes|TestEqualTrust'
go test -race -count=1 ./... ../lab/...
```

| Prompt | Independent | After one exchange |
| --- | --- | --- |
| Keys | 12 distinct locations | All 12 retained their own |
| Truck | 7 loading dock, 4 train station, 1 repair shop | 6 switched to the station, 6 pushed back |
| Reagan | 8 answered, 4 abstained | 4 received a named lead |
| Passport | 4 knew the bag, none could reach the safe | All 12 joined the two clues |
| Frankenstein | 1 knew the author | 11 received a named lead |

The [paired tests](discussion_test.go) replay the turns in reversed listener order and check all journals for changes. Across 36 reference questions and 12 listeners there were 120 direct answers, 294 attributed leads and 18 abstentions. These numbers measure availability of seeded evidence. They cannot estimate accuracy on unseen questions. The tests also remove practice history, take away witnesses, insert a copied report, change the bag location and test a cycle and a proximity link.

In a separate browser check, four locally synthesized questions about the keys, truck, Reagan and passport entered Chromium through its microphone input. After one mishearing of the keys question as “For my keys,” two complete passes recognized all four questions. The failed turn returned twelve unknown answers and left the counts unchanged. The two passes used the default 1.6 second pause. Final decisions on correctly recognized turns took 0.8–14.9 ms inside the panel and 2.05–3.03 seconds from the detected end of speech including the pause and recognition. These timings depend on host load and exclude human speech. They do not establish a latency bound.

**Decision.** Keep the comparison advisory. Scoring the exact same truck replies against two possible worlds shows why. If the station is current, correct answers rise from 4 to 10. If the dock is current, they fall from 7 to 1. If the repair shop is current, one listener is right in both views. No live answer key is supplied. Advice, agreement, and inferred links never enter the journal or grade the trust ledger. This demonstration tests a bounded interaction, with no claim of spontaneous learning or general factual reliability.

## Measurement

From this directory, run

```sh
go test -race -mod=readonly -count=3 .
CGO_ENABLED=0 GOMAXPROCS=6 go test -mod=readonly -run '^$' -bench=. -benchtime=1000x .
```

A historical three-listener Apple M4 run averaged 32.6 microseconds for all three listeners together over 1,000 repeated provisional queries of a two-link path. This includes the panel call and worker scheduling. Per-listener `us` timings cover local snapshot and reaction work. Both measurements exclude speech recognition, transport, the browser and voice synthesis. The benchmark reuses one sentence and small graphs. It cannot establish end-to-end speech latency or accuracy on a new conversation.
