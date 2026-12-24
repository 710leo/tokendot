---
name: tokendot
description: Answer questions about the user's own use of coding agents with the TokenDot command line, which reads the local history of Claude Code, Codex and others. Use when the user asks where their tokens, money or time went (by project, model, effort or week), which sessions were the slowest or dearest, what was wasted, which model or effort suits their work, how often they had to correct an agent, or whether a change of AGENTS.md, CLAUDE.md or the default model helped. Also use when they want an eval set made from their past tasks and run with a new and an old model.
---

<!-- Installed by TokenDot, which rewrites this file when it updates. -->

# TokenDot

TokenDot reads the session files of the coding agents on this machine and keeps their numbers in a local database. The `tokendot` command asks the running TokenDot app. Add `--json` to every command: the output then has a `schema_version`, and errors are JSON with a fixed `code` and a non-zero exit status.

If the user gave you a full path to the command, use it in place of `tokendot` in every example. If `tokendot` is not on the PATH, try `~/.local/bin/tokendot` on macOS or Linux, or `%LOCALAPPDATA%\Microsoft\WindowsApps\tokendot.cmd` on Windows. Error `not_running` means that the app is not open: ask the user to start it.

What you print becomes part of this conversation and goes to your model's provider: session titles, project names and prompts included. Ask for no more than the question needs, and do not send any of it elsewhere.

## Look things up (free, read only)

| Question | Command |
| --- | --- |
| Where did tokens and money go? | `tokendot usage --by project,model --days 30 --json` |
| How did that move over time? | `tokendot usage --by model --bucket week --from 2026-10-01 --json` |
| Which tasks took longest, or cost most? | `tokendot sessions list --sort worked --limit 10 --json`; also `cost`, `waiting`, `stalled`, `corrections` |
| What happened in one session? | `tokendot sessions show <session id> --json` |
| Which model or effort suits this kind of work? | `tokendot stats --by size,model --language go --json`; also `effort`, `language`, `project`, `agent`, `tier` |
| What was wasted? | `tokendot findings --project <name> --json` |
| What did I change, and when? | `tokendot changes --json` |
| Did that change help? | `tokendot compare --at "2026-12-01 14:00" --json` |

All of them but `show` take `--project` (name, folder or number), `--agent` and `--days`; except for `compare`, where `--days` is the length of each side, also `--from` and `--to` instead. Lists print the first 20 rows; `--limit 0` prints all.

### What the numbers mean

- **Usage** counts every request, scripts and subagents too; `origins` splits the total. **Sessions and stats** are about tasks: sessions that the user drove and that changed files. `coverage` says how many sessions and how much of the cost that is, and what was left out. Say so when it is far from everything.
- A `cost_usd` of `null` means that the model has no price, not that it was free. With `unpriced_requests` above 0 the cost is too low. The user can refresh the prices in the settings.
- `size` is the lines a task added and removed: `small` up to 50, `medium` up to 400, `large` above, empty when not known. Compare models within one size. `tier` is a relative difficulty, for choosing eval tasks; do not compare models by it, because a model that needs more calls and corrections moves its own tasks up a tier.
- `worked_ms` is the time to compare. `time` splits a session: `model_ms`, `tool_ms`, `waiting_ms` (for an answer or a permission of the user), `stalled_ms` (a suspected hang: one call beyond 10 minutes, or 10 minutes with nothing recorded) and `other_ms`. `active_ms` is all of it together and says little about the agent's speed. A stalled stretch can also be a long build or a computer that slept: look before you call it a hang.
- `languages` come from the changed files. They are empty for older sessions whose files the agent already deleted.
- `corrections` counts how often the user interrupted, or asked for another change after files had already been changed. That can also be the next step of the work, so it is a hint.
- `outcome`, `first_try` and `rework` exist only when the user switched on model analysis. `reviewed` says for how many sessions.
- Different models did different tasks here. Report a difference as a correlation, always with the number of sessions, and say so when `few` is true. Only an eval run compares models on the same tasks.
- `sessions show` cuts prompts and replies to 300 characters. `--full` prints up to 4000 of each: use it only when you need the wording.

### Waste

`tokendot findings` lists signs of waste with the projects and sessions they were found in. There is no waste score, and you should not make one up.

- `impact.kind` says how sure the money is: `confirmed` was spent on it; `estimated` is a range that a change could save; `upper_bound` is what the turns cost altogether, of which some part was of use.
- The findings overlap: one turn can be in several. Never add up their costs.
- Open two or three of the `evidence` sessions with `sessions show` before you explain a finding. The rule only says that a pattern is there.
- `clear` lists what was checked and not found.

### Did a change help?

1. Agree with the user on one change, for example a line in AGENTS.md. Show it to them and write it only after they agree.
2. If it answers a finding, run `tokendot findings adopt <id>` afterwards. This tells TokenDot to check that finding again after 7 days; `state` then becomes `improved` or `not_improved`. Use it only when the user agreed to act on the finding. `already_decided` means that they decided about it before: leave it.
3. After a week or more of work, run `tokendot compare --at <time of the change>`. `tokendot changes` has the time: TokenDot notes when instruction files change and when the user goes over to another model or effort.
4. Read `verdict` for each metric. It compares only tasks with the same agent and model and of a similar size. `unclear` is a full answer: say that the data does not show a difference, not that there is a small one. `enough: false` means too few tasks; name a later date instead of guessing.
5. `changes` in the answer lists what else changed in these days. When there is more than the one change, say that the effect cannot be told apart.

## Make an eval set

An eval set is a folder of tasks. Each task has a snapshot of the repository from before the work, a request, and a way to check the result. TokenDot makes the snapshot and stores the reference answer; you write the request and the check.

1. `tokendot eval candidates --days 30 --json` lists the sessions that can become tasks, and for the others the reason in `why`. Sessions with `picked` were chosen by the user: take these first.
2. Choose tasks that fit what the user wants to find out. By default take 5 per tier, from different projects, and prefer tasks with `reference.test_files` and with corrections, because easy tasks do not tell models apart. `reference.others` above 0 means that some of the reference commits were not made in the session: check that the diff is still one piece of work. `external` means that the session also deployed something or looked at a server: take it only when the change in the repository stands on its own, and ask only for that part.
3. `tokendot eval create "<name>" --sessions <id>,<id> --description "<one sentence>" --by "<your name>" --json` makes the set. Each task has a `dir`.
4. In every task folder:
   - `instruction.md`: write the request. Read `tokendot sessions show <id> --full` first. Say what is wanted and every constraint the user stated, in any turn, in the user's language. Do not say how to solve it. Do not name anything that only the finished work has, such as a new function or file, unless the user named it. If the original agent made a mistake that the user corrected, do not warn about it in the request; add it to `failure_modes` in `task.toml` instead.
   - `tests/test.sh`: a script that is run in the root of the project and exits 0 only when the work is right. The test files that the user committed are in `tests/files/` and are copied over the project before the script runs. Run only the tests that matter for this task. Leave the script out when nothing can be tested; then a model and the user judge.
   - `task.toml`: `title`, `difficulty`, `failure_modes`, and `prepare`, a command that installs dependencies. Contestants have no network, so everything that the build and the tests download must be fetched by `prepare`. It must not change tracked files.
   - Do not touch `environment/repo` and `solution/`.
5. `tokendot eval validate "<name>" --json` runs `prepare` and the tests, first on the snapshot, where they must fail, and then on the reference, where they must pass. It costs no model use. Fix what `checks` reports until every task is `valid`. If a task cannot be fixed, take it out with `tokendot eval remove "<name>" <task id>` and tell the user.
6. Ask the user to review the tasks in TokenDot, on the Evals page. Only the user can approve them. `tokendot eval show "<name>" --json` has each task's `review` and, for a rejected one, the user's `reason`: change the task, validate it again and ask for another review.

`not_enabled` means that the user has not yet agreed to re-running tasks. They do that on the Evals page; you cannot do it for them.

## Run it

1. `tokendot eval estimate "<name>" --contestants claude:<old model>:<effort>,claude:<new model>:<effort> --json`. The first contestant is the baseline. The command line is `claude` or `codex`; `tokendot eval status --json` lists the models and efforts in use.
2. Tell the user the estimated cost and time, and what will be sent where. **Start a run only after the user agreed to a cost cap.**
3. `tokendot eval run "<name>" --contestants <the same> --max-cost <dollars> --json` starts it and returns its `id` at once. Every contestant runs every task again, the baseline too.
4. `tokendot eval status <run id> --json` shows the progress. `tokendot eval cancel <run id>` stops it.
5. `tokendot eval results <run id> --json` has a verdict per tier and the results per task.

Read the results like this:

- `verdict` per tier: `better`, `worse`, `same`, `tradeoff` (better in one respect and worse in another), or `few` (under 3 tasks with a judged result, which says nothing). Give the numbers with it: `pass_candidate` of `with_tests`, `wins`, `ties`, `losses`, and the medians of time and cost.
- `overall` per task comes from the tests when they tell the two apart, otherwise from the user's blind vote, otherwise from the judging model. `by` says which.
- A cell with `state` `failed` says nothing about the model: it ran into a limit, a timeout or a broken command line.
- `unreviewed` above 0 means that the user had not approved all tasks. Say so next to any conclusion.
- One run of 15 tasks is a small sample. Do not present a difference of one or two tasks as a fact about the model.
- The blind vote is the user's. Do not tell them which answer is whose before they voted.
