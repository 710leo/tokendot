---
name: tokendot
description: Query the user's own coding-agent history with the TokenDot command line, and compare models on tasks the user really did. Use when the user asks which model did better on their work, how long or how costly their recent sessions were by model or difficulty, how often they had to correct an agent, or when they want an eval set made from their past tasks and run with a new and an old model.
---

<!-- Installed by TokenDot, which rewrites this file when it updates. -->

# TokenDot

TokenDot reads the session files of the coding agents on this machine and keeps their numbers in a local database. The `tokendot` command asks the running TokenDot app. Add `--json` to every command: the output then has a `schema_version`, and errors are JSON with a fixed `code` and a non-zero exit status.

If `tokendot` is not on the PATH, try `~/.local/bin/tokendot`. Error `not_running` means that the app is not open: ask the user to start it.

## Look things up (free, read only)

```
tokendot sessions list --days 30 --json     # one line per task: project, model, effort, tier, time, cost, corrections
tokendot sessions show <session id> --json  # the user's prompts in order, the start commit, the reference commit
tokendot stats --by tier,model --days 30 --json   # medians per group; also agent, effort, project
```

- A session is listed when the user started it and it changed files. Subagents are folded in.
- `tier` is `easy`, `medium` or `hard`. It is relative: the user's sessions of the last 30 days, ranked by size of the change, tool calls, working time, human turns and corrections, and cut into three equal parts.
- `corrections` counts how often the user interrupted, or asked for another change after files had already been changed.
- `outcome`, `first_try` and `rework` exist only when the user switched on model analysis. `reviewed` says for how many sessions.
- Different models did different tasks here. Report such a difference as a correlation, always with the number of sessions, and say so when `few` is true. Only an eval run compares models on the same tasks.

## Make an eval set

An eval set is a folder of tasks. Each task has a snapshot of the repository from before the work, a request, and a way to check the result. TokenDot makes the snapshot and stores the reference answer; you write the request and the check.

1. `tokendot eval candidates --days 30 --json` lists the sessions that can become tasks, and for the others the reason in `why`. Sessions with `picked` were chosen by the user: take these first.
2. Choose tasks that fit what the user wants to find out. By default take 5 per tier, from different projects, and prefer tasks with `reference.test_files` and with corrections, because easy tasks do not tell models apart. `reference.others` above 0 means that some of the reference commits were not made in the session: check that the diff is still one piece of work. `external` means that the session also deployed something or looked at a server: take it only when the change in the repository stands on its own, and ask only for that part.
3. `tokendot eval create "<name>" --sessions <id>,<id> --description "<one sentence>" --by "<your name>" --json` makes the set. Each task has a `dir`.
4. In every task folder:
   - `instruction.md`: write the request. Read `tokendot sessions show <id>` first. Say what is wanted and every constraint the user stated, in any turn, in the user's language. Do not say how to solve it. Do not name anything that only the finished work has, such as a new function or file, unless the user named it. If the original agent made a mistake that the user corrected, do not warn about it in the request; add it to `failure_modes` in `task.toml` instead.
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
