#!/usr/bin/env python3
"""Fails unless every bundle is the app of that brand, by its ID, its name and what it may reach.

    check-app.py krotri|ky file.flatpak [more files]

Krotri Calendar and KyCalendar are two apps. An update takes the place of the app with the same ID, so
neither may ever be published under the other's. The IDs are in packaging/app-id.json. scripts/bundle.sh
runs this, and so must whatever publishes a file. Needs flatpak, and ostree or org.flatpak.Builder."""
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def run(*args):
    return subprocess.run(args, check=True, stdout=subprocess.PIPE, text=True).stdout


def ostree(repo, *args):
    tool = ["ostree"]
    if not shutil.which("ostree"):
        tool = ["flatpak", "run", f"--filesystem={repo}:ro", "--command=ostree", "org.flatpak.Builder"]
    return run(*tool, f"--repo={repo}", *args)


def main(brand, files):
    app_id = json.loads((ROOT / "packaging/app-id.json").read_text())[brand]
    info = json.loads((ROOT / "packaging/brand" / {"ky": "brand.json", "krotri": "brand-krotri.json"}[brand]).read_text())
    name = info["products"]["kycalendar"]["name"]
    for path in files:
        with tempfile.TemporaryDirectory(dir=ROOT / "build-flatpak" if (ROOT / "build-flatpak").is_dir() else None) as folder:
            repo = f"{folder}/repo"
            # An empty repository, made by hand so that ostree is needed for reading only.
            for part in ("objects", "tmp", "refs/heads", "refs/remotes", "extensions", "state"):
                Path(repo, part).mkdir(parents=True)
            Path(repo, "config").write_text("[core]\nrepo_version=1\nmode=archive-z2\n")
            run("flatpak", "build-import-bundle", "--no-update-summary", repo, path)
            heads = Path(repo, "refs/heads")
            refs = [str(f.relative_to(heads)) for f in heads.rglob("*") if f.is_file()]
            if len(refs) != 1 or refs[0].split("/")[:2] != ["app", app_id]:
                sys.exit(f"{path}: holds {refs}, not {app_id}")
            entry = ostree(repo, "cat", refs[0], f"/export/share/applications/{app_id}.desktop").splitlines()
            if [line for line in entry if line.startswith("Name=")] != [f"Name={name}"]:
                sys.exit(f"{path}: its name is not {name}")
            exported = ostree(repo, "ls", "-R", "--nul-filenames-only", refs[0], "/export").split("\0")
            strange = [f for f in exported if "." in Path(f).name and not Path(f).name.startswith(app_id + ".")]
            if strange:
                sys.exit(f"{path}: exports {strange}, which are not {app_id}'s")
        print(f"{path}: {name}, {app_id}")


if __name__ == "__main__":
    if len(sys.argv) < 3 or sys.argv[1] not in ("ky", "krotri"):
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2:])
