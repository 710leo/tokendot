#!/usr/bin/env python3
"""Turn real session files into fixtures that are safe to commit.

Everything is denied by default: a string survives only if its key is on an
allowlist (record types, model names, enums, timestamps). Prompts, responses,
tool inputs and outputs, paths, titles and branch names are replaced by short
runs of "x". Identifiers are replaced by salted hashes, consistently across
files, so links between records still work.

Usage:
    redact.py claude <session.jsonl> <out_root>   # also takes its subagents/
    redact.py codex  <rollout.jsonl> <out_root> [--lines A:B] [--drop-usage-records]

The salt is random per run unless TOKENDOT_FIXTURE_SALT is set.
"""
import hashlib
import json
import os
import re
import sys

SALT = os.environ.get("TOKENDOT_FIXTURE_SALT") or os.urandom(16).hex()
MASK_LEN = 24

UUID_RE = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
PREFIX_RE = re.compile(r"^([a-z]{2,10}_)")
INTERRUPT = "[Request interrupted by user"


def h(s):
    return hashlib.sha256((SALT + ":" + str(s)).encode()).hexdigest()


def pid(s):
    """Pseudonymize an identifier, keeping its shape."""
    if not isinstance(s, str) or not s:
        return s
    x = h(s)
    if UUID_RE.match(s):
        return f"{x[:8]}-{x[8:12]}-{x[12:16]}-{x[16:20]}-{x[20:32]}"
    m = PREFIX_RE.match(s)
    if m:
        return m.group(1) + x[:24]
    return x[: max(8, min(len(s), 32))]


def mask(s):
    return "x" * min(len(s), MASK_LEN)


_cwds = {}


def fake_cwd(s):
    if not isinstance(s, str) or not s:
        return s
    if s not in _cwds:
        _cwds[s] = f"/home/dev/work/project-{len(_cwds) + 1}"
    return _cwds[s]


# ---------------------------------------------------------------- Claude Code

CC_ID_KEYS = {
    "uuid", "parentUuid", "logicalParentUuid", "sessionId", "session_id", "requestId",
    "requestRef", "id", "tool_use_id", "promptId", "messageId", "leafUuid",
    "sourceToolAssistantUUID", "toolUseID", "toolUseId", "snapshotMessageId",
    "commandUuid", "deliveryId", "agentId", "hash", "shapeHash", "requestDigest",
    "parentToolUseID", "parent_tool_use_id",
}
CC_SAFE = {
    "type", "subtype", "role", "model", "stop_reason", "service_tier", "speed",
    "entrypoint", "userType", "version", "permissionMode", "mode", "kind",
    "promptSource", "querySource", "error", "operation", "trigger", "inference_geo",
    "level", "requestedModel", "timestamp", "effort", "perTurnEffort", "thinkingDisplay",
    "rateLimitType", "status", "overageStatus", "overageDisabledReason", "decision",
    "reasonType",
}
SAFE_VALUE_RE = re.compile(r"^[A-Za-z0-9_.:<>\- ]{1,64}$")
CC_DROP = {
    "wireToolInputs", "toolUseResult", "snapshot", "base", "tail", "keep", "cacheControl",
    "shape", "rendered", "hookInfos", "hookErrors", "hookAdditionalContext", "backup",
    "trackingPath", "diagnostics", "input_transformations", "context_management",
    "container", "signature", "caller", "upgradePaths", "preservedSegment",
    "preCompactDiscoveredTools",
}
CC_TOOLS = {
    "Bash", "Read", "Write", "Edit", "Grep", "Glob", "WebFetch", "WebSearch", "Agent",
    "Task", "NotebookEdit", "TodoWrite", "Skill", "ToolSearch", "AskUserQuestion",
    "advisor", "ExitPlanMode", "EnterPlanMode", "SendMessage", "Artifact", "Monitor",
}
KEY_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_.\-]{0,47}$")
# Some maps are keyed by an identifier (wireIngestContext is keyed by tool use ID).
ID_KEY_RE = re.compile(r"^[a-z]{2,10}_(?=[A-Za-z]*\d)[A-Za-z0-9]{16,}$")


def tool_name(n):
    if not isinstance(n, str):
        return n
    if n.startswith("mcp__"):
        return "mcp__server__tool"
    return n if n in CC_TOOLS else "CustomTool"


def cc_text(s):
    """Prompt or response text. Only the interrupt marker survives."""
    if isinstance(s, str) and s.startswith(INTERRUPT):
        end = s.find("]")
        return s[: end + 1] if end > 0 else INTERRUPT + "]"
    return mask(s) if isinstance(s, str) else s


def cc_value(key, v, depth=0):
    if key in CC_DROP:
        return None
    if isinstance(v, bool) or v is None or isinstance(v, (int, float)):
        return v
    if isinstance(v, str):
        if key in CC_ID_KEYS:
            return pid(v)
        if key == "cwd":
            return fake_cwd(v)
        if key == "gitBranch":
            return "main"
        if key == "name":
            return tool_name(v)
        if key in CC_SAFE and SAFE_VALUE_RE.match(v):
            return v
        return mask(v)
    if isinstance(v, list):
        return [cc_value(key, x, depth + 1) for x in v[:40]]
    if isinstance(v, dict):
        out = {}
        for i, (k, x) in enumerate(v.items()):
            if k in CC_DROP:
                continue
            if ID_KEY_RE.match(k) or UUID_RE.match(k):
                kk = pid(k)
            else:
                kk = k if KEY_RE.match(k) else f"k{i}"
            if kk == "input" and isinstance(x, dict):
                out[kk] = {a: mask(str(b)) for a, b in list(x.items())[:8] if KEY_RE.match(a)}
            elif kk in ("text", "thinking", "content") and isinstance(x, str):
                out[kk] = cc_text(x)
            else:
                out[kk] = cc_value(kk, x, depth + 1)
        return out
    return None


def cc_line(d):
    t = d.get("type")
    if t in ("api-request-blob", "api-request-shape"):
        return {"type": t, "sessionId": pid(d.get("sessionId"))}
    if t == "api-request":
        return {
            "type": t, "sessionId": pid(d.get("sessionId")), "id": pid(d.get("id")),
            "timestamp": d.get("timestamp"), "version": d.get("version"),
            "querySource": d.get("querySource"),
            "params": {"model": (d.get("params") or {}).get("model")},
        }
    if t == "attachment":
        a = d.get("attachment")
        d = dict(d)
        d["attachment"] = {"type": a.get("type")} if isinstance(a, dict) else None
        out = cc_value("", d)
        out["attachment"] = d["attachment"]
        return out
    if t == "ai-title":
        return {"type": t, "aiTitle": "Session title", "sessionId": pid(d.get("sessionId"))}
    if t == "cost-state":
        out = cc_value("", {k: v for k, v in d.items() if k != "modelUsage"})
        out["modelUsage"] = d.get("modelUsage")  # model names and numbers only
        return out
    return cc_value("", d)


def cc_file(src, dst):
    n = 0
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    with open(src, encoding="utf-8", errors="replace") as f, open(dst, "w", encoding="utf-8") as o:
        for line in f:
            if not line.endswith("\n"):
                break
            try:
                d = json.loads(line)
            except ValueError:
                continue
            if not isinstance(d, dict):
                continue
            o.write(json.dumps(cc_line(d), ensure_ascii=True, separators=(",", ":")) + "\n")
            n += 1
    return n


def claude(src, out_root):
    sid = os.path.basename(src)[:-6]
    # Session files carry the cwd on most records; use the first one for the directory name.
    cwd = None
    with open(src, encoding="utf-8", errors="replace") as f:
        for line in f:
            m = re.search(r'"cwd":"([^"]+)"', line)
            if m:
                cwd = m.group(1)
                break
    proj = fake_cwd(cwd or "/unknown").replace("/", "-")
    base = os.path.join(out_root, "projects", proj)
    out = os.path.join(base, pid(sid) + ".jsonl")
    print(out, cc_file(src, out), "lines")
    sub = os.path.join(src[:-6], "subagents")
    if os.path.isdir(sub):
        for name in sorted(os.listdir(sub)):
            stem, ext = os.path.splitext(name)
            if name.endswith(".meta.json"):
                stem = name[: -len(".meta.json")]
            new = "agent-" + pid(stem)[:17]
            dst_dir = os.path.join(base, pid(sid), "subagents")
            if name.endswith(".jsonl"):
                print(os.path.join(dst_dir, new + ".jsonl"), cc_file(os.path.join(sub, name), os.path.join(dst_dir, new + ".jsonl")), "lines")
            elif name.endswith(".meta.json"):
                m = json.load(open(os.path.join(sub, name)))
                keep = {
                    "agentType": m.get("agentType") if m.get("isBuiltIn") else "custom",
                    "isBuiltIn": m.get("isBuiltIn"), "model": m.get("model"),
                    "spawnDepth": m.get("spawnDepth"), "requestShape": m.get("requestShape"),
                    "finished": m.get("finished"), "description": mask(str(m.get("description", ""))),
                    "toolUseId": pid(m.get("toolUseId")),
                }
                os.makedirs(dst_dir, exist_ok=True)
                json.dump(keep, open(os.path.join(dst_dir, new + ".meta.json"), "w"))


# ---------------------------------------------------------------------- Codex

CX_ORIGINATORS = {"codex-tui", "codex_exec", "Codex Desktop", "codex_vscode", "codex_cli_rs"}
CX_TOOLS = {"exec", "js", "sleep", "wait", "shell", "apply_patch", "update_plan", "exec_command", "view_image"}
CX_SAFE = {"plan_type", "limit_id", "type", "reason", "collaboration_mode_kind", "rate_limit_reached_type"}
EXIT_RE = re.compile(r'(?i)\bexit(?:ed with)? code:?\s*(-?\d+)|"exit_code\\?"\s*:\s*(-?\d+)')
HEAD_RE = re.compile(r"^(Script completed|Script running with cell ID \S+|Wall time:? [0-9.]+ seconds|Sleep completed.*|Output:)\s*$", re.M)


def numeric(v):
    """Keep numbers, booleans, nulls and a few enum strings; drop the rest."""
    if isinstance(v, bool) or v is None or isinstance(v, (int, float)):
        return v
    if isinstance(v, dict):
        out = {}
        for k, x in v.items():
            if isinstance(x, str):
                if k in CX_SAFE:
                    out[k] = x
            else:
                out[k] = numeric(x)
        return out
    if isinstance(v, list):
        return [numeric(x) for x in v]
    return None


def cx_output(out):
    if isinstance(out, list):
        text = "\n".join(str(x.get("text", "")) for x in out if isinstance(x, dict))
    else:
        text = str(out) if out is not None else ""
    heads = [m.group(1) for m in HEAD_RE.finditer(text[:400])][:3]
    m = EXIT_RE.search(text)
    body = []
    if m:
        body.append("Exit code: " + (m.group(1) or m.group(2)))
    body.append("x" * min(len(text), 40))
    head_text = "\n".join(heads) + ("\n" if heads else "")
    if isinstance(out, list):
        return [{"type": "input_text", "text": head_text}, {"type": "input_text", "text": "\n".join(body)}]
    return head_text + "\n".join(body)


def cx_source(src):
    if isinstance(src, str):
        return src
    if isinstance(src, dict) and "subagent" in src:
        sub = src["subagent"]
        spawn = sub.get("thread_spawn") if isinstance(sub, dict) else None
        if isinstance(spawn, dict):
            return {"subagent": {"thread_spawn": {
                "parent_thread_id": pid(spawn.get("parent_thread_id")),
                "depth": spawn.get("depth"),
            }}}
        return {"subagent": {}}
    return None


def cx_line(d):
    t = d.get("type")
    p = d.get("payload") if isinstance(d.get("payload"), dict) else {}
    out = {"timestamp": d.get("timestamp"), "ordinal": d.get("ordinal"), "type": t}
    ids = {k: pid(p[k]) for k in ("turn_id", "root_turn_id", "thread_id", "session_id", "response_id", "call_id") if isinstance(p.get(k), str)}
    if t == "session_meta":
        org = p.get("originator")
        out["payload"] = {
            "id": pid(p.get("id")), "session_id": pid(p.get("session_id")), "timestamp": p.get("timestamp"),
            "cwd": fake_cwd(p.get("cwd")), "originator": org if org in CX_ORIGINATORS else "custom-client",
            "source": cx_source(p.get("source")), "cli_version": p.get("cli_version"),
            "model_provider": p.get("model_provider"),
        }
    elif t == "turn_context":
        out["payload"] = dict(ids, cwd=fake_cwd(p.get("cwd")), approval_policy=p.get("approval_policy"),
                              model=p.get("model"), effort=p.get("effort"))
    elif t == "token_usage_record":
        out["payload"] = dict(ids, usage=numeric(p.get("usage")), turn_token_usage=numeric(p.get("turn_token_usage")),
                              thread_token_usage=numeric(p.get("thread_token_usage")))
    elif t == "event_msg":
        pt = p.get("type")
        if pt == "token_count":
            out["payload"] = {"type": pt, "info": numeric(p.get("info")), "rate_limits": numeric(p.get("rate_limits"))}
        elif pt in ("task_started", "task_complete", "turn_aborted"):
            body = numeric({k: v for k, v in p.items() if k not in ("turn_attribution",)})
            body.update(ids)
            body["type"] = pt
            if pt == "task_complete":
                body["last_agent_message"] = mask(str(p.get("last_agent_message") or ""))
            out["payload"] = body
        else:
            out["payload"] = {"type": pt}
    elif t == "response_item":
        pt = p.get("type")
        body = {"type": pt}
        if isinstance(p.get("id"), str):
            body["id"] = pid(p["id"])
        if pt == "message":
            body["role"] = p.get("role")
            body["content"] = [{"type": c.get("type"), "text": mask(str(c.get("text", "")))}
                               for c in (p.get("content") or [])[:4] if isinstance(c, dict)]
        elif pt in ("custom_tool_call", "function_call"):
            name = p.get("name")
            body.update(status=p.get("status"), call_id=ids.get("call_id"),
                        name=name if name in CX_TOOLS else "custom_tool")
            ns = p.get("namespace")
            if isinstance(ns, str):
                body["namespace"] = "mcp__server" if ns.startswith("mcp__") else "functions"
            key = "input" if pt == "custom_tool_call" else "arguments"
            body[key] = mask(str(p.get(key) or ""))
        elif pt in ("custom_tool_call_output", "function_call_output"):
            body.update(call_id=ids.get("call_id"), output=cx_output(p.get("output")))
        out["payload"] = body
    elif t == "compacted":
        out["payload"] = {"message": "", "replacement_history": []}
    else:
        out["payload"] = {}
    return out


def codex(src, out_root, lines=None, drop_usage=False):
    name = os.path.basename(src)
    m = re.match(r"(rollout-[0-9T\-]+)-([0-9a-f\-]{36})(\.jsonl)$", name)
    new = f"{m.group(1)}-{pid(m.group(2))}{m.group(3)}" if m else name
    if drop_usage:
        new = new.replace(".jsonl", "-legacy.jsonl")
    parts = os.path.dirname(src).split(os.sep)[-3:]
    dst = os.path.join(out_root, "sessions", *parts, new)
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    n = 0
    with open(src, encoding="utf-8", errors="replace") as f, open(dst, "w", encoding="utf-8") as o:
        for i, line in enumerate(f):
            if not line.endswith("\n"):
                break
            if lines and i > 0 and not (lines[0] <= i < lines[1]):
                continue  # line 0 is session_meta and is always kept
            try:
                d = json.loads(line)
            except ValueError:
                continue
            if drop_usage and d.get("type") == "token_usage_record":
                continue
            o.write(json.dumps(cx_line(d), ensure_ascii=True, separators=(",", ":")) + "\n")
            n += 1
    print(dst, n, "lines")


def main():
    args = sys.argv[1:]
    if len(args) < 3:
        sys.exit(__doc__)
    kind, src, out_root = args[:3]
    if kind == "claude":
        claude(src, out_root)
    elif kind == "codex":
        lines = None
        if "--lines" in args:
            a, b = args[args.index("--lines") + 1].split(":")
            lines = (int(a), int(b))
        codex(src, out_root, lines, "--drop-usage-records" in args)
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main()
