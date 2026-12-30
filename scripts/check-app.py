#!/usr/bin/env python3
"""Fails unless every bundle is the app of that brand: by its ID and names, by what the program in it was built
to be, and by what it may reach. Everything is read from the finished file.

    check-app.py krotri|ky file.flatpak [more files]

Krotri Calendar and KyCalendar are two apps. An update takes the place of the app with the same ID, so
neither may ever be published under the other's; and a program built for the other app would look for that
one's keyring entry, data and name on the bus. The IDs are in packaging/app-id.json, the permissions in
packaging/flatpak.yaml. scripts/bundle.sh runs this, and so must whatever publishes a file. Needs flatpak,
and ostree or org.flatpak.Builder."""
import configparser
import gzip
import json
import os
import re
import shutil
import struct
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PROGRAMS = {"krotri": "krotri-calendar", "ky": "kycalendar"}
LIBRARY = re.compile(r"files/lib/libqt6keychain\.so(\.\d+)*")  # the one library in the package
# What org.kde.Platform gives every app that runs on it.
RUNTIME = {
    ("Context", "filesystems"): {"xdg-config/kdeglobals:ro"},
    ("Session Bus Policy", "com.canonical.AppMenu.Registrar"): {"talk"},
    ("Session Bus Policy", "org.kde.kconfig.notify"): {"talk"},
    ("Session Bus Policy", "org.kde.KGlobalSettings"): {"talk"},
}
KEYS = {"socket": "sockets", "share": "shared", "device": "devices", "filesystem": "filesystems"}


def ini(text):
    parser = configparser.RawConfigParser(strict=True)  # nothing twice: flatpak could read the other one
    parser.optionxform = str
    parser.read_string(text)
    return {s: dict(parser[s]) for s in parser.sections()}


def permissions(manifest):
    """What finish-args in the manifest and the runtime allow, as flatpak writes it into the package."""
    want = {k: set(v) for k, v in RUNTIME.items()}
    block = re.search(r"^finish-args:\n((?:[ \t].*\n|\n)+)", manifest, re.M).group(1)
    for line in block.splitlines():
        if not line.strip() or line.strip().startswith("#"):
            continue
        m = re.fullmatch(r" *- --([a-z-]+)=(\S+)", line)
        if m and m[1] in KEYS:
            want.setdefault(("Context", KEYS[m[1]]), set()).add(m[2])
        elif m and m[1] == "talk-name":
            want["Session Bus Policy", m[2]] = {"talk"}
        else:
            sys.exit(f"check-app.py does not know this permission yet: {line.strip()}")
    return want


def can_run(path, content, marked, links):
    """Whether something in the package is a program, or leads to one: by its mark, its content or being a link."""
    if path in links:  # the library's shorter names, and no other link
        return not (LIBRARY.fullmatch(path) and LIBRARY.fullmatch(f"files/lib/{content.decode('utf-8', 'replace')}"))
    if LIBRARY.fullmatch(path) and content[:6] == b"\x7fELF\2\1" and len(content) >= 32:
        kind, start = struct.unpack_from("<H6xQ", content, 16)
        return kind != 3 or start != 0  # a shared object with no place to start
    return path in marked or content[:4] == b"\x7fELF" or content[:2] == b"#!"


def wrong(brand, refs, files, marked, links):
    """Everything about a package that is not this brand's app. `files` has every path in it with its content,
    `marked` the files that are marked as programs, and `links` the paths whose content is where they lead."""
    ids = json.loads((ROOT / "packaging/app-id.json").read_text())
    info = json.loads((ROOT / "packaging/brand" / {"ky": "brand.json", "krotri": "brand-krotri.json"}[brand]).read_text())
    manifest = (ROOT / "packaging/flatpak.yaml").read_text()
    app_id, name, command = ids[brand], info["products"]["kycalendar"]["name"], PROGRAMS[brand]
    line = lambda key: re.search(rf'^{key}: "?([^"\n]+)"?$', manifest, re.M).group(1)  # noqa: E731
    out = []

    def same(what, found, want):
        if found != want:
            out.append(f"{what}: {found}, not {want}")

    def text(path):
        return files.get(path, b"").decode("utf-8", "replace")

    def ours(template):
        """What the build makes of a file in packaging/linux."""
        made = (ROOT / "packaging/linux" / template).read_text()
        for key, value in {"KY_APP_ID": app_id, "KY_BRAND_NAME": name, "KY_EXECUTABLE": command, "CMAKE_INSTALL_FULL_BINDIR": "/app/bin"}.items():
            made = made.replace(f"@{key}@", value)
        return made

    parts = refs[0].split("/") if len(refs) == 1 else []
    arch = parts[2] if len(parts) == 4 else "?"
    same("it installs", refs, [f"app/{app_id}/{arch}/{line('default-branch')}"])
    # `export` is what the desktop gets to see: these four files and no other launcher, service, file type or unit.
    launcher, service, store, icon = (f"export/share/{p}" for p in (
        f"applications/{app_id}.desktop", f"dbus-1/services/{app_id}.service", f"metainfo/{app_id}.metainfo.xml", f"icons/hicolor/scalable/apps/{app_id}.svg"))
    same("the desktop gets", sorted(p for p in files if p.startswith("export/")), sorted([launcher, service, store, icon]))
    same("its launcher", text(launcher), ours("app.desktop.in"))
    same("its D-Bus service", text(service), ours("app.service.in"))
    same("its store entry", re.findall(r"^  <(?:id|name)>(.*)</", text(store), re.M), [app_id, name])

    # The program itself: what it was built to be. No other one in any folder.
    same("its programs", sorted(p for p, b in files.items() if p.startswith("files/bin/") or can_run(p, b, marked, links)), [f"files/bin/{command}"])
    program = files.get(f"files/bin/{command}", b"")
    top, vendor, short = app_id.split(".")
    identity = {"id": app_id, "vendor": f"{top}.{vendor}", "name": short, "domain": f"{vendor}.{top}", "program": command, "product": name}
    same("the program was built as", [json.loads(m) for m in sorted(set(re.findall(rb"KY-APP-IDENTITY(\{[^{}]*\})", program)))], [identity])
    same("its core was built for", sorted({m.decode() for m in re.findall(rb"KY-CORE-BRAND\{([^{}]*)\}", program)}), [brand])
    # Go writes down how it built the core. A build for tests has another tag or the race detector.
    how = {m.decode() for m in re.findall(rb"\nbuild\t(-(?:buildmode|tags|race|cover|gcflags)=[^\n]*)", program)}
    same("its core was built with", sorted(how), ["-buildmode=c-archive"] + (["-tags=krotri"] if brand == "krotri" else []))
    same("the keyring entry and folders it uses are its own", b"\0" + app_id.encode() + b"\0" in program, True)
    # Nothing in the package needs the other app's ID: not the program, a library, a notice or a file's name.
    for other in (i for b, i in ids.items() if b != brand):
        codes = other.encode(), other.encode("utf-16-le")
        same(f"names {other}", sorted(p for p, b in files.items() if other in p or any(c in b for c in codes)), [])

    # What it may reach, all of it.
    try:
        found = ini(text("metadata"))
    except configparser.Error as e:
        return [*out, f"its metadata cannot be read: {type(e).__name__}"]
    runtime = f"{arch}/{line('runtime-version')}"
    same("the package is for", found.pop("Application", {}),
         {"name": app_id, "command": command, "runtime": f"{line('runtime')}/{runtime}", "sdk": f"{line('sdk')}/{runtime}"})
    debug = {"directory": "lib/debug", "autodelete": "true", "no-autodownload": "true"}
    for section, want in {f"Extension {app_id}.Debug": debug, "Build": {"built-extensions": f"{app_id}.Debug;"}}.items():
        same(f"[{section}]", found.pop(section, want), want)
    reach = {(s, k): set(filter(None, v.split(";"))) for s, keys in found.items() for k, v in keys.items()}
    # Before 1.17 flatpak writes "x11" next to "fallback-x11", and every version reads the two as the fallback alone.
    sockets = reach.get(("Context", "sockets"), set())
    if "fallback-x11" in sockets:
        sockets.discard("x11")
    want = permissions(manifest)
    for k in sorted(reach.keys() | want.keys()):
        same(f"it may reach {' '.join(k)}", sorted(reach.get(k, ())), sorted(want.get(k, ())))
    return out


def run(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE).stdout


def unpack(path, work):
    """What wrong() looks at, out of the finished file."""
    repo, tree = work / "repo", work / "tree"
    # An empty repository, made by hand so that ostree is needed for reading only.
    for part in ("objects", "tmp", "refs/heads", "refs/remotes", "extensions", "state"):
        (repo / part).mkdir(parents=True)
    (repo / "config").write_text("[core]\nrepo_version=1\nmode=archive-z2\n")
    run("flatpak", "build-import-bundle", "--no-update-summary", repo, path)
    heads = repo / "refs/heads"
    refs = sorted(str(f.relative_to(heads)) for f in heads.rglob("*") if f.is_file())
    if len(refs) != 1:
        sys.exit(f"{path}: holds {refs}, not one app")
    tool = ["ostree"]
    if not shutil.which("ostree"):
        tool = ["flatpak", "run", f"--filesystem={work}", "--command=ostree", "org.flatpak.Builder"]
    run(*tool, f"--repo={repo}", "checkout", "--user-mode", refs[0], tree)
    return {"refs": refs, **read(tree)}


def read(tree):
    files, marked, links = {}, set(), set()
    for folder, dirs, names in os.walk(tree):
        for p in (Path(folder, n) for n in dirs + names):
            path = str(p.relative_to(tree))
            if p.is_symlink():  # where it leads, never what is there
                files[path] = os.fsencode(os.readlink(p))
                links.add(path)
            elif p.is_file():
                content = p.read_bytes()
                files[path] = gzip.decompress(content) if p.suffix == ".gz" else content
                if p.stat().st_mode & 0o111:
                    marked.add(path)
    return {"files": files, "marked": marked, "links": links}


def main(brand, paths):
    place = ROOT / "build-flatpak"  # not /tmp: the sandbox with ostree has its own
    place.mkdir(exist_ok=True)
    for path in paths:
        with tempfile.TemporaryDirectory(dir=place, prefix="check-") as work:
            faults = wrong(brand, **unpack(path, Path(work)))
        if faults:
            sys.exit("\n".join(f"{path}: {f}" for f in faults))
        print(f"{path}: {brand}, by its names, its program and its permissions")


if __name__ == "__main__":
    if len(sys.argv) < 3 or sys.argv[1] not in PROGRAMS:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2:])
