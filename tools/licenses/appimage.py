#!/usr/bin/env python3
"""Accounts for every file in TokenDot's Linux AppImage and collects the
notices of the Ubuntu packages that the bundler copies into it.

Tauri's AppImage bundler (linuxdeploy and its GTK plugin) copies GTK,
WebKitGTK and about two hundred other libraries, modules and data files from
the build machine into the image. Each file of an image falls in one group:

- ours: TokenDot's programs, resources, desktop entry and icons (OURS);
- tooling and generated: files the bundling tools write (TOOLING);
- from an Ubuntu package: everything else, matched by name and location to
  an installed file, and for ELF files by build ID, since the tools rewrite
  them. A copy may differ from the installed file only in what
  system_libraries() says the tools change.

A file in none of them, or one that two installed files could have supplied,
is an error.

collect  writes to <output dir>: under files/, the copyright file of every
         package found, the license texts those files refer to under
         /usr/share/common-licenses, and SYSTEM_LIBRARIES, the list of the
         packages; tauri.conf.json, a Tauri configuration that adds all of
         them to the next AppImage build; and files.tsv, the image's files.
check    fails unless every file is accounted for and the image holds those
         notices. With --same-files, the image must also hold the same files
         as the one collect read, apart from the notices.

Usage: appimage.py collect <AppImage or extracted dir> <output dir>
       appimage.py check <AppImage or extracted dir> [--same-files files.tsv]

Run it on the Ubuntu machine that built the image: it reads that machine's
dpkg database. desktop/scripts/release-bundle.sh calls both commands.
"""
import argparse
import functools
import json
import os
import re
import shutil
import stat
import struct
import subprocess
import sys
import tempfile
import textwrap
from pathlib import Path

LIST_FILE = "usr/lib/TokenDot/SYSTEM_LIBRARIES"

# TokenDot's own files, as Tauri's bundler places them.
OURS = [
    "usr/bin/tokendot-desktop",  # the desktop shell
    "usr/bin/tokendot",  # the core (bundle.externalBin)
    "usr/lib/TokenDot/*",  # bundle.resources, and SYSTEM_LIBRARIES
    "usr/share/applications/TokenDot.desktop",
    "usr/share/icons/hicolor/*/apps/tokendot-desktop.png",
    # Copies of and links to the desktop entry and icon at the image's root,
    # where the AppImage format looks for them.
    "TokenDot.desktop",
    "TokenDot.png",
    "tokendot-desktop.png",
    ".DirIcon",
]

# Files written by the bundling tools rather than copied from a package:
# (pattern, kind, description). A kind of code names an entry in PROJECTS.
NOTICE = "notice"
DATA = "data"
TOOLING = [
    # linuxdeploy writes this script when a plugin has left hooks in
    # apprun-hooks/. It sources them, then runs AppRun.wrapped.
    ("AppRun", "linuxdeploy", "the start script that linuxdeploy writes"),
    # Tauri's bundler puts AppImageKit's AppRun program in place as AppRun;
    # linuxdeploy renames it when it writes the script above.
    ("AppRun.wrapped", "AppImageKit", "the AppRun program of AppImageKit, which Tauri's bundler adds"),
    # linuxdeploy-plugin-gtk writes this hook, which points GTK at the image.
    ("apprun-hooks/linuxdeploy-plugin-gtk.sh", "linuxdeploy-plugin-gtk", "the hook that linuxdeploy-plugin-gtk writes"),
    # linuxdeploy-plugin-gtk regenerates these caches for the copied schemas
    # and modules with GLib's and GTK's own tools.
    ("usr/share/glib-2.0/schemas/gschemas.compiled", DATA, "written by glib-compile-schemas from the schema files in this image"),
    ("usr/lib/gdk-pixbuf-2.0/2.10.0/loaders.cache", DATA, "written by gdk-pixbuf-query-loaders for the image loaders in this image"),
    ("usr/lib/gtk-3.0/3.0.0/immodules.cache", DATA, "written by gtk-query-immodules-3.0 for the input methods in this image"),
    # linuxdeploy copies the copyright files of some packages; collect adds
    # those of all, with the license texts they refer to.
    ("usr/share/doc/*/copyright", NOTICE, ""),
    ("usr/share/common-licenses/*", NOTICE, ""),
]

MIT = """\
Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE."""

# The projects whose code the tooling files are: address, license and the
# copyright line of the license file in the project's repository.
PROJECTS = {
    "linuxdeploy": ("https://github.com/linuxdeploy/linuxdeploy", "MIT License",
                    "Copyright 2018 TheAssassin"),
    "AppImageKit": ("https://github.com/AppImage/AppImageKit", "MIT License",
                    "Copyright (c) 2004-18 Simon Peter\nPortions Copyright (c) 2010 RazZziel"),
    "linuxdeploy-plugin-gtk": ("https://github.com/tauri-apps/linuxdeploy-plugin-gtk", "MIT License",
                               "Copyright 2018-2019 TheAssassin and the linuxdeploy contributors"),
    "type2-runtime": ("https://github.com/AppImage/type2-runtime", "MIT License",
                      "Copyright (c) 2004-23 probonopd"),
}

# Text that identifies a tooling file as the project's code. The check fails
# when a tool starts writing something else, so the attribution stays true.
MARKERS = {
    "AppRun": b"# autogenerated by linuxdeploy",
    "AppRun.wrapped": b"AppImageKit",  # in its debug information
}

# The AppImage runtime is the program in front of the file system image, so
# it is in no list of files. It names the code it contains in its own notice;
# a runtime that does not, or names other code, fails the check.
RUNTIME_URL = b"https://github.com/AppImage/type2-runtime"
RUNTIME_PARTS = ["runtime", "musl libc", "libfuse", "squashfuse", "libzstd", "zlib"]
RUNTIME_TEXT = ("The AppImage runtime, the program at the start of the AppImage file in "
                "front of this file system image, is AppImage's type2-runtime, "
                "https://github.com/AppImage/type2-runtime, under the MIT License. It "
                "contains statically linked code from musl libc (MIT License), libfuse "
                "(LGPL-2.1), squashfuse (BSD-2-Clause), zstd (BSD-3-Clause or GPL-2.0) and "
                "zlib (zlib License), as listed in "
                "https://github.com/AppImage/type2-runtime/blob/main/LICENSE.")

# Libraries the list must name the packages of, whatever else changes.
REQUIRED = ("libwebkit2gtk-4.1.so.0", "libgtk-3.so.0")

COMMON_LICENSES = Path("/usr/share/common-licenses")
LICENSE_MENTION = re.compile(rb"/usr/share/common-\s*licenses/([A-Za-z0-9][A-Za-z0-9._+-]*)")
# Names that some copyright files use for a text that base-files ships under
# another name: pango's, for one, refers to GPL-2.0 and GPL-3.0. The image
# holds the text under the name referred to.
LICENSE_ALIASES = {"GPL-1.0": "GPL-1", "GPL-2.0": "GPL-2", "GPL-3.0": "GPL-3",
                   "LGPL-2.0": "LGPL-2", "LGPL-3.0": "LGPL-3"}
DPKG_INFO = Path("/var/lib/dpkg/info")
TRIPLETS = {"amd64": "x86_64-linux-gnu", "arm64": "aarch64-linux-gnu",
            "armhf": "arm-linux-gnueabihf", "i386": "i386-linux-gnu"}

problems = []


def problem(msg):
    problems.append(msg)


def fail_if_problems(what):
    if not problems:
        return
    prefix = "::error::" if os.environ.get("GITHUB_ACTIONS") == "true" else ""
    for msg in problems:
        print(f"{prefix}appimage: {msg}", file=sys.stderr)
    hint = ""
    if any(": in no group:" in msg for msg in problems):
        hint = (" A file that the bundling tools write goes in OURS or TOOLING in "
                "tools/licenses/appimage.py, with what writes it.")
    sys.exit(f"appimage: {what} failed with {len(problems)} problem(s).{hint}")


def run(cmd):
    r = subprocess.run(cmd, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if r.returncode != 0:
        sys.stderr.write(r.stderr)
        sys.exit(f"appimage: {' '.join(cmd)} failed")
    return r.stdout


def pattern(glob):
    """A path pattern in which * stands for one path component or part of it."""
    return re.compile("".join("[^/]+" if c == "*" else re.escape(c) for c in glob) + r"\Z")


OURS_RE = [pattern(p) for p in OURS]
TOOLING_RE = [(pattern(p), p, kind, desc) for p, kind, desc in TOOLING]


# The image

class Image:
    """An AppImage's file system: extracted to a temporary folder when given
    the file, or a folder that holds an extracted image."""

    def __init__(self, path):
        self.path = Path(path)
        self.runtime = None  # bytes of the AppImage runtime
        self.tmp = None
        if self.path.is_dir():
            self.root = self.path
            return
        offset = squashfs_offset(self.path)
        if offset is None:
            sys.exit(f"appimage: {path} is neither a folder nor an AppImage with a SquashFS image")
        with open(self.path, "rb") as f:
            self.runtime = f.read(offset)
        self.tmp = tempfile.mkdtemp(prefix="tokendot-appimage-")
        # The runtime extracts the image itself; this needs no FUSE.
        r = subprocess.run([str(self.path.resolve()), "--appimage-extract"], cwd=self.tmp,
                           stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
        self.root = Path(self.tmp) / "squashfs-root"
        if r.returncode != 0 or not self.root.is_dir():
            sys.stderr.write(r.stderr)
            self.close()
            sys.exit(f"appimage: could not extract {path}")

    def close(self):
        if self.tmp:
            shutil.rmtree(self.tmp, ignore_errors=True)
            self.tmp = None

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        self.close()

    def entries(self):
        """Every file and symbolic link in the image, as relative paths."""
        found = []
        for dirpath, dirnames, filenames in os.walk(self.root):
            for name in filenames + [d for d in dirnames if os.path.islink(os.path.join(dirpath, d))]:
                full = os.path.join(dirpath, name)
                found.append(Path(full).relative_to(self.root).as_posix())
        return sorted(found)


def squashfs_offset(path):
    """Where the file system image starts in an AppImage: right after the
    runtime, an ELF file, ends with its section header table."""
    try:
        with open(path, "rb") as f:
            head = f.read(64)
            if len(head) < 64 or head[:4] != b"\x7fELF" or head[5] not in (1, 2):
                return None
            end = "<" if head[5] == 1 else ">"
            if head[4] == 2:
                (shoff,) = struct.unpack_from(end + "Q", head, 40)
                shentsize, shnum = struct.unpack_from(end + "HH", head, 58)
            else:
                (shoff,) = struct.unpack_from(end + "I", head, 32)
                shentsize, shnum = struct.unpack_from(end + "HH", head, 46)
            offset = shoff + shentsize * shnum
            f.seek(offset)
            return offset if f.read(4) == b"hsqs" else None
    except OSError:
        return None


def elf_identity(path):
    """(class, machine, GNU build ID) of an ELF file; None for other files.
    The build ID survives strip and patchelf, unlike a checksum."""
    try:
        with open(path, "rb") as f:
            head = f.read(64)
            if len(head) < 52 or head[:4] != b"\x7fELF" or head[4] not in (1, 2) or head[5] not in (1, 2):
                return None
            end = "<" if head[5] == 1 else ">"
            (machine,) = struct.unpack_from(end + "H", head, 18)
            if head[4] == 2:
                (phoff,) = struct.unpack_from(end + "Q", head, 32)
                phentsize, phnum = struct.unpack_from(end + "HH", head, 54)
                fmt, fields = end + "IIQQQQQQ", (0, 2, 5, 7)
            else:
                (phoff,) = struct.unpack_from(end + "I", head, 28)
                phentsize, phnum = struct.unpack_from(end + "HH", head, 42)
                fmt, fields = end + "IIIIIIII", (0, 1, 4, 7)
            build_id = None
            for i in range(phnum):
                f.seek(phoff + i * phentsize)
                raw = f.read(struct.calcsize(fmt))
                if len(raw) < struct.calcsize(fmt):
                    break
                ph = struct.unpack(fmt, raw)
                ptype, offset, size, align = (ph[k] for k in fields)
                if ptype != 4 or size > 1 << 20:  # PT_NOTE
                    continue
                f.seek(offset)
                notes = f.read(size)
                step = 8 if align == 8 else 4
                pos = 0
                while pos + 12 <= len(notes):
                    namesz, descsz, ntype = struct.unpack_from(end + "III", notes, pos)
                    pos += 12
                    name = notes[pos:pos + namesz]
                    pos += -(-namesz // step) * step
                    desc = notes[pos:pos + descsz]
                    pos += -(-descsz // step) * step
                    if ntype == 3 and name == b"GNU\0":  # NT_GNU_BUILD_ID
                        build_id = desc.hex()
            return (head[4], machine, build_id)
    except OSError:
        return None


def elf_sections(data):
    """{name: contents} of an ELF file's sections; None if it cannot be read."""
    try:
        end = "<" if data[5] == 1 else ">"
        if data[4] == 2:
            (shoff,) = struct.unpack_from(end + "Q", data, 40)
            shentsize, shnum, shstrndx = struct.unpack_from(end + "HHH", data, 58)
            fmt = end + "IIQQQQIIQQ"
        else:
            (shoff,) = struct.unpack_from(end + "I", data, 32)
            shentsize, shnum, shstrndx = struct.unpack_from(end + "HHH", data, 46)
            fmt = end + "IIIIIIIIII"
        # sh_name, sh_type, sh_flags, sh_addr, sh_offset, sh_size, ...
        headers = [struct.unpack_from(fmt, data, shoff + i * shentsize) for i in range(shnum)]
        names_at = headers[shstrndx][4]
        sections = {}
        for h in headers[1:]:
            start = names_at + h[0]
            name = data[start:data.index(b"\0", start)].decode("latin-1")
            sections[name] = b"" if h[1] == 8 else data[h[4]:h[4] + h[5]]  # SHT_NOBITS holds nothing
        return sections
    except (IndexError, ValueError, struct.error):
        return None


# patchelf rewrites these when linuxdeploy sets a RUNPATH.
RUNPATH_SECTIONS = {".dynamic", ".dynstr", ".dynsym"}


def same_but_patched(copy, original, rel):
    """Whether an ELF copy equals the original but for what the bundling
    tools change: the RUNPATH, and "/usr" in the WebKitGTK libraries."""
    a, b = elf_sections(copy), elf_sections(original)
    if a is None or b is None or set(a) != set(b):
        return False
    webkit = rel.rsplit("/", 1)[-1].startswith("libwebkit")
    for name, contents in a.items():
        if name in RUNPATH_SECTIONS:
            continue
        expected = b[name].replace(b"/usr", b"././") if webkit else b[name]
        if contents != expected:
            return False
    return True


# The build machine's packages

class Dpkg:
    """The dpkg database: which installed package holds which file."""

    def __init__(self):
        os_release = read_os_release()
        if os_release.get("ID") != "ubuntu":
            sys.exit("appimage: this is not Ubuntu; the list points at Ubuntu's source packages")
        self.release = os_release.get("PRETTY_NAME") or f"Ubuntu {os_release.get('VERSION_ID', '')}"
        if os_release.get("VERSION_CODENAME"):
            self.release += f" ({os_release['VERSION_CODENAME']})"
        self.arch = run(["dpkg", "--print-architecture"]).strip()
        triplet = TRIPLETS.get(self.arch)
        if not triplet:
            sys.exit(f"appimage: no multiarch folder known for {self.arch}")
        # Library folders, which a bundler may flatten into usr/lib.
        self.lib_prefix = re.compile(r"^/?usr/(?:local/)?(?:lib/" + re.escape(triplet) + r"|lib64|lib)/")
        self.lib_dirs = [f"/usr/local/lib/{triplet}", "/usr/local/lib", f"/usr/lib/{triplet}", "/usr/lib64", "/usr/lib"]
        # usr-merge: dpkg may record /lib/x for a file found at /usr/lib/x.
        self.merged = [d for d in ("bin", "sbin", "lib", "lib32", "lib64", "libx32")
                       if os.path.islink("/" + d) and os.readlink("/" + d).strip("/") == "usr/" + d]

        self.info = {}  # binary:Package -> (package, version, source, source version)
        fmt = "${binary:Package}\t${Package}\t${Version}\t${source:Package}\t${source:Version}\t${db:Status-Abbrev}\n"
        for line in run(["dpkg-query", "-W", "-f", fmt]).splitlines():
            binary, package, version, source, source_version, status = line.split("\t")
            if status.startswith("ii"):
                self.info[binary] = (package, version, source, source_version)

        self.owners = {}  # path -> [binary:Package]
        self.by_name = {}  # file name -> {path}
        for lst in DPKG_INFO.glob("*.list"):
            binary = lst.name[:-len(".list")]
            if binary not in self.info:
                continue
            for line in lst.read_text(encoding="utf-8", errors="surrogateescape").splitlines():
                path = self.normalize(line)
                if not path.startswith("/") or path == "/":
                    continue
                self.owners.setdefault(path, []).append(binary)
                self.by_name.setdefault(path.rsplit("/", 1)[1], set()).add(path)

    def normalize(self, path):
        for d in self.merged:
            if path == "/" + d or path.startswith("/" + d + "/"):
                return "/usr" + path
        return path

    def parts(self, path):
        """Path components with the library folder as one part, LIB."""
        path = path.lstrip("/")
        m = self.lib_prefix.match(path)
        if m:
            return ["LIB"] + path[m.end():].split("/")
        return path.split("/")

    def owner(self, real):
        """The package of an installed file, preferring this machine's
        architecture when copies of a Multi-Arch package share the file."""
        binaries = self.owners.get(real, [])
        if len(binaries) > 1:
            native = [b for b in binaries if b.endswith(":" + self.arch) or ":" not in b]
            binaries = native or binaries
        packages = {self.info[b][0]: b for b in binaries}
        if len(packages) != 1:
            return None if not packages else sorted(packages)
        return next(iter(packages.values()))

    def resolve(self, rel, full):
        """The installed file that the image file rel (at full) is a copy of,
        and its package: (binary:Package, path, None) or (None, None, error).
        Candidates have the same name and a matching place; for an ELF file
        the build ID decides, and must match."""
        img = self.parts(rel)
        # A library flattened into usr/lib may come from any folder; any
        # other file keeps its place relative to the library folder or /.
        need = 1 if len(img) == 2 and img[0] == "LIB" else len(img)
        name = img[-1]
        paths = set(self.by_name.get(name, ()))
        # Libraries that no package installed, which a bundler finds too.
        paths.update(f"{d}/{name}" for d in self.lib_dirs if os.path.lexists(f"{d}/{name}"))

        cands = {}  # real path -> how many trailing path components match
        for path in paths:
            if not os.path.isfile(path):
                continue
            real = self.normalize(os.path.realpath(path))
            score = max(suffix(img, self.parts(path)), suffix(img, self.parts(real)))
            if score >= need:
                cands[real] = max(cands.get(real, 0), score)
        if not cands:
            return None, None, "no installed package has a file of this name at a matching place"

        ident = elf_identity(full)
        if ident:
            # Same class and machine, and the same build ID if it has one.
            cands = {r: s for r, s in cands.items()
                     if (installed_elf(r) or (0, 0, None))[:2] == ident[:2]
                     and (not ident[2] or installed_elf(r)[2] == ident[2])}
            if not cands:
                return None, None, ("it is an ELF file whose build ID matches no installed file of this name "
                                    "at a matching place, so it is no copy of one (did a package change "
                                    "after the build?)")
        top = max(cands.values())
        best = sorted(r for r, s in cands.items() if s == top)
        owners = {}
        for real in best:
            owner = self.owner(real)
            label = owner if isinstance(owner, str) else ", ".join(owner) if owner else "no package"
            owners.setdefault(label, []).append(real)
        if len(owners) > 1 or isinstance(self.owner(best[0]), list):
            listed = "; ".join(f"{', '.join(v)} ({k})" for k, v in sorted(owners.items()))
            return None, None, f"more than one installed file could be its original: {listed}"
        owner = self.owner(best[0])
        if owner is None:
            return None, None, f"{best[0]} belongs to no installed package"
        return owner, best[0], None


@functools.lru_cache(maxsize=None)
def installed_elf(path):
    return elf_identity(path)


def suffix(a, b):
    n = 0
    while n < len(a) and n < len(b) and a[-1 - n] == b[-1 - n]:
        n += 1
    return n


def read_os_release():
    values = {}
    for name in ("/etc/os-release", "/usr/lib/os-release"):
        if os.path.exists(name):
            for line in Path(name).read_text().splitlines():
                k, sep, v = line.partition("=")
                if sep:
                    values[k.strip()] = v.strip().strip('"')
            break
    return values


# Sorting the files

class Inventory:
    """The image's files, each in its group."""

    def __init__(self, image, dpkg):
        self.root = image.root
        self.groups = {}  # path -> (group, detail)
        self.package_files = {}  # binary:Package -> [paths]
        self.sources = {}  # path -> the installed file it is a copy of
        for rel in image.entries():
            group = self.sort(rel, image.root / rel, dpkg)
            if group:
                self.groups[rel] = group

    def sort(self, rel, full, dpkg):
        if any(p.match(rel) for p in OURS_RE):
            return ("ours", "")
        for regex, glob, kind, _ in TOOLING_RE:
            if regex.match(rel):
                if full.is_symlink() or not full.is_file():
                    problem(f"{rel}: expected a file written by the bundling tools, found a link or other entry")
                elif rel in MARKERS and MARKERS[rel] not in full.read_bytes():
                    problem(f"{rel}: does not hold {MARKERS[rel].decode()!r}, so it may no longer be "
                            f"{kind}'s code; check what writes it and update TOOLING")
                return (NOTICE if kind == NOTICE else "tooling", glob)
        if full.is_symlink():
            # A link takes the group of what it points to, which must be in the image.
            root = os.path.realpath(self.root)
            dest = os.path.realpath(full)
            if not dest.startswith(root + os.sep) or not os.path.exists(dest):
                problem(f"{rel}: a link to {os.readlink(full)}, which is not in the image")
                return None
            return ("link", Path(dest).relative_to(root).as_posix())
        if not full.is_file():
            problem(f"{rel}: neither a file nor a link")
            return None
        owner, source, err = dpkg.resolve(rel, full)
        if err:
            problem(f"{rel}: in no group: not ours, not written by the bundling tools, and {err}")
            return None
        self.package_files.setdefault(owner, []).append(rel)
        self.sources[rel] = source
        return ("package", owner)

    def verify_copies(self):
        """Fails each file from a package that differs from the installed
        file in more than SYSTEM_LIBRARIES says the bundling tools change."""
        for rel, source in sorted(self.sources.items()):
            copy, original = (self.root / rel).read_bytes(), Path(source).read_bytes()
            if copy == original:
                continue
            if not (copy[:4] == original[:4] == b"\x7fELF") or not same_but_patched(copy, original, rel):
                problem(f"{rel}: differs from {source} in more than the bundling tools are known to "
                        "change; describe the change in system_libraries() and same_but_patched() in "
                        "tools/licenses/appimage.py")

    def manifest(self):
        """The image's files apart from the notices, one per line."""
        lines = [f"{rel}\t{group}\t{detail}" for rel, (group, detail) in sorted(self.groups.items())
                 if group != NOTICE and rel != LIST_FILE]
        return "\n".join(lines) + "\n"

    def packages(self, dpkg):
        """(package, version, source, source version, files), sorted."""
        rows = []
        for binary, files in self.package_files.items():
            package, version, source, source_version = dpkg.info[binary]
            rows.append((package, version, source or package, source_version or version, len(files)))
        return sorted(rows)


def license_source(name):
    """The file on this machine that holds the license text a copyright file
    refers to as /usr/share/common-licenses/<name>, or None."""
    for candidate in (name, LICENSE_ALIASES.get(name)):
        if candidate and (COMMON_LICENSES / candidate).is_file():
            return COMMON_LICENSES / candidate
    return None


def mentioned_licenses(text):
    """Names under /usr/share/common-licenses that a copyright file refers to."""
    names = set()
    for m in LICENSE_MENTION.finditer(text):
        name = m.group(1).decode()
        # A sentence may end right after the path ("... in /usr/share/common-licenses/GPL-2.").
        while name and not license_source(name) and name[-1] in ".-_+":
            name = name[:-1]
        names.add(name)
    return names


# collect

def collect(image_path, out):
    out = Path(out)
    if out.exists() and any(out.iterdir()):
        sys.exit(f"appimage: {out} is not empty")
    dpkg = Dpkg()
    with Image(image_path) as image:
        inv = Inventory(image, dpkg)
        fail_if_problems("sorting the image's files")
        inv.verify_copies()
        fail_if_problems("comparing the copies with the installed files")
        present = {rel: (image.root / rel).read_bytes() for rel, (group, _) in inv.groups.items()
                   if group == NOTICE and rel.startswith("usr/share/doc/")}
    rows = inv.packages(dpkg)

    files = out / "files"
    added = {}  # path in the image -> file
    licenses = set()
    for text in present.values():
        licenses |= mentioned_licenses(text)
    for package, *_ in rows:
        src = Path("/usr/share/doc") / package / "copyright"
        if not src.is_file():
            problem(f"{package}: no copyright file at {src}")
            continue
        text = src.read_bytes()  # follows a doc folder that links to another package's
        dest = f"usr/share/doc/{package}/copyright"
        write(files / dest, text)
        added[dest] = files / dest
        licenses |= mentioned_licenses(text)
    for name in sorted(licenses):
        src = license_source(name)
        if not src:
            problem(f"a copyright file refers to {COMMON_LICENSES / name}, which this machine does not have")
            continue
        dest = f"usr/share/common-licenses/{name}"
        write(files / dest, src.read_bytes())
        added[dest] = files / dest
    fail_if_problems("collecting the notices")

    tools = {detail for group, detail in inv.groups.values() if group == "tooling"}
    write(files / LIST_FILE, system_libraries(dpkg.release, rows, tools).encode())
    added[LIST_FILE] = files / LIST_FILE
    config = {"bundle": {"linux": {"appimage": {"files": {k: str(v.resolve()) for k, v in sorted(added.items())}}}}}
    write(out / "tauri.conf.json", (json.dumps(config, indent=2) + "\n").encode())
    write(out / "files.tsv", inv.manifest().encode())

    print(f"appimage: {len(inv.groups)} files, {len(rows)} packages; wrote "
          f"{sum(1 for k in added if k.startswith('usr/share/doc/'))} copyright files and "
          f"{sum(1 for k in added if k.startswith('usr/share/common-licenses/'))} license texts to {out}",
          file=sys.stderr)


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)


def system_libraries(release, rows, tools):
    """The text of SYSTEM_LIBRARIES: rows from Inventory.packages(), tools the
    TOOLING patterns that matched a file."""
    def para(text):
        return textwrap.fill(" ".join(text.split()), 78, break_on_hyphens=False, break_long_words=False)

    out = [
        "System libraries in the TokenDot AppImage",
        "",
        para(f"""Besides TokenDot itself, this AppImage contains files copied from the
        packages of {release}, the system it was built on: GTK, WebKitGTK and the
        other libraries, modules and data files that TokenDot's window needs. They
        are separate files that TokenDot loads when it runs, so you can replace any
        of them: extract the image with --appimage-extract, swap the file in the
        squashfs-root folder that this creates, and start squashfs-root/AppRun."""),
        "",
        # verify_copies() holds the copies to this description.
        para("""The bundling tools change the copies in two ways: linuxdeploy sets the
        RUNPATH of each program and library, the folders in which it looks for the
        libraries it needs, to a folder in this image, and linuxdeploy-plugin-gtk
        replaces the text "/usr" with "././" in the WebKitGTK libraries, so that
        WebKitGTK looks for its helper programs in this image. The files are
        otherwise as the packages hold them."""),
        "",
        para("""Each package's copyright file is in this image under
        usr/share/doc/<package>/copyright, and the license texts those files refer
        to are under usr/share/common-licenses/. The source code of each package is
        the Ubuntu source package of the version listed, published at
        https://launchpad.net/ubuntu/+source/<source package>/<source version>."""),
        "",
    ]
    header = ("Package", "Version", "Source package", "Source version", "Files")
    table = [header] + [tuple(str(c) for c in row) for row in rows]
    widths = [max(len(r[i]) for r in table) for i in range(4)]
    for r in table:
        out.append("  ".join(r[i].ljust(widths[i]) for i in range(4)) + "  " + r[4])
    out += ["", "Files written by the bundling tools", ""]
    projects = []
    for glob, kind, desc in TOOLING:
        if kind == NOTICE or glob not in tools:
            continue
        if kind == DATA:
            out.append(f"{glob}: {desc}.")
        else:
            url, license, _ = PROJECTS[kind]
            out.append(f"{glob}: {desc}. {kind}, {url}, {license}.")
            projects.append(kind)
    out += ["", para(RUNTIME_TEXT), "", "The MIT License of the tools above:", ""]
    for name in projects + ["type2-runtime"]:
        out += [f"{name}:", PROJECTS[name][2], ""]
    out += [MIT, ""]
    return "\n".join(out)


def listed_packages(text):
    """The package names in a SYSTEM_LIBRARIES file."""
    lines = text.splitlines()
    try:
        start = next(i for i, line in enumerate(lines) if line.split()[:2] == ["Package", "Version"])
    except StopIteration:
        return None
    names = []
    for line in lines[start + 1:]:
        if not line.strip():
            break
        names.append(line.split()[0])
    return names


# check

def check_launchers(root):
    """Mounted images belong to root. Checking access as the builder would
    miss a launcher that only its owner and group can run."""
    for rel in ("AppRun", "AppRun.wrapped", "usr/bin/tokendot-desktop", "usr/bin/tokendot"):
        path = root / rel
        if not path.is_file():
            problem(f"{rel} is missing or not a regular file")
            continue
        mode = stat.S_IMODE(path.stat().st_mode)
        if mode & 0o555 != 0o555:
            problem(f"{rel} has mode {mode:04o}, must be readable and executable by everyone")


def check(image_path, same_files):
    dpkg = Dpkg()
    with Image(image_path) as image:
        if image.runtime is not None:
            check_runtime(image.runtime)
        check_launchers(image.root)
        inv = Inventory(image, dpkg)
        inv.verify_copies()
        list_path = image.root / LIST_FILE
        listed = None
        if not list_path.is_file():
            problem(f"{LIST_FILE} is missing")
        else:
            listed = listed_packages(list_path.read_text(encoding="utf-8"))
            if listed is None:
                problem(f"{LIST_FILE} has no table of packages")
        copyrights = {}
        for rel, (group, _) in inv.groups.items():
            if group == NOTICE and rel.startswith("usr/share/doc/"):
                copyrights[rel.split("/")[3]] = (image.root / rel).read_bytes()
        texts = {rel.split("/")[3] for rel, (group, _) in inv.groups.items()
                 if group == NOTICE and rel.startswith("usr/share/common-licenses/")}
        manifest = inv.manifest()

    found = [row[0] for row in inv.packages(dpkg)]
    if listed is not None:
        for name in sorted(set(found) - set(listed)):
            problem(f"{LIST_FILE} does not list {name}, which supplied files in the image")
        for name in sorted(set(listed) - set(found)):
            problem(f"{LIST_FILE} lists {name}, which supplied no file in the image")
        for lib in REQUIRED:
            owners = {dpkg.info[b][0] for b, files in inv.package_files.items()
                      if any(f.rsplit("/", 1)[-1] == lib for f in files)}
            if not owners:
                problem(f"the image holds no {lib} from an installed package")
            for name in sorted(owners - set(listed)):
                problem(f"{LIST_FILE} does not list {name}, the package of {lib}")
        for name in listed:
            text = copyrights.get(name)
            if not text or not text.strip():
                problem(f"usr/share/doc/{name}/copyright is missing or empty")
    licenses = set()
    for text in copyrights.values():
        licenses |= mentioned_licenses(text)
    for name in sorted(licenses - texts):
        problem(f"a copyright file in the image refers to /usr/share/common-licenses/{name}, "
                "which the image does not hold")
    if same_files:
        expected = set(Path(same_files).read_text().splitlines()) - {""}
        actual = set(manifest.splitlines()) - {""}
        for line in sorted(expected - actual)[:20]:
            problem(f"in the first AppImage but not in this one: {line}")
        for line in sorted(actual - expected)[:20]:
            problem(f"in this AppImage but not in the first one: {line}")
    fail_if_problems("checking the AppImage")
    print(f"AppImage notices: {len(inv.groups)} files, {len(found)} packages, "
          f"{len(copyrights)} copyright files, {len(texts)} license texts.")


def check_runtime(runtime):
    if RUNTIME_URL not in runtime:
        problem("the AppImage runtime is not AppImage's type2-runtime; find its project and "
                "license and update RUNTIME_TEXT in tools/licenses/appimage.py")
        return
    parts = [m.decode() for m in re.findall(rb"\* ([^,\n]+), licensed under the terms of", runtime)]
    if parts != RUNTIME_PARTS:
        problem(f"the AppImage runtime now names this code in its notice: {', '.join(parts) or 'none'}; "
                "update RUNTIME_TEXT and RUNTIME_PARTS in tools/licenses/appimage.py")
    m = re.search(rb"https://github\.com/AppImage/type2-runtime/commit/([0-9a-f]+)", runtime)
    print(f"appimage: runtime is type2-runtime {m.group(1).decode() if m else '(commit unknown)'}",
          file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(
        description="Account for the files in TokenDot's AppImage and collect the notices of "
                    "the Ubuntu packages copied into it.")
    sub = parser.add_subparsers(dest="command", required=True)
    p = sub.add_parser("collect", help="write the notices and the Tauri configuration that adds them")
    p.add_argument("image", help="the AppImage, or a folder holding an extracted one")
    p.add_argument("out", help="output folder, created if missing; must be empty")
    p = sub.add_parser("check", help="fail unless every file is accounted for and the notices are in")
    p.add_argument("image", help="the AppImage, or a folder holding an extracted one")
    p.add_argument("--same-files", metavar="FILES_TSV",
                   help="files.tsv from collect: the image must hold the same files apart from the notices")
    args = parser.parse_args()
    if args.command == "collect":
        collect(args.image, args.out)
    else:
        check(args.image, args.same_files)


if __name__ == "__main__":
    main()
