#!/usr/bin/env python3
"""Write packaging/go-sources.json: the pinned downloads of core/go.sum, for the offline Flatpak build.

Run it after changing core/go.mod; --check only compares. Needs go, and the network for the .info files.
"""
import hashlib, json, os, subprocess, sys, urllib.request
from pathlib import Path

root = Path(__file__).resolve().parent.parent
target = root / "packaging/go-sources.json"
raw = subprocess.check_output([os.environ.get("KYCAL_GO", "go"), "mod", "download", "-json"], cwd=root / "core", text=True)
decode, modules = json.JSONDecoder(), []
while raw := raw.lstrip():
    module, end = decode.raw_decode(raw)
    modules.append(module)
    raw = raw[end:]

sources = []
for m in sorted(modules, key=lambda m: m["Path"]):
    name = "".join("!" + c.lower() if c.isupper() else c for c in m["Path"])
    for suffix, field in (("info", None), ("mod", "GoMod"), ("zip", "Zip")):
        url = f"https://proxy.golang.org/{name}/@v/{m['Version']}.{suffix}"
        # go has checked .mod and .zip against go.sum. Its own .info may carry more fields than the
        # proxy's, so that one is hashed as the proxy serves it.
        data = Path(m[field]).read_bytes() if field else urllib.request.urlopen(url, timeout=30).read()
        sources.append({"type": "file", "url": url, "sha256": hashlib.sha256(data).hexdigest(),
                        "dest": f".go-mod/cache/download/{name}/@v", "dest-filename": f"{m['Version']}.{suffix}"})

text = json.dumps(sources, indent=1) + "\n"
if "--check" not in sys.argv:
    target.write_text(text)
elif not target.exists() or target.read_text() != text:
    sys.exit("packaging/go-sources.json is out of date: run scripts/go-sources.py")
