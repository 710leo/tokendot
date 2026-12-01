#!/usr/bin/env python3
"""Reference summary of the fixtures, written independently of the Go adapters.

It follows docs/implementation-plan.md §5.3, §5.4, §16.14 and §16.17 and prints
one summary per fixture file. The adapter tests compare their own output with it,
so the two implementations check each other.

Usage: expected.py testdata > testdata/expected.json
"""
import glob
import json
import math
import os
import re
import sys
from collections import Counter, defaultdict
from datetime import datetime

INTERRUPT = "[Request interrupted by user"


def ms(ts):
    if not ts:
        return None
    return int(round(datetime.fromisoformat(ts.replace("Z", "+00:00")).timestamp() * 1000))


def tok():
    return {"input": 0, "output": 0, "cache_read": 0, "cache_write": 0, "cache_write_1h": 0, "reasoning": 0}


def rnd(x):
    """Round half away from zero, as Go's math.Round does."""
    return int(math.copysign(math.floor(abs(x) + 0.5), x))


def num(v):
    """A JSON number, or None for anything else (bools included)."""
    return v if isinstance(v, (int, float)) and not isinstance(v, bool) else None


def whole(v):
    """A JSON integer, or None for anything else (fractions and bools included)."""
    return v if isinstance(v, int) and not isinstance(v, bool) else None


def gen_summary(gens):
    """Sums of the timed generation stretches (tokens, ms) of a file (§16.17)."""
    return {"request_gen_tokens_sum": sum(t for t, _ in gens), "request_gen_ms_sum": sum(m for _, m in gens),
            "requests_with_gen": len(gens)}


# §16.14: a command that commits or opens a pull request. re.ASCII matches
# Go's ASCII-only \b and \s.
GIT_COMMIT_RE = re.compile(r"(?i)\bgit\s+(?:-[cC]\s+\S+\s+)*commit\b", re.ASCII)
PR_CREATE_RE = re.compile(r"(?i)\bgh\s+pr\s+create\b", re.ASCII)


def lines_summary(tools):
    with_lines = [t["lines"] for t in tools.values() if t["lines"] is not None]
    return {"lines_added_sum": sum(a for a, _ in with_lines), "lines_removed_sum": sum(r for _, r in with_lines),
            "with_lines": len(with_lines), "git_commit": sum(1 for t in tools.values() if t["commit"]),
            "pr_create": sum(1 for t in tools.values() if t["pr"])}


# ---------------------------------------------------------------- Claude Code

CC_KIND = {"Read": "read", "Grep": "search", "Glob": "search", "Edit": "edit", "Write": "edit",
           "NotebookEdit": "edit", "Bash": "exec", "WebFetch": "web", "WebSearch": "web",
           "Agent": "agent", "Task": "agent"}


# Plan-limit windows and their length in minutes.
CC_WINDOWS = {"five_hour": 300, "seven_day": 10080}


def cc_tool_kind(name):
    if name.startswith("mcp__"):
        return "mcp"
    return CC_KIND.get(name, "other")


def cc_error_type(e):
    if e == "rate_limit":
        return "rate_limit"
    if e in ("server_error", "overloaded_error", "api_error"):
        return "server_error"
    if e in ("authentication_failed", "authentication_error"):
        return "auth"
    return "other"


def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "".join(str(b.get("text", "")) for b in content if isinstance(b, dict) and b.get("type") == "text")
    return ""


def is_interrupt(content):
    if isinstance(content, str):
        return content.startswith(INTERRUPT)
    if isinstance(content, list):
        return any(isinstance(b, dict) and b.get("type") == "text" and str(b.get("text", "")).startswith(INTERRUPT) for b in content)
    return False


def cc_line_count(s):
    """Lines of a file body; a final newline does not start another line."""
    if not s:
        return 0
    return len(s.split("\n")) - (1 if s.endswith("\n") else 0)


def cc_result(r):
    """Read a toolUseResult: the (added, removed) lines of the change it
    describes, None when it describes none, and whether git reported a commit
    and a created pull request. Failed calls have a string here."""
    if not isinstance(r, dict):
        return None, False, False
    g = r.get("gitOperation") if isinstance(r.get("gitOperation"), dict) else {}
    pr = g.get("pr") if isinstance(g.get("pr"), dict) else {}
    hunks, counted = [], False
    patch = r.get("structuredPatch")
    if isinstance(patch, list):
        hunks += patch
        counted = True
    diff = r.get("bashEditDiff")
    if isinstance(diff, dict):
        files = diff.get("files")
        for f in files if isinstance(files, list) else []:
            if isinstance(f, dict) and isinstance(f.get("hunks"), list):
                hunks += f["hunks"]
        counted = True
    added = removed = 0
    for hk in hunks:
        lines = hk.get("lines") if isinstance(hk, dict) else None
        for line in lines if isinstance(lines, list) else []:
            if isinstance(line, str) and line.startswith("+"):
                added += 1
            elif isinstance(line, str) and line.startswith("-"):
                removed += 1
    if r.get("type") == "create" and not (isinstance(patch, list) and patch):
        content = r.get("content")
        added += cc_line_count(content if isinstance(content, str) else "")
        counted = True
    return ((added, removed) if counted else None), "commit" in g, pr.get("action") == "created"


def is_prompt(d):
    if d.get("isMeta") or d.get("isCompactSummary"):
        return False
    c = (d.get("message") or {}).get("content")
    if is_interrupt(c):
        return False
    if isinstance(c, str):
        return True
    if isinstance(c, list):
        return any(isinstance(b, dict) and b.get("type") != "tool_result" for b in c)
    return False


def claude(path, root):
    rel = os.path.relpath(path, root)
    is_sub = os.sep + "subagents" + os.sep in path
    stem = os.path.basename(path)[:-6]
    if is_sub:
        parent = os.path.basename(os.path.dirname(os.path.dirname(path)))
        sid, parent_id = f"claude-code:{parent}/{stem}", f"claude-code:{parent}"
    else:
        sid, parent_id = f"claude-code:{stem}", ""

    req = {}          # key -> dict
    req_order = []
    advisor = []
    errors = []
    api_req = {}      # id -> (ts, querySource)
    turns = []        # dicts
    cur = None        # open turn
    last_stop = None  # stop_reason of the latest main-thread assistant message
    tools = {}
    events = Counter()
    reported = []
    rate = {}         # window -> latest rejection
    mode = None
    first_ts = last_ts = None
    title = cwd = client = version = None
    seq = 0

    def close(turn, ended, dur):
        turn["ended"] = ended
        turn["duration_ms"] = dur

    with open(path, encoding="utf-8") as f:
        for line in f:
            if not line.endswith("\n"):
                break
            try:
                d = json.loads(line)
            except ValueError:
                continue
            t = d.get("type")
            ts = ms(d.get("timestamp"))
            if ts is not None:
                first_ts = ts if first_ts is None else first_ts
                last_ts = ts
            cwd = cwd or d.get("cwd")
            client = client or d.get("entrypoint")
            version = version or d.get("version")

            if t == "api-request":
                api_req[d.get("id")] = (ts, d.get("querySource"))
            elif t == "ai-title":
                title = d.get("aiTitle")
            elif t == "permission-mode":
                if d.get("permissionMode") != mode:
                    mode = d.get("permissionMode")
                    events["mode_change"] += 1
            elif t == "cost-state":
                for model, mu in (d.get("modelUsage") or {}).items():
                    reported.append({"seq": seq, "model": model, "input": mu.get("inputTokens", 0),
                                     "output": mu.get("outputTokens", 0), "cache_read": mu.get("cacheReadInputTokens", 0),
                                     "cache_write": mu.get("cacheCreationInputTokens", 0)})
                seq += 1
            elif t == "system":
                st = d.get("subtype")
                if st == "compact_boundary":
                    events["compaction"] += 1
                elif st == "turn_duration" and cur is not None:
                    close(cur, "completed", d.get("durationMs"))
                    cur = None
            elif t == "user":
                c = (d.get("message") or {}).get("content")
                if isinstance(c, list):
                    # toolUseResult belongs to the record's only tool result;
                    # with several it is not known whose it is.
                    n_results = sum(1 for b in c if isinstance(b, dict) and b.get("type") == "tool_result")
                    for b in c:
                        if isinstance(b, dict) and b.get("type") == "tool_result" and b.get("tool_use_id") in tools:
                            tc = tools[b["tool_use_id"]]
                            tc["ok"] = not b.get("is_error")
                            tc["result_chars"] = len(text_of(b.get("content")))
                            if ts is not None and tc["ts"]:
                                tc["duration_ms"] = max(ts - tc["ts"], 0)
                            if n_results == 1:
                                tc["lines"], commit, pr = cc_result(d.get("toolUseResult"))
                                if tc["kind"] == "exec":
                                    tc["commit"] = tc["commit"] or commit
                                    tc["pr"] = tc["pr"] or pr
                if is_interrupt(c):
                    events["interrupt"] += 1
                    if cur is not None:
                        close(cur, "interrupted", ts - cur["started_at"])
                        cur = None
                elif is_prompt(d):
                    human = isinstance(d.get("origin"), dict) and d["origin"].get("kind") == "human"
                    if cur is None:
                        start = True
                    elif cur["requests"] == 0:
                        # Nothing has run yet: a later prompt replaces a non-human start
                        # (local commands, notifications), a human start stays.
                        start = cur["origin"] != "human"
                        if start:
                            turns.remove(cur)
                            cur = None
                    else:
                        start = human and last_stop == "end_turn"
                    if start:
                        if cur is not None:
                            close(cur, "completed", cur["last_ts"] - cur["started_at"])
                        cur = {"id": "cc:t:" + str(d.get("uuid")), "started_at": ts, "last_ts": ts,
                               "origin": "subagent" if is_sub else ("human" if human else "automation"),
                               "prompt_chars": len(text_of(c)), "requests": 0, "ended": "open", "duration_ms": None}
                        turns.append(cur)
                        last_stop = None
                if cur is not None and ts is not None:
                    cur["last_ts"] = ts
            elif t == "assistant":
                m = d.get("message") or {}
                if cur is not None and ts is not None:
                    cur["last_ts"] = ts
                if d.get("isApiErrorMessage"):
                    errors.append({"type": cc_error_type(d.get("error")), "status": d.get("apiErrorStatus") or 0,
                                   "model": d.get("requestedModel") or "unknown"})
                    q = d.get("quotaLimits")
                    if (isinstance(q, dict) and q.get("status") == "rejected" and q.get("rateLimitType") in CC_WINDOWS
                            and isinstance(q.get("resetsAt"), (int, float)) and ts is not None):
                        rate[q["rateLimitType"]] = {"ts": ts, "used_percent": 100, "window_minutes": CC_WINDOWS[q["rateLimitType"]],
                                                    "resets_at": int(q["resetsAt"] * 1000)}
                    continue
                last_stop = m.get("stop_reason") or last_stop
                for b in m.get("content") or []:
                    if isinstance(b, dict) and b.get("type") == "tool_use" and b.get("id") not in tools:
                        kind = cc_tool_kind(b.get("name", ""))
                        inp = b.get("input") if isinstance(b.get("input"), dict) else {}
                        cmd = inp.get("command") if kind == "exec" and isinstance(inp.get("command"), str) else ""
                        tools[b["id"]] = {"name": b.get("name", ""), "kind": kind, "ok": None, "result_chars": 0,
                                          "ts": ts, "duration_ms": None, "lines": None,
                                          "commit": bool(GIT_COMMIT_RE.search(cmd)), "pr": bool(PR_CREATE_RE.search(cmd))}
                u = m.get("usage")
                if not u or m.get("model") == "<synthetic>":
                    continue
                key = (m.get("id"), d.get("requestId"))
                thinking_ms = num(d.get("thinkingDurationMs"))
                if key in req:
                    req[key]["last_ts"] = ts
                    if thinking_ms is not None:
                        req[key]["thinking"] = (req[key]["thinking"] or 0) + thinking_ms
                    continue
                # §16.14: the first record of a response that opens with
                # thinking is written when the thinking ends.
                opens_thinking = any(isinstance(b, dict) and b.get("type") == "thinking" for b in m.get("content") or [])
                if is_sub:
                    origin = "subagent"
                elif api_req.get(d.get("requestRef"), (None, None))[1] == "sdk" or d.get("entrypoint") == "sdk-cli":
                    origin = "automation"
                elif cur is not None:
                    origin = cur["origin"]
                else:
                    origin = "human" if d.get("entrypoint") == "cli" else "automation"
                cc = u.get("cache_creation") or {}
                r = {"model": m.get("model"), "origin": origin, "ts": ts, "last_ts": ts, "ref": d.get("requestRef"),
                     "input": u.get("input_tokens") or 0, "output": u.get("output_tokens") or 0,
                     "cache_read": u.get("cache_read_input_tokens") or 0,
                     "cache_write": u.get("cache_creation_input_tokens") or 0,
                     "cache_write_1h": cc.get("ephemeral_1h_input_tokens") or 0,
                     "reasoning": (u.get("output_tokens_details") or {}).get("thinking_tokens") or 0,
                     "thinking": thinking_ms,
                     "first_token": ts - rnd(thinking_ms) if ts is not None and thinking_ms is not None and opens_thinking else None}
                req[key] = r
                req_order.append(key)
                if cur is not None:
                    cur["requests"] += 1
                for it in u.get("iterations") or []:
                    if isinstance(it, dict) and it.get("type") == "advisor_message":
                        ic = it.get("cache_creation") or {}
                        advisor.append({"model": it.get("model"), "origin": origin,
                                        "input": it.get("input_tokens") or 0, "output": it.get("output_tokens") or 0,
                                        "cache_read": it.get("cache_read_input_tokens") or 0,
                                        "cache_write": it.get("cache_creation_input_tokens") or 0,
                                        "cache_write_1h": ic.get("ephemeral_1h_input_tokens") or 0, "reasoning": 0})

    # End of file: a subagent file is one finished turn; elsewhere the turn is
    # finished when the agent's last message ended its turn.
    if cur is not None and cur["requests"] > 0 and (is_sub or last_stop == "end_turn"):
        close(cur, "completed", cur["last_ts"] - cur["started_at"])
    # A turn only exists once the agent did something in it.
    turns = [t for t in turns if t["requests"] > 0 or t["ended"] != "open"]

    def by_model(rows):
        out = defaultdict(tok)
        for r in rows:
            for k in tok():
                out[r["model"]][k] += r[k]
        return dict(sorted(out.items()))

    durations = [r["last_ts"] - api_req[r["ref"]][0] for r in req.values() if r["ref"] in api_req and api_req[r["ref"]][0] is not None]
    ttfts = []
    gens = []
    for r in req.values():
        start = api_req[r["ref"]][0] if r["ref"] in api_req else None
        if r["first_token"] is not None and start is not None and r["first_token"] >= start:
            ttft = r["first_token"] - start
            ttfts.append(ttft)
            # §16.17: the output after the first token, when there is enough of it.
            after = r["last_ts"] - start - ttft
            if r["output"] >= 200 and after > 0:
                gens.append((r["output"] - 1, after))
    thinking = [rnd(r["thinking"]) for r in req.values() if r["thinking"] is not None]
    origins = Counter(r["origin"] for r in req.values())
    return rel, {
        "agent": "claude-code", "session_id": sid, "parent_id": parent_id,
        "cwd": cwd, "client": client, "cli_version": version, "title": title,
        "started_at": first_ts, "last_at": last_ts,
        "requests": {"message": len(req), "advisor": len(advisor), "error": len(errors)},
        "tokens": by_model(req.values()), "advisor_tokens": by_model(advisor),
        "message_origins": dict(sorted(origins.items())),
        "errors": dict(sorted(Counter(e["type"] for e in errors).items())),
        "request_duration_ms_sum": sum(durations), "requests_with_duration": len(durations),
        "request_ttft_ms_sum": sum(ttfts), "requests_with_ttft": len(ttfts),
        "request_thinking_ms_sum": sum(thinking), "requests_with_thinking": len(thinking),
        **gen_summary(gens),
        "turns": {"count": len(turns), **{k: sum(1 for t in turns if t["ended"] == k) for k in ("completed", "interrupted", "open")},
                  "duration_ms_sum": sum(t["duration_ms"] or 0 for t in turns),
                  "prompt_chars_sum": sum(t["prompt_chars"] for t in turns),
                  "origins": dict(sorted(Counter(t["origin"] for t in turns).items()))},
        "tool_calls": {"count": len(tools), "ok": sum(1 for t in tools.values() if t["ok"] is True),
                       "failed": sum(1 for t in tools.values() if t["ok"] is False),
                       "unknown": sum(1 for t in tools.values() if t["ok"] is None),
                       "result_chars_sum": sum(t["result_chars"] for t in tools.values()),
                       "duration_ms_sum": sum(t["duration_ms"] or 0 for t in tools.values()),
                       "with_duration": sum(1 for t in tools.values() if t["duration_ms"] is not None),
                       "by_kind": dict(sorted(Counter(t["kind"] for t in tools.values()).items())),
                       **lines_summary(tools)},
        "events": dict(sorted(events.items())),
        "reported": reported,
        "rate_limits": dict(sorted(rate.items())),
    }


# ---------------------------------------------------------------------- Codex

EXIT_RE = re.compile(r'(?i)\bexit(?:ed with)? code:?\s*(-?\d+)|"exit_code\\?"\s*:\s*(-?\d+)')
CX_HUMAN = {"codex-tui", "Codex Desktop", "codex_vscode", "codex_cli_rs"}


def cx_tool(name, ns):
    full = f"{ns}.{name}" if ns and ns != "functions" else name
    if ns and ns.startswith("mcp__"):
        return full, "mcp"
    if name in ("exec", "exec_command", "shell"):
        return full, "exec"
    if name == "apply_patch":
        return full, "edit"
    return full, "other"


def cx_input_text(v):
    """A tool call's input as text: the string itself, or the JSON otherwise.
    The adapter keeps the raw JSON, whose spacing this cannot reproduce; the
    fixtures only have strings."""
    if v is None:
        return ""
    return v if isinstance(v, str) else json.dumps(v, separators=(",", ":"), ensure_ascii=False)


def cx_patch_lines(text):
    """(added, removed) lines of an apply_patch input, or None when it holds no
    patch. Function calls wrap the patch in JSON arguments."""
    try:
        args = json.loads(text)
    except ValueError:
        args = None
    if isinstance(args, dict):
        text = next((v for v in args.values() if isinstance(v, str) and "*** Begin Patch" in v), None)
        if text is None:
            return None
    elif "*** Begin Patch" not in text:
        return None
    added = removed = 0
    deleting = False
    for line in text.split("\n"):
        if line.startswith("*** End Patch"):
            break
        if line.startswith("***"):
            deleting = line.startswith("*** Delete File:")
        elif not deleting and line.startswith("+"):
            added += 1
        elif not deleting and line.startswith("-"):
            removed += 1
    return added, removed


def cx_unescape_space(s):
    """Escaped whitespace inside string literals becomes a space (§13.2)."""
    return s.replace("\\n", " ").replace("\\t", " ").replace("\\r", " ")


def cx_norm(u):
    cached = u.get("cached_input_tokens") or 0
    return {"input": max(0, (u.get("input_tokens") or 0) - cached), "output": u.get("output_tokens") or 0,
            "cache_read": cached, "cache_write": u.get("cache_write_input_tokens") or 0,
            "cache_write_1h": 0, "reasoning": u.get("reasoning_output_tokens") or 0}


def codex(path, root):
    rel = os.path.relpath(path, root)
    rows = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            if not line.endswith("\n"):
                break
            try:
                rows.append(json.loads(line))
            except ValueError:
                continue
    has_records = any(r.get("type") == "token_usage_record" for r in rows)
    meta = {}
    turn_model = {}   # turn_id -> (model, effort)
    last_ctx = ("unknown", None)
    cur_turn = None
    turns = {}
    reqs = {}
    tools = {}
    events = Counter()
    rate = {}
    first_ts = last_ts = None
    # When the latest step of the turn ended. Codex records no start time for a
    # request, so the end of the step before it stands in (§5.4).
    step_end = None
    # §16.17: the timed replies since the turn started or the last response
    # ended, as (tokens, ms). The next token_usage_record owns them.
    replies = []

    def empty_timing():
        return {"agent": None, "agent_end": None, "tool": None, "tool_end": None,
                "msg": None, "msg_end": None, "saw_vis": False,
                "first_reas": None, "first_reas_valid": False, "reas_dur": 0}

    def meta_ct_ms(p):
        m = p.get("internal_chat_message_metadata_passthrough")
        sec = num(m.get("create_time")) if isinstance(m, dict) else None
        return rnd(sec * 1000) if sec is not None and sec > 0 else None

    timing = empty_timing()
    for r in rows:
        t = r.get("type")
        p = r.get("payload") if isinstance(r.get("payload"), dict) else {}
        ts = ms(r.get("timestamp"))
        if ts is not None:
            first_ts = ts if first_ts is None else first_ts
            last_ts = ts
        is_step = (t in ("turn_context", "compacted")
                   or (t == "event_msg" and p.get("type") == "task_started")
                   or (t == "response_item" and p.get("type") == "message" and p.get("role") == "user")
                   or (t == "response_item" and p.get("type") in ("custom_tool_call_output", "function_call_output")))
        if is_step and ts is not None:
            step_end = ts
        if t == "session_meta":
            # A forked thread copies its parent's history, including the parent's
            # session_meta, after its own. The first one is this file's session.
            meta = meta or p
        elif t == "turn_context":
            last_ctx = (p.get("model") or "unknown", p.get("effort"))
            if p.get("turn_id"):
                turn_model[p["turn_id"]] = last_ctx
        elif t == "compacted":
            events["compaction"] += 1
        elif t == "token_usage_record":
            rid = p.get("response_id")
            mine, replies = replies, []
            tm, timing = timing, empty_timing()
            if rid and rid not in reqs:
                model = turn_model.get(p.get("turn_id"), last_ctx)[0]
                u = cx_norm(p.get("usage") or {})
                start = step_end if ts is not None and step_end is not None and step_end <= ts else None
                dur = ts - start if start is not None else None
                ttft = thinking = None
                first_cands = [x for x in (tm["agent"] if tm["agent"] is not None else tm["msg"], tm["tool"]) if x is not None]
                last_cands = [x for x in (tm["agent_end"] if tm["agent_end"] is not None else tm["msg_end"], tm["tool_end"]) if x is not None]
                first_vis = min(first_cands) if first_cands else None
                last_vis = max(last_cands) if last_cands else None
                if u["reasoning"] == 0:
                    if first_vis is not None and start is not None and start <= first_vis <= ts:
                        ttft = first_vis - start
                elif tm["first_reas_valid"]:
                    if start is not None and start <= tm["first_reas"] <= ts:
                        ttft = tm["first_reas"] - start
                    if tm["reas_dur"] > 0:
                        thinking = tm["reas_dur"]
                if mine:
                    gen = (sum(n for n, _ in mine), sum(d for _, d in mine))
                elif (u["reasoning"] == 0 and u["output"] >= 50 and first_vis is not None and last_vis is not None
                      and last_vis > first_vis and (start is None or first_vis >= start) and (ts is None or last_vis <= ts)):
                    gen = (u["output"] - 1, last_vis - first_vis)
                else:
                    gen = None
                reqs[rid] = dict(u, model=model, turn=p.get("turn_id"), duration_ms=dur, ttft_ms=ttft, thinking_ms=thinking, gen=gen)
                if ts is not None:
                    step_end = ts
        elif t == "event_msg":
            pt = p.get("type")
            if pt == "task_started":
                cur_turn = p.get("turn_id")
                replies = []
                timing = empty_timing()
                started = p.get("started_at")
                turns[cur_turn] = {"started_at": started * 1000 if isinstance(started, (int, float)) else ts,
                                   "ended": "open", "duration_ms": None, "ttft_ms": None}
            elif pt == "task_complete" and p.get("turn_id") in turns:
                turns[p["turn_id"]].update(ended="completed", duration_ms=p.get("duration_ms"), ttft_ms=p.get("time_to_first_token_ms"))
            elif pt == "turn_aborted":
                events["interrupt"] += 1
                if p.get("turn_id") in turns:
                    turns[p["turn_id"]].update(ended="interrupted", duration_ms=p.get("duration_ms"))
            elif pt == "item_completed":
                item = p.get("item") if isinstance(p.get("item"), dict) else {}
                it_type = item.get("type")
                n, t0, t1 = whole(p.get("content_token_count")), whole(p.get("started_at_ms")), whole(p.get("completed_at_ms"))
                if it_type == "AgentMessage":
                    timing["saw_vis"] = True
                    if t0 is not None and (timing["agent"] is None or t0 < timing["agent"]):
                        timing["agent"] = t0
                    if t1 is not None and (timing["agent_end"] is None or t1 > timing["agent_end"]):
                        timing["agent_end"] = t1
                    if n is not None and n >= 50 and t0 is not None and t1 is not None and t1 > t0:
                        replies.append((n - 1, t1 - t0))
                elif it_type == "Reasoning":
                    st = item.get("summary_text")
                    has_sum = isinstance(st, list) and any(isinstance(x, str) and x.strip() != "" for x in st)
                    timed = t0 is not None and t1 is not None and t1 > t0
                    if timing["first_reas"] is None:
                        timing["first_reas"] = t0 if t0 is not None else -1
                        timing["first_reas_valid"] = (not timing["saw_vis"]) and has_sum and timed
                    if timed:
                        timing["reas_dur"] += t1 - t0
            elif pt == "token_count":
                info = p.get("info")
                if not has_records and isinstance(info, dict) and isinstance(info.get("last_token_usage"), dict):
                    key = f'ord:{r.get("ordinal")}'
                    reqs[key] = dict(cx_norm(info["last_token_usage"]), model=turn_model.get(cur_turn, last_ctx)[0], turn=cur_turn,
                                     duration_ms=None, ttft_ms=None, thinking_ms=None, gen=None)
                rl = p.get("rate_limits")
                if isinstance(rl, dict):
                    for name in ("primary", "secondary"):
                        w = rl.get(name)
                        if isinstance(w, dict) and w.get("used_percent") is not None:
                            rate[name] = {"ts": ts, "used_percent": w.get("used_percent"), "window_minutes": w.get("window_minutes"),
                                          "resets_at": (w.get("resets_at") or 0) * 1000, "plan_type": rl.get("plan_type")}
        elif t == "response_item":
            pt = p.get("type")
            if pt in ("custom_tool_call", "function_call") and p.get("call_id") and p["call_id"] not in tools:
                timing["saw_vis"] = True
                ct = meta_ct_ms(p)
                if ct is not None and (timing["tool"] is None or ct < timing["tool"]):
                    timing["tool"] = ct
                if ts is not None and (timing["tool_end"] is None or ts > timing["tool_end"]):
                    timing["tool_end"] = ts
                name, kind = cx_tool(p.get("name") or "", p.get("namespace"))
                text = cx_input_text(p.get("input" if pt == "custom_tool_call" else "arguments"))
                cmd = cx_unescape_space(text) if kind == "exec" else ""
                tools[p["call_id"]] = {"name": name, "kind": kind, "ok": None, "result_chars": 0, "ts": ts, "duration_ms": None,
                                       "lines": cx_patch_lines(text) if kind == "edit" else None,
                                       "commit": bool(GIT_COMMIT_RE.search(cmd)), "pr": bool(PR_CREATE_RE.search(cmd))}
            elif pt == "message" and p.get("role") == "assistant":
                timing["saw_vis"] = True
                ct = meta_ct_ms(p)
                if ct is not None and (timing["msg"] is None or ct < timing["msg"]):
                    timing["msg"] = ct
                if ts is not None and (timing["msg_end"] is None or ts > timing["msg_end"]):
                    timing["msg_end"] = ts
            elif pt in ("custom_tool_call_output", "function_call_output") and p.get("call_id") in tools:
                out = p.get("output")
                text = out if isinstance(out, str) else "\n".join(str(x.get("text", "")) for x in (out or []) if isinstance(x, dict))
                m = EXIT_RE.search(text)
                tc = tools[p["call_id"]]
                tc["result_chars"] = len(text)
                if ts is not None and tc["ts"] and tc["duration_ms"] is None:
                    tc["duration_ms"] = max(ts - tc["ts"], 0)
                if m:
                    tc["ok"] = (m.group(1) or m.group(2)) == "0"

    src = meta.get("source")
    parent = ""
    if isinstance(src, dict) and "subagent" in src:
        origin = "subagent"
        spawn = (src.get("subagent") or {}).get("thread_spawn") or {}
        if spawn.get("parent_thread_id"):
            parent = "codex:" + spawn["parent_thread_id"]
    else:
        origin = "human" if meta.get("originator") in CX_HUMAN else "automation"

    by = defaultdict(tok)
    for r in reqs.values():
        for k in tok():
            by[r["model"]][k] += r[k]
    tl = list(turns.values())
    return rel, {
        "agent": "codex", "session_id": "codex:" + str(meta.get("id")), "parent_id": parent,
        "cwd": meta.get("cwd"), "client": meta.get("originator"), "cli_version": meta.get("cli_version"),
        "origin": origin, "started_at": first_ts, "last_at": last_ts,
        "requests": {"message": len(reqs), "advisor": 0, "error": 0},
        "request_duration_ms_sum": sum(r["duration_ms"] or 0 for r in reqs.values()),
        "requests_with_duration": sum(1 for r in reqs.values() if r["duration_ms"] is not None),
        "requests_with_ttft": sum(1 for r in reqs.values() if r["ttft_ms"] is not None),
        "requests_with_thinking": sum(1 for r in reqs.values() if r["thinking_ms"] is not None),
        **gen_summary([r["gen"] for r in reqs.values() if r["gen"] is not None]),
        "tokens": dict(sorted(by.items())),
        "turns": {"count": len(tl), **{k: sum(1 for t in tl if t["ended"] == k) for k in ("completed", "interrupted", "open")},
                  "duration_ms_sum": sum(t["duration_ms"] or 0 for t in tl),
                  "ttft_ms_sum": sum(t["ttft_ms"] or 0 for t in tl), "with_ttft": sum(1 for t in tl if t["ttft_ms"] is not None)},
        "tool_calls": {"count": len(tools), "ok": sum(1 for t in tools.values() if t["ok"] is True),
                       "failed": sum(1 for t in tools.values() if t["ok"] is False),
                       "unknown": sum(1 for t in tools.values() if t["ok"] is None),
                       "result_chars_sum": sum(t["result_chars"] for t in tools.values()),
                       "duration_ms_sum": sum(t["duration_ms"] or 0 for t in tools.values()),
                       "with_duration": sum(1 for t in tools.values() if t["duration_ms"] is not None),
                       "by_kind": dict(sorted(Counter(t["kind"] for t in tools.values()).items())),
                       "names": dict(sorted(Counter(t["name"] for t in tools.values()).items())),
                       **lines_summary(tools)},
        "events": dict(sorted(events.items())),
        "rate_limits": dict(sorted(rate.items())),
    }


def main():
    root = sys.argv[1] if len(sys.argv) > 1 else "testdata"
    out = {}
    for path in sorted(glob.glob(os.path.join(root, "claude-code", "**", "*.jsonl"), recursive=True)):
        k, v = claude(path, root)
        out[k] = v
    for path in sorted(glob.glob(os.path.join(root, "codex", "**", "*.jsonl"), recursive=True)):
        k, v = codex(path, root)
        out[k] = v
    json.dump(out, sys.stdout, indent=1, sort_keys=False)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
