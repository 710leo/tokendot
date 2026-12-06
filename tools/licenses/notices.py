#!/usr/bin/env python3
"""Writes THIRD_PARTY_NOTICES: the licenses of the third-party code that
TokenDot's installers contain.

It lists the Go modules compiled into the core, the Rust crates compiled into
the desktop shell and the npm packages bundled into the web interface, for
every platform TokenDot ships for, with the full license texts. Licenses that
need a closer look are reported on stderr; the file is written either way.

Usage: notices.py [output]   (default: THIRD_PARTY_NOTICES at the repo root)
Run it as `make notices`. See README.md in this directory.
"""
import json
import os
import re
import subprocess
import sys
import tempfile
import textwrap
from pathlib import Path

# Pinned tool versions. A new version can change the output, so bump them on
# purpose and review the diff.
CARGO_ABOUT = "0.9.3"
LICENSECLASSIFIER = "v2.0.0"  # github.com/google/licenseclassifier/v2
PNPM_MAJOR = "11"  # the project's package manager, not installed here

ROOT = Path(__file__).resolve().parent.parent.parent
HERE = Path(__file__).resolve().parent

GO_TARGETS = [(goos, goarch) for goos in ("darwin", "linux", "windows") for goarch in ("amd64", "arm64")]
# The Rust targets are listed in about.toml.

# Licenses that need nothing beyond keeping their notice. Any other license,
# and any text that cannot be identified, is reported for review.
PERMISSIVE = {
    "0BSD", "Apache-2.0", "Apache-2.0 WITH LLVM-exception", "BSD-2-Clause", "BSD-3-Clause",
    "BSL-1.0", "CC0-1.0", "ISC", "MIT", "MIT-0", "Unicode-3.0", "Unicode-DFS-2016",
    "Unlicense", "Zlib",
}

# License files found at a component's root and left out on purpose.
SKIP_FILES = {
    # Attribution for the project's logo image, which is not compiled in.
    ("modernc.org/memory", "LICENSE-LOGO"),
}

# The classifier's names that are not SPDX identifiers.
CLASSIFIER_NAMES = {"Apache-with-LLVM-Exception": "Apache-2.0 WITH LLVM-exception"}

LICENSE_FILE = re.compile(r"(?i)^(licen[cs]e|copying|notice|unlicense)([-._ ].*)?$")
NOT_TEXT = {".go", ".rs", ".js", ".mjs", ".cjs", ".ts", ".json", ".html", ".css", ".py", ".sh",
            ".toml", ".yml", ".yaml", ".png", ".jpg", ".svg", ".gif"}
# Placeholders left in a license's standard text, as cargo-about uses it when
# a crate ships no file for its license.
PLACEHOLDER = re.compile(r"(?i)<(year|owner|copyright holders?|organization)>")

SECTIONS = {
    "go": "Go modules compiled into the TokenDot core",
    "rust": "Rust crates compiled into the desktop app",
    "npm": "npm packages bundled into the web interface",
}


def log(msg):
    print(f"notices: {msg}", file=sys.stderr)


def run(cmd, cwd=ROOT, env=None, capture=True):
    full_env = dict(os.environ)
    for k in ("GOOS", "GOARCH", "GOFLAGS"):
        full_env.pop(k, None)
    full_env.update(env or {})
    r = subprocess.run(cmd, cwd=cwd, env=full_env, text=True,
                       stdout=subprocess.PIPE if capture else None,
                       stderr=subprocess.PIPE if capture else None)
    if r.returncode != 0:
        if capture:
            sys.stderr.write(r.stdout or "")
            sys.stderr.write(r.stderr or "")
        sys.exit(f"notices: {' '.join(cmd)} failed")
    return r.stdout


def clean(text):
    """The text as printed: LF line ends, no trailing spaces or blank edges."""
    text = text.replace(chr(0xFEFF), "").replace("\r\n", "\n").replace("\r", "\n").replace("\f", "")
    lines = [line.rstrip() for line in text.split("\n")]
    return "\n".join(lines).strip("\n")


def key(text):
    """Texts that differ only in whitespace or line wrapping are the same text."""
    return " ".join(text.split())


def natural(s):
    return [(0, int(p), "") if p.isdigit() else (1, 0, p.lower()) for p in re.split(r"(\d+)", s) if p]


def license_files(directory, owner):
    """License files at the root of a module, package or crate, in name order."""
    found = []
    for entry in sorted(os.listdir(directory)):
        path = Path(directory) / entry
        if not path.is_file() or not LICENSE_FILE.match(entry):
            continue
        if path.suffix.lower() in NOT_TEXT or (owner, entry) in SKIP_FILES:
            continue
        found.append((entry, clean(path.read_text(encoding="utf-8", errors="replace"))))
    # The main license first: LICENSE, then LICENSE.md and the like.
    found.sort(key=lambda f: (not re.fullmatch(r"(?i)(licen[cs]e|copying)(\.(md|txt))?", f[0]), f[0]))
    return found


class Component:
    def __init__(self, section, name, version, license=None):
        self.section = section
        self.name = name
        self.version = version
        self.license = license  # declared SPDX expression; None until identified
        self.texts = []  # [(text, hint)]: hint is a license id from another tool
        self.extra = []  # unused license files of a crate, see resolve_standard
        self.standard = set()  # keys of standard texts shown for want of a file
        self.problems = []

    def label(self):
        return f"{self.name} {self.version}"

    def sort_key(self):
        return (list(SECTIONS).index(self.section), self.name != "Go standard library",
                natural(self.name), natural(self.version))


# Go

def go_components():
    # CGO_ENABLED=0 as in the release build (desktop/scripts/prepare-sidecar.sh).
    tmpl = ("{{with .Module}}{{if not .Main}}{{.Path}}\t"
            "{{if .Replace}}{{.Replace.Version}}\t{{.Replace.Dir}}{{else}}{{.Version}}\t{{.Dir}}{{end}}"
            "{{end}}{{end}}")
    modules = {}
    for goos, goarch in GO_TARGETS:
        out = run(["go", "list", "-deps", "-f", tmpl, "./cmd/tokendot"],
                  env={"GOOS": goos, "GOARCH": goarch, "CGO_ENABLED": "0"})
        for line in out.splitlines():
            if line.strip():
                path, version, directory = line.split("\t")
                modules[path] = (version, directory)

    comps = []
    std = Component("go", "Go standard library", go_version() + " or later")
    goroot = Path(run(["go", "env", "GOROOT"]).strip())
    std.texts.append((clean((goroot / "LICENSE").read_text(encoding="utf-8")), None))
    comps.append(std)
    for path, (version, directory) in modules.items():
        c = Component("go", path, version)
        for _, text in license_files(directory, path):
            c.texts.append((text, None))
        if not c.texts:
            c.problems.append("no license file in the module")
        comps.append(c)
    return comps


def go_version():
    for line in (ROOT / "go.mod").read_text().splitlines():
        if line.startswith("go "):
            return line.split()[1]
    sys.exit("notices: no go directive in go.mod")


# Rust

def rust_components(cargo_about):
    with tempfile.TemporaryDirectory(prefix="tokendot-notices-") as tmp:
        out = Path(tmp) / "about.json"
        run([str(cargo_about), "generate", "--format", "json", "--locked",
             "-c", str(HERE / "about.toml"),
             "-m", str(ROOT / "desktop" / "src-tauri" / "Cargo.toml"),
             "-o", str(out)])
        data = json.loads(out.read_text())

    texts = {}
    for lic in data["licenses"]:
        for used in lic["used_by"]:
            texts.setdefault(used["crate"]["id"], []).append((clean(lic["text"]), lic["id"]))

    comps = []
    for entry in data["crates"]:
        pkg = entry["package"]
        if pkg["source"] is None:
            continue  # the shell itself
        c = Component("rust", pkg["name"], pkg["version"], " ".join(entry["license"].split()))
        c.texts = texts.get(pkg["id"], [])
        files = license_files(Path(pkg["manifest_path"]).parent, pkg["name"])
        if any(PLACEHOLDER.search(t) for t, _ in c.texts):
            # cargo-about found no file for one of the crate's licenses and used
            # its standard text. Keep the crate's other license files at hand
            # for resolve_standard.
            used = {key(t) for t, _ in c.texts}
            c.extra = [(t, None) for _, t in files if key(t) not in used]
        elif not files and c.texts:
            # A standard text without placeholders, such as Apache-2.0's.
            hints = ", ".join(sorted({h for _, h in c.texts}))
            c.problems.append(f"no license file in the crate; the standard text of {hints} is shown")
        if not c.texts:
            c.problems.append("no license text found")
        comps.append(c)
    return comps


def resolve_standard(c, ids):
    """Replaces the standard texts cargo-about used for a crate with the
    crate's own other license files, if those cover its license expression;
    otherwise keeps them and reports the crate."""
    standard = [t for t in c.texts if t[1] and PLACEHOLDER.search(t[0])]
    if not standard:
        return
    kept = [t for t in c.texts if t not in standard]
    extra = [t for t in c.extra if ids[key(t[0])]]
    have = {h for _, h in kept if h} | {i for t, _ in extra for i in ids[key(t)]}
    if extra and satisfies(c.license, have):
        c.texts = kept + extra
    else:
        c.standard = {key(t) for t, _ in standard}
        missing = ", ".join(sorted({h for _, h in standard}))
        c.problems.append(f"no {missing} license file in the crate; the standard text is shown")


# npm

def npm_components():
    web = ROOT / "web"
    # Asked in web/, where packageManager names the version corepack runs.
    version = run(["pnpm", "--version"], cwd=web).strip()
    if version.split(".")[0] != PNPM_MAJOR:
        sys.exit(f"notices: pnpm {PNPM_MAJOR} is required, found {version}")
    run(["pnpm", "install", "--frozen-lockfile"], cwd=web)
    data = json.loads(run(["pnpm", "licenses", "list", "--prod", "--json"], cwd=web) or "{}")

    comps = []
    for group in data.values():
        for pkg in group:
            if len(pkg["versions"]) != len(pkg["paths"]):
                sys.exit(f"notices: pnpm reported {pkg['name']} with unmatched versions and paths")
            for version, directory in zip(pkg["versions"], pkg["paths"]):
                declared = pkg.get("license")
                c = Component("npm", pkg["name"], version, declared if declared and declared != "Unknown" else None)
                for _, text in license_files(directory, pkg["name"]):
                    c.texts.append((text, None))
                if not c.texts:
                    c.problems.append("no license file in the package")
                comps.append(c)
    return comps


# Tools

def tool_dir():
    base = os.environ.get("XDG_CACHE_HOME") or str(Path.home() / ".cache")
    return Path(base) / "tokendot" / "tools"


def cargo_about_tool():
    root = tool_dir() / f"cargo-about-{CARGO_ABOUT}"
    exe = root / "bin" / "cargo-about"
    if not exe.exists():
        log(f"installing cargo-about {CARGO_ABOUT} into {root}")
        run(["cargo", "install", "--locked", "--quiet", "--features", "cli", "--version", CARGO_ABOUT,
             "--root", str(root), "cargo-about"], capture=False)
    return exe


def identify_license_tool():
    bindir = tool_dir() / f"licenseclassifier-{LICENSECLASSIFIER}"
    exe = bindir / "identify_license"
    if not exe.exists():
        log(f"installing identify_license {LICENSECLASSIFIER} into {bindir}")
        run(["go", "install", f"github.com/google/licenseclassifier/v2/tools/identify_license@{LICENSECLASSIFIER}"],
            env={"GOBIN": str(bindir)})
    return exe


def classify(tool, texts):
    """Maps each text's key to the sorted license ids found in it."""
    keys = sorted(texts)
    found = {k: set() for k in keys}
    with tempfile.TemporaryDirectory(prefix="tokendot-notices-") as tmp:
        files = {}
        for i, k in enumerate(keys):
            name = Path(tmp) / "texts" / f"{i:05d}.txt"
            name.parent.mkdir(exist_ok=True)
            name.write_text(texts[k] + "\n")
            files[name.name] = k
        out = Path(tmp) / "result.json"
        r = subprocess.run([str(tool), "-json", str(out), str(Path(tmp) / "texts")],
                           text=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        if r.returncode != 0 and "Couldn't classify" not in r.stderr:
            sys.stderr.write(r.stderr)
            sys.exit("notices: identify_license failed")
        if out.exists():
            for f in json.loads(out.read_text()):
                for c in f["Classifications"] or []:
                    if c["Name"] != "Copyright":
                        found[files[Path(f["Filepath"]).name]].add(CLASSIFIER_NAMES.get(c["Name"], c["Name"]))
    return {k: sorted(v) for k, v in found.items()}


# SPDX expressions

def satisfies(expr, allowed):
    """Whether the SPDX expression can be met using only licenses in allowed."""
    tokens = re.findall(r"\(|\)|[^\s()]+", expr.replace("/", " OR "))
    pos = 0

    def peek():
        return tokens[pos].upper() if pos < len(tokens) else None

    def atom():
        nonlocal pos
        if peek() == "(":
            pos += 1
            v = any_of()
            pos += 1  # ")"
            return v
        name = tokens[pos]
        pos += 1
        if peek() == "WITH":
            name += " WITH " + tokens[pos + 1]
            pos += 2
        return name.removesuffix("+") in allowed

    def all_of():
        nonlocal pos
        v = atom()
        while peek() == "AND":
            pos += 1
            v = atom() and v
        return v

    def any_of():
        nonlocal pos
        v = all_of()
        while peek() == "OR":
            pos += 1
            v = all_of() or v
        return v

    try:
        return any_of() and pos == len(tokens)
    except IndexError:
        return False


# Output

def render(comps, groups):
    out = []
    w = out.append
    w("TokenDot third-party notices")
    w("============================")
    w("")
    w(textwrap.fill(
        "TokenDot's installers contain the third-party software listed below, for every platform "
        "TokenDot is built for. Each entry gives the component's name, version and license, and the "
        "numbers of its license texts, which follow the list. Identical texts are printed once. "
        "TokenDot's own license is in LICENSE, and the origin of its built-in price list in NOTICE.", 80))
    w("")
    w("This file is generated by `make notices` (tools/licenses). Do not edit it by hand.")
    for section, title in SECTIONS.items():
        rows = [c for c in comps if c.section == section]
        if not rows:
            continue
        w("")
        w("")
        w(title)
        w("-" * len(title))
        w("")
        name_w = max(len(c.name) for c in rows)
        ver_w = max(len(c.version) for c in rows)
        lic_w = max(len(c.license) for c in rows)
        for c in rows:
            refs = " ".join(f"[{n}]" for n in c.refs)
            w(f"{c.name:<{name_w}}  {c.version:<{ver_w}}  {c.license:<{lic_w}}  {refs}".rstrip())
    w("")
    w("")
    w("License texts")
    w("=============")
    for n, g in enumerate(groups, 1):
        w("")
        w("-" * 80)
        w(f"[{n}] {g['label']}")
        w(textwrap.fill("Used by: " + ", ".join(c.label() for c in g["users"]), 80,
                        break_long_words=False, break_on_hyphens=False))
        if g["standard"]:
            w(textwrap.fill("These components ship no license file; this is the standard text of the "
                            "license they declare.", 80))
        w("-" * 80)
        w("")
        w(g["text"])
    return "\n".join(out) + "\n"


def main():
    target = Path(sys.argv[1]) if len(sys.argv) > 1 else ROOT / "THIRD_PARTY_NOTICES"
    identify = identify_license_tool()
    cargo_about = cargo_about_tool()

    comps = go_components() + rust_components(cargo_about) + npm_components()
    comps.sort(key=Component.sort_key)

    texts = {}
    for c in comps:
        for text, _ in c.texts + c.extra:
            texts.setdefault(key(text), text)
    ids = classify(identify, texts)
    for c in comps:
        resolve_standard(c, ids)

    # Group identical texts. The printed copy comes from the first component
    # that uses it, so it does not depend on the order the tools listed them.
    groups = {}
    for c in comps:
        for text, hint in c.texts:
            k = key(text)
            g = groups.setdefault(k, {"text": text, "users": [], "hints": set(), "standard": False})
            if c not in g["users"]:
                g["users"].append(c)
            if hint:
                g["hints"].add(hint)
            g["standard"] = g["standard"] or k in c.standard
    for k, g in groups.items():
        g["ids"] = ids[k]
        # cargo-about's id comes first: its license list is newer than the
        # classifier's (it knows Unicode-3.0, for one). The classifier wins
        # where it also sees an exception, such as Apache-2.0 WITH LLVM-exception.
        hints = sorted(g["hints"])
        refined = ids[k] and all(any(i.startswith(h + " WITH ") for h in hints) for i in ids[k])
        g["label"] = ", ".join(ids[k] if refined or not hints else hints) or "license not identified"
    ordered = sorted(groups.values(), key=lambda g: (g["label"].lower(), g["users"][0].sort_key(), g["text"]))
    number = {id(g): n for n, g in enumerate(ordered, 1)}

    for c in comps:
        keys = []
        for text, _ in c.texts:
            if key(text) not in keys:
                keys.append(key(text))
        c.refs = sorted(number[id(groups[k])] for k in keys)
        if c.license is None:
            # Go modules declare nothing: use what the main license file contains.
            main_ids = groups[keys[0]]["ids"] if keys else []
            c.license = " AND ".join(main_ids) if main_ids else "unknown"
        if not satisfies(c.license, PERMISSIVE):
            c.problems.append(f"license {c.license} is not on the permissive list")
        for k in keys:
            if not groups[k]["ids"] and not groups[k]["hints"]:
                c.problems.append(f"license text [{number[id(groups[k])]}] could not be identified")

    output = render(comps, ordered)
    for local in {str(ROOT), str(Path.home())}:
        if local in output:
            sys.exit(f"notices: the output contains a local path ({local}); not written")
    target.write_text(output)
    log(f"wrote {target.name}: {len(comps)} components, {len(ordered)} license texts")

    flagged = [c for c in comps if c.problems]
    if flagged:
        log("review these before releasing:")
        for c in flagged:
            for p in c.problems:
                log(f"  {c.section} {c.label()}: {p}")


if __name__ == "__main__":
    main()
