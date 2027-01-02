# ladder

Scores local models on fixes that `proving/miner` proved: commits whose own Go
tests fail before the change and pass after it.

| Rung | The model gets | It must write |
| --- | --- | --- |
| r1 | The code before the fix and the commit's description of the bug | A test that fails on the old code and passes on the fixed code |
| r2 | The code before the fix, the failing test and its output | The fix, without breaking other tests in the package |

Only execution decides. No model grades another, and no prompt contains the real
fix or the git history.

```sh
ladder prepare -work DIR -repos REPOS -wrap 'sandbox-exec ...' mined.jsonl...
ladder ask     -work DIR -models models.json -server http://127.0.0.1:11434
ladder grade   -work DIR -wrap 'sandbox-exec ...'
ladder report  -work DIR
```

Every step continues where an interrupted run stopped. `models.json` is a list:

```json
[{"label": "small", "name": "qwen3:4b", "digest": "359d7dd4bcda", "think": true,
  "num_ctx": 24576, "num_predict": 10240, "samples": 8}]
```

- **Tasks.** At most 3 changed files and 80 changed lines. `prepare` runs each proof
  again with only the Go code put back, and skips a commit where that does not
  show the failure or does not compile.
- **Held out.** The newest quarter of the tasks is reported apart. Never change a
  prompt because of them.
- **Best of n.** Sample 0 is the one try. `grade` between two runs of `ask` lets
  the next run skip tasks that already have an accepted reply. On r2 the sandbox
  accepts a reply when the tests pass. On r1 it can only see that the test fails
  on the old code, so the report counts the first such reply, right or wrong.
- **Imports.** `grade` adds a forgotten import of a common standard package and
  drops an unused one, for every model alike.
- **Safety.** Replies are code from a model. Always pass `-wrap` with a sandbox that
  has no network. `proving/miner/macos.sb` is one for a Mac. Tasks from a private
  repository hold its source code, so keep DIR private and the server local.
