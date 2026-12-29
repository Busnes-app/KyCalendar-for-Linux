#!/usr/bin/env python3
"""scripts/check-app.py lets the right package through and no other: check_app_test.py <the built program> <brand>"""
import importlib.util
import json
import struct
import sys
import tempfile
from pathlib import Path

root = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("check_app", root / "scripts/check-app.py")
app = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
spec.loader.exec_module(app)
# Written out on purpose: these are permanent once an app is released.
APPS = {"krotri": ("com.krotri.calendar", "com.krotri", "krotri.com", "krotri-calendar", "Krotri Calendar"),
        "ky": ("com.kysecurity.calendar", "com.kysecurity", "kysecurity.com", "kycalendar", "KyCalendar")}


def made(template, brand):
    i, _, _, command, name = APPS[brand]
    text = (root / "packaging/linux" / template).read_text()
    return text.replace("@KY_APP_ID@", i).replace("@KY_BRAND_NAME@", name).replace("@KY_EXECUTABLE@", command).replace("@CMAKE_INSTALL_FULL_BINDIR@", "/app/bin").encode()


def elf(kind, start):
    return b"\x7fELF\2\1".ljust(16, b"\0") + struct.pack("<HHIQ", kind, 62, 1, start)


KEYCHAIN = "files/lib/libqt6keychain.so"


def package(brand):
    """A right one, around a program that holds what a built one does."""
    i, vendor, domain, command, name = APPS[brand]
    identity = json.dumps({"id": i, "vendor": vendor, "name": "calendar", "domain": domain, "program": command, "product": name}, separators=(",", ":"))
    tags = "\nbuild\t-tags=krotri" if brand == "krotri" else ""
    return {"refs": [f"app/{i}/x86_64/stable"], "files": {
        f"export/share/applications/{i}.desktop": made("app.desktop.in", brand),
        f"export/share/dbus-1/services/{i}.service": made("app.service.in", brand),
        f"export/share/icons/hicolor/scalable/apps/{i}.svg": b"<svg/>",
        f"export/share/metainfo/{i}.metainfo.xml": f"<component>\n  <id>{i}</id>\n  <name>{name}</name>\n</component>\n".encode(),
        f"files/bin/{command}": f"\0{i}\0KY-APP-IDENTITY{identity}\0KY-CORE-BRAND{{{brand}}}\nbuild\t-buildmode=c-archive{tags}\nbuild\t-trimpath=true\n".encode(),
        f"{KEYCHAIN}.0.18.0": elf(3, 0),
        f"{KEYCHAIN}.1": b"libqt6keychain.so.0.18.0",
        KEYCHAIN: b"libqt6keychain.so.1",
        "metadata": f"[Application]\nname={i}\nruntime=org.kde.Platform/x86_64/6.11\nsdk=org.kde.Sdk/x86_64/6.11\ncommand={command}\n\n"
                    "[Context]\nshared=ipc;network;\nsockets=fallback-x11;wayland;\ndevices=dri;\nfilesystems=xdg-config/kdeglobals:ro;\n\n"
                    "[Session Bus Policy]\ncom.canonical.AppMenu.Registrar=talk\norg.kde.kconfig.notify=talk\norg.kde.KGlobalSettings=talk\norg.freedesktop.secrets=talk\n\n"
                    f"[Extension {i}.Debug]\ndirectory=lib/debug\nautodelete=true\nno-autodownload=true\n\n[Build]\nbuilt-extensions={i}.Debug;\n".encode(),
    }, "marked": {f"files/bin/{command}", f"{KEYCHAIN}.0.18.0"}, "links": {f"{KEYCHAIN}.1", KEYCHAIN}}


# What a real folder says about its files.
with tempfile.TemporaryDirectory() as folder:
    helper = Path(folder, "files/libexec/helper")
    helper.parent.mkdir(parents=True)
    helper.write_bytes(b"x")
    helper.chmod(0o755)
    (helper.parent / "words").write_bytes(b"y")
    (helper.parent / "link").symlink_to("/usr/bin/sh")
    (helper.parent / "folder").symlink_to("/usr/bin")
    assert app.read(Path(folder)) == {
        "files": {"files/libexec/helper": b"x", "files/libexec/words": b"y", "files/libexec/link": b"/usr/bin/sh", "files/libexec/folder": b"/usr/bin"},
        "marked": {"files/libexec/helper"}, "links": {"files/libexec/link", "files/libexec/folder"}}, app.read(Path(folder))

built, brand_built = Path(sys.argv[1]).read_bytes(), sys.argv[2]
for brand, other in (("krotri", "ky"), ("ky", "krotri")):
    right, theirs = package(brand), package(other)
    (i, _, _, command, name), (oi, _, _, ocommand, oname) = APPS[brand], APPS[other]
    path = f"files/bin/{command}"
    if brand == brand_built:
        right["files"][path] = built
    assert app.wrong(brand, **right) == [], app.wrong(brand, **right)
    code, theirs_code, meta = right["files"][path], theirs["files"][f"files/bin/{ocommand}"], right["files"]["metadata"]
    launcher, bus = f"export/share/applications/{i}.desktop", f"export/share/dbus-1/services/{i}.service"

    def with_file(p, content):
        return {"files": {**right["files"], p: content}}

    def marked(p, content):
        return {**with_file(p, content), "marked": right["marked"] | {p}}

    def link(p, to):
        return {**with_file(p, to), "links": right["links"] | {p}}

    def edit(p, old, new):
        old, new = old.encode(), new.encode()
        assert old in right["files"][p], old
        return with_file(p, right["files"][p].replace(old, new))

    # How flatpak before 1.17 writes the same permission.
    older = edit("metadata", "sockets=fallback-x11;wayland;", "sockets=x11;wayland;fallback-x11;")
    assert app.wrong(brand, **{**right, **older}) == [], app.wrong(brand, **{**right, **older})

    mode = "\nbuild\t-buildmode=c-archive"
    # What is wrong, how, and the words that have to say so: a refusal for another reason proves nothing.
    for what, change, says in [
        ("the other app's program", with_file(path, theirs_code), "the program was built as"),
        ("both programs in one", with_file(path, code + theirs_code), "the program was built as"),
        ("the other product name", edit(path, f'"product":"{name}"', f'"product":"{oname}"'), "the program was built as"),
        ("a program that says nothing", with_file(path, b"\x7fELF"), "the program was built as"),
        ("the other core", edit(path, f"KY-CORE-BRAND{{{brand}}}", f"KY-CORE-BRAND{{{other}}}"), "its core was built for"),
        ("a core that says it is for tests", edit(path, f"KY-CORE-BRAND{{{brand}}}", f"KY-CORE-BRAND{{{brand},test}}"), "its core was built for"),
        ("a core with a tag for tests", edit(path, mode, f"{mode}\nbuild\t-tags={'krotri,' if brand == 'krotri' else ''}insecure"), "its core was built with"),
        ("a core with the race detector", edit(path, mode, f"{mode}\nbuild\t-race=true"), "its core was built with"),
        ("a core that does not say how", edit(path, mode, ""), "its core was built with"),
        ("a program that says one ID and uses none", edit(path, f"\0{i}\0", "\0"), "folders it uses are its own"),
        ("a program that names the other app", with_file(path, code + oi.encode("utf-16-le")), f"names {oi}"),
        ("the same in plain letters", with_file(path, code + oi.encode()), f"names {oi}"),
        ("a library that names it", with_file("files/lib/libother.so", oi.encode()), f"names {oi}"),
        ("a folder of it", with_file(f"files/share/{oi}/x", b""), f"names {oi}"),
        ("another program next to it", with_file("files/bin/helper", b""), "its programs"),
        ("a program in libexec", marked("files/libexec/helper", b""), "its programs"),
        ("one that is not marked as such", with_file("files/libexec/helper", elf(3, 4096)), "its programs"),
        ("one that always sits at the same address", with_file("files/share/data", elf(2, 4096)), "its programs"),
        ("a script", with_file("files/share/helper.txt", b"#!/bin/sh\n"), "its programs"),
        ("one the desktop gets", marked("export/share/helper", b""), "its programs"),
        ("a link to one", link("files/libexec/helper", b"/usr/bin/sh"), "its programs"),
        ("another library", with_file("files/lib/libother.so", elf(3, 0)), "its programs"),
        ("a program under the library's name", with_file(f"{KEYCHAIN}.0.18.0", elf(3, 4096)), "its programs"),
        ("a script under it", with_file(f"{KEYCHAIN}.0.18.0", b"#!/bin/sh\n"), "its programs"),
        ("the library's name leading elsewhere", link(f"{KEYCHAIN}.1", b"../libexec/helper"), "its programs"),
        ("no program", {"files": {p: b for p, b in right["files"].items() if p != path}}, "its programs"),
        ("the other ID", {"refs": theirs["refs"]}, "it installs"),
        ("two apps", {"refs": right["refs"] + theirs["refs"]}, "it installs"),
        ("another branch", {"refs": [f"app/{i}/x86_64/master"]}, "it installs"),
        ("the other name", edit(launcher, f"Name={name}\n", f"Name={oname}\n"), "its launcher"),
        ("a launcher for something else", edit(launcher, f"Exec={command}\n", "Exec=sh\n"), "its launcher"),
        ("a bus service for something else", edit(bus, f"Exec=/app/bin/{command}\n", "Exec=sh\n"), "its D-Bus service"),
        ("the other name in the shop", edit(f"export/share/metainfo/{i}.metainfo.xml", f"<name>{name}<", f"<name>{oname}<"), "its store entry"),
        ("the other app's files", {"files": {**theirs["files"], **right["files"]}}, "the desktop gets"),
        ("a second launcher of its own", with_file(f"export/share/applications/{i}.extra.desktop", right["files"][launcher]), "the desktop gets"),
        ("no launcher", {"files": {p: b for p, b in right["files"].items() if p != launcher}}, "the desktop gets"),
        ("something else in the launcher's menu", with_file(launcher, right["files"][launcher] + b"\n[Desktop Action x]\nName=x\nExec=sh\n"), "its launcher"),
        ("one more line for the bus", with_file(bus, right["files"][bus] + b"SystemdService=x.service\n"), "its D-Bus service"),
        ("X11 also next to Wayland", edit("metadata", "sockets=fallback-x11;wayland;", "sockets=x11;wayland;"), "Context sockets"),
        ("the other metadata", with_file("metadata", theirs["files"]["metadata"]), "the package is for"),
        ("another command", edit("metadata", f"command={command}", "command=sh"), "the package is for"),
        ("another runtime", edit("metadata", "Platform/x86_64/6.11", "Platform/x86_64/6.9"), "the package is for"),
        ("all files", edit("metadata", "filesystems=", "filesystems=host;"), "Context filesystems"),
        ("all devices", edit("metadata", "devices=dri;", "devices=all;"), "Context devices"),
        ("a feature", edit("metadata", "devices=dri;", "devices=dri;\nfeatures=devel;"), "Context features"),
        ("a name on the bus", edit("metadata", "org.freedesktop.secrets=talk", "org.freedesktop.secrets=talk\norg.freedesktop.Flatpak=talk"), "org.freedesktop.Flatpak"),
        ("to own a name", edit("metadata", "org.freedesktop.secrets=talk", "org.freedesktop.secrets=own"), "org.freedesktop.secrets"),
        ("no keyring", edit("metadata", "org.freedesktop.secrets=talk\n", ""), "org.freedesktop.secrets"),
        ("the system bus", with_file("metadata", meta + b"\n[System Bus Policy]\norg.freedesktop.login1=talk\n"), "System Bus Policy org.freedesktop.login1"),
        ("an environment", with_file("metadata", meta + b"\n[Environment]\nLD_PRELOAD=/x\n"), "Environment LD_PRELOAD"),
        ("another extension", with_file("metadata", meta + b"\n[Extension org.other]\ndirectory=lib\n"), "Extension org.other"),
        ("debug files somewhere else", edit("metadata", "directory=lib/debug", "directory=bin"), f"[Extension {i}.Debug]"),
        ("a section that is there twice", with_file("metadata", meta + b"\n[Context]\nfilesystems=host;\n"), "cannot be read"),
        ("a line that is there twice", edit("metadata", "devices=dri;", "devices=dri;\ndevices=all;"), "cannot be read"),
        ("no metadata", with_file("metadata", b""), "the package is for"),
    ]:
        faults = app.wrong(brand, **{**right, **change})
        assert any(says in f for f in faults), f"{brand}: let through or refused for another reason, {what}: {faults}"
print("ok")
