#!/usr/bin/env python3
"""scripts/check-app.py lets the right package through and no other: check_app_test.py <the built program> <brand>"""
import importlib.util
import json
import sys
from pathlib import Path

root = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("check_app", root / "scripts/check-app.py")
app = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
spec.loader.exec_module(app)

ids = json.loads((root / "packaging/app-id.json").read_text())
names = {"krotri": "Krotri Calendar", "ky": "KyCalendar"}


def package(brand):
    """A right one, around a program that holds what a built one does."""
    i, command = ids[brand], app.PROGRAMS[brand]
    top, vendor, short = i.split(".")
    identity = json.dumps({"id": i, "vendor": f"{top}.{vendor}", "name": short, "domain": f"{vendor}.{top}", "program": command, "product": names[brand]}, separators=(",", ":"))
    return {
        "refs": [f"app/{i}/x86_64/stable"], "exported": ["/export", f"/export/share/applications/{i}.desktop"],
        "entry": f"[Desktop Entry]\nName={names[brand]}\nExec={command}\n", "programs": [command],
        "program": f"\0{i}\0KY-APP-IDENTITY{identity}\0KY-CORE-BRAND{{{brand}}}".encode(),
        "metadata": f"[Application]\nname={i}\nruntime=org.kde.Platform/x86_64/6.11\nsdk=org.kde.Sdk/x86_64/6.11\ncommand={command}\n\n"
                    "[Context]\nshared=ipc;network;\nsockets=fallback-x11;wayland;\ndevices=dri;\nfilesystems=xdg-config/kdeglobals:ro;\n\n"
                    "[Session Bus Policy]\ncom.canonical.AppMenu.Registrar=talk\norg.kde.kconfig.notify=talk\norg.kde.KGlobalSettings=talk\norg.freedesktop.secrets=talk\n\n"
                    f"[Extension {i}.Debug]\ndirectory=lib/debug\n\n[Build]\nbuilt-extensions={i}.Debug;\n",
    }


built, brand_built = Path(sys.argv[1]).read_bytes(), sys.argv[2]
for brand, other in (("krotri", "ky"), ("ky", "krotri")):
    right, theirs = package(brand), package(other)
    if brand == brand_built:
        right["program"] = built
    assert app.wrong(brand, **right) == [], app.wrong(brand, **right)
    meta = right["metadata"]
    for what, change in {
        "the other app's program": {"program": theirs["program"]},
        "both programs in one": {"program": right["program"] + theirs["program"]},
        "the other core": {"program": right["program"].replace(f"KY-CORE-BRAND{{{brand}}}".encode(), f"KY-CORE-BRAND{{{other}}}".encode())},
        "a program that names the other app": {"program": right["program"] + ids[other].encode("utf-16-le")},
        "a program that says nothing": {"program": b"\x7fELF"},
        "another program next to it": {"programs": right["programs"] + ["helper"]},
        "the other ID": {"refs": theirs["refs"]},
        "two apps": {"refs": right["refs"] + theirs["refs"]},
        "the other name": {"entry": theirs["entry"]},
        "the other app's files": {"exported": right["exported"] + theirs["exported"]},
        "the other metadata": {"metadata": theirs["metadata"]},
        "all files": {"metadata": meta.replace("filesystems=", "filesystems=host;")},
        "a name on the bus": {"metadata": meta.replace("org.freedesktop.secrets=talk", "org.freedesktop.secrets=talk\norg.freedesktop.Flatpak=talk")},
        "to own a name": {"metadata": meta.replace("org.freedesktop.secrets=talk", "org.freedesktop.secrets=own")},
        "the system bus": {"metadata": meta + "\n[System Bus Policy]\norg.freedesktop.login1=talk\n"},
        "an environment": {"metadata": meta + "\n[Environment]\nLD_PRELOAD=/x\n"},
        "all devices": {"metadata": meta.replace("devices=dri;", "devices=all;")},
        "no keyring": {"metadata": meta.replace("org.freedesktop.secrets=talk\n", "")},
    }.items():
        assert app.wrong(brand, **{**right, **change}), f"{brand}: let through with {what}"
print("ok")
