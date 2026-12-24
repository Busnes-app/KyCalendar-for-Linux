#!/usr/bin/env python3
"""Fails unless every bundle is the app of that brand: by its ID and name, by what the program in it was built
to be, and by what it may reach.

    check-app.py krotri|ky file.flatpak [more files]

Krotri Calendar and KyCalendar are two apps. An update takes the place of the app with the same ID, so
neither may ever be published under the other's; and a program built for the other app would look for that
one's keyring entry, data and name on the bus. The IDs are in packaging/app-id.json, the permissions in
packaging/flatpak.yaml. scripts/bundle.sh runs this, and so must whatever publishes a file. Needs flatpak,
and ostree or org.flatpak.Builder."""
import configparser
import json
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PROGRAMS = {"krotri": "krotri-calendar", "ky": "kycalendar"}
# What org.kde.Platform gives every app that runs on it.
RUNTIME = {
    "Context": {"filesystems": {"xdg-config/kdeglobals:ro"}},
    "Session Bus Policy": {"com.canonical.AppMenu.Registrar": {"talk"}, "org.kde.kconfig.notify": {"talk"}, "org.kde.KGlobalSettings": {"talk"}},
}
KEYS = {"socket": "sockets", "share": "shared", "device": "devices", "filesystem": "filesystems"}


def permissions(manifest):
    """What finish-args in the manifest and the runtime allow, as flatpak writes it into the package."""
    want = {section: {k: set(v) for k, v in keys.items()} for section, keys in RUNTIME.items()}
    block = re.search(r"^finish-args:\n((?:[ \t].*\n|\n)+)", manifest, re.M).group(1)
    for option, value in re.findall(r"^ *- --([a-z-]+)=(\S+)$", block, re.M):
        if option == "talk-name":
            want["Session Bus Policy"][value] = {"talk"}
        else:
            want["Context"].setdefault(KEYS[option], set()).add(value)
    return want


def wrong(brand, refs, exported, entry, programs, metadata, program):
    """Everything about a package that is not this brand's app."""
    ids = json.loads((ROOT / "packaging/app-id.json").read_text())
    info = json.loads((ROOT / "packaging/brand" / {"ky": "brand.json", "krotri": "brand-krotri.json"}[brand]).read_text())
    manifest = (ROOT / "packaging/flatpak.yaml").read_text()
    app_id, name, command = ids[brand], info["products"]["kycalendar"]["name"], PROGRAMS[brand]
    out = []

    def same(what, found, want):
        if found != want:
            out.append(f"{what}: {found}, not {want}")

    same("it installs", [r.split("/")[:2] for r in refs], [["app", app_id]])
    same("its name", [line for line in entry.splitlines() if line.startswith("Name=")], [f"Name={name}"])
    same("files of another app", [f for f in exported if "." in Path(f).name and not Path(f).name.startswith(app_id + ".")], [])
    same("its programs", programs, [command])

    # The program itself: what it was built to be, and nothing of the other app.
    top, vendor, short = app_id.split(".")
    identity = {"id": app_id, "vendor": f"{top}.{vendor}", "name": short, "domain": f"{vendor}.{top}", "program": command, "product": name}
    same("the program was built as", [json.loads(m) for m in sorted(set(re.findall(rb"KY-APP-IDENTITY(\{[^{}]*\})", program)))], [identity])
    same("its core was built for", sorted({m.decode() for m in re.findall(rb"KY-CORE-BRAND\{(\w+)\}", program)}), [brand])
    same("the keyring entry and folders it uses are its own", b"\0" + app_id.encode() + b"\0" in program, True)
    for other in (i for b, i in ids.items() if b != brand):
        same(f"the program names {other}", any(other.encode(code) in program for code in ("utf-8", "utf-16-le")), False)

    # What it may reach, all of it.
    ini = configparser.RawConfigParser(strict=False)
    ini.optionxform = str
    ini.read_string(metadata)
    found = {s: dict(ini[s]) for s in ini.sections()}
    runtime = re.search(r"^runtime-version: \"(.+)\"$", manifest, re.M).group(1)
    application = found.pop("Application", {})
    same("the package is for", {k: "/".join(v.split("/")[::2]) if k in ("runtime", "sdk") else v for k, v in application.items()},
         {"name": app_id, "command": command, "runtime": f"org.kde.Platform/{runtime}", "sdk": f"org.kde.Sdk/{runtime}"})
    for plain in ("Build", f"Extension {app_id}.Debug"):
        found.pop(plain, None)
    reach = {s: {k: set(filter(None, v.split(";"))) for k, v in keys.items()} for s, keys in found.items()}
    same("it may reach", reach, permissions(manifest))
    return out


def run(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE).stdout


def ostree(repo, *args):
    tool = ["ostree"]
    if not shutil.which("ostree"):
        tool = ["flatpak", "run", f"--filesystem={repo}:ro", "--command=ostree", "org.flatpak.Builder"]
    return run(*tool, f"--repo={repo}", *args)


def unpack(brand, path, repo):
    """What wrong() looks at, out of the finished file."""
    # An empty repository, made by hand so that ostree is needed for reading only.
    for part in ("objects", "tmp", "refs/heads", "refs/remotes", "extensions", "state"):
        Path(repo, part).mkdir(parents=True)
    Path(repo, "config").write_text("[core]\nrepo_version=1\nmode=archive-z2\n")
    run("flatpak", "build-import-bundle", "--no-update-summary", repo, path)
    heads = Path(repo, "refs/heads")
    refs = [str(f.relative_to(heads)) for f in heads.rglob("*") if f.is_file()]
    app_id = json.loads((ROOT / "packaging/app-id.json").read_text())[brand]
    if [r.split("/")[:2] for r in refs] != [["app", app_id]]:
        sys.exit(f"{path}: holds {refs}, not {app_id}")

    def listed(folder):
        return [f for f in ostree(repo, "ls", "-R", "--nul-filenames-only", refs[0], folder).decode().split("\0") if f]
    programs = [Path(f).name for f in listed("/files/bin") if f != "/files/bin"]
    if programs != [PROGRAMS[brand]]:
        sys.exit(f"{path}: its programs are {programs}, not {PROGRAMS[brand]}")
    return {
        "refs": refs, "exported": listed("/export"), "programs": programs,
        "entry": ostree(repo, "cat", refs[0], f"/export/share/applications/{app_id}.desktop").decode(),
        "metadata": ostree(repo, "cat", refs[0], "/metadata").decode(),
        "program": ostree(repo, "cat", refs[0], f"/files/bin/{programs[0]}"),
    }


def main(brand, files):
    for path in files:
        with tempfile.TemporaryDirectory(dir=ROOT / "build-flatpak" if (ROOT / "build-flatpak").is_dir() else None) as folder:
            faults = wrong(brand, **unpack(brand, path, f"{folder}/repo"))
        if faults:
            sys.exit("\n".join(f"{path}: {f}" for f in faults))
        print(f"{path}: {brand}, the app, the program in it and its permissions")


if __name__ == "__main__":
    if len(sys.argv) < 3 or sys.argv[1] not in PROGRAMS:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2:])
