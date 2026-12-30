#!/usr/bin/python3
"""A small Secret Service and notification portal for tests, in memory. Needs PyGObject."""
import sys
from gi.repository import Gio, GLib

NODE = Gio.DBusNodeInfo.new_for_xml("""<node>
<interface name="org.freedesktop.Secret.Service">
 <method name="OpenSession"><arg type="s" direction="in"/><arg type="v" direction="in"/><arg type="v" direction="out"/><arg type="o" direction="out"/></method>
 <method name="SearchItems"><arg type="a{ss}" direction="in"/><arg type="ao" direction="out"/><arg type="ao" direction="out"/></method>
 <method name="Unlock"><arg type="ao" direction="in"/><arg type="ao" direction="out"/><arg type="o" direction="out"/></method>
 <method name="GetSecrets"><arg type="ao" direction="in"/><arg type="o" direction="in"/><arg type="a{o(oayays)}" direction="out"/></method>
 <method name="ReadAlias"><arg type="s" direction="in"/><arg type="o" direction="out"/></method>
 <property name="Collections" type="ao" access="read"/>
</interface>
<interface name="org.freedesktop.Secret.Collection">
 <method name="CreateItem"><arg type="a{sv}" direction="in"/><arg type="(oayays)" direction="in"/><arg type="b" direction="in"/><arg type="o" direction="out"/><arg type="o" direction="out"/></method>
 <property name="Items" type="ao" access="read"/><property name="Label" type="s" access="read"/><property name="Locked" type="b" access="read"/>
</interface>
<interface name="org.freedesktop.Secret.Item">
 <method name="Delete"><arg type="o" direction="out"/></method>
 <method name="GetSecret"><arg type="o" direction="in"/><arg type="(oayays)" direction="out"/></method>
 <property name="Attributes" type="a{ss}" access="read"/><property name="Label" type="s" access="read"/><property name="Locked" type="b" access="read"/>
</interface>
<interface name="org.freedesktop.Secret.Session"><method name="Close"/></interface>
<interface name="org.freedesktop.portal.Notification">
 <method name="AddNotification"><arg type="s" direction="in"/><arg type="a{sv}" direction="in"/></method>
 <method name="RemoveNotification"><arg type="s" direction="in"/></method>
 <!-- For the test: what the desktop shows now, and a click on the newest. The test asks through the keyring's
      name, so also while the portal is "gone" from the bus, or "broken": there, and refusing everything. -->
 <method name="Shown"><arg type="as" direction="out"/></method>
 <method name="Click"/>
 <method name="Portal"><arg type="s" direction="in"/></method>
</interface>
<interface name="org.freedesktop.portal.Background">
 <method name="RequestBackground"><arg type="s" direction="in"/><arg type="a{sv}" direction="in"/><arg type="o" direction="out"/></method>
 <!-- For the test: the person's answer to the request before the last few, counted back from 0. None comes by itself. -->
 <method name="Answer"><arg type="i" direction="in"/><arg type="b" direction="in"/></method>
</interface>
</node>""")
ROOT = "/org/freedesktop/secrets"
HOME = ROOT + "/aliases/default"
PORTAL = "/org/freedesktop/portal/desktop"
items, count, notes, asked, state, owner = {}, 0, {}, [], "", 0
bus = Gio.bus_get_sync(Gio.BusType.SESSION)


def secret(path, session):
    _, value, kind = items[path]
    return (session, b"", value, kind)


def call(conn, sender, path, iface, method, args, inv):
    global count
    a = args.unpack()
    if method == "OpenSession":
        if a[0] != "plain":
            inv.return_dbus_error("org.freedesktop.DBus.Error.NotSupported", "plain only")
            return
        inv.return_value(GLib.Variant("(vo)", (GLib.Variant("s", ""), ROOT + "/session/s1")))
    elif method == "SearchItems":
        inv.return_value(GLib.Variant("(aoao)", ([p for p, i in items.items() if a[0].items() <= i[0].items()], [])))
    elif method == "Unlock":
        inv.return_value(GLib.Variant("(aoo)", (a[0], "/")))
    elif method == "GetSecrets":
        inv.return_value(GLib.Variant("(a{o(oayays)})", ({p: secret(p, a[1]) for p in a[0] if p in items},)))
    elif method == "ReadAlias":
        inv.return_value(GLib.Variant("(o)", (HOME,)))
    elif method == "CreateItem":
        attributes = a[0].get("org.freedesktop.Secret.Item.Attributes", {})
        path = next((p for p, i in items.items() if i[0] == attributes), None)
        if path is None:
            count += 1
            path = f"{HOME}/i{count}"
            export(path, "Item")
        items[path] = (attributes, bytes(a[1][2]), a[1][3])
        inv.return_value(GLib.Variant("(oo)", (path, "/")))
    elif method == "GetSecret":
        inv.return_value(GLib.Variant("((oayays))", (secret(path, a[0]),)))
    elif method == "Delete":
        items.pop(path, None)
        inv.return_value(GLib.Variant("(o)", ("/",)))
    else:
        inv.return_value(None)


def notify(conn, sender, path, iface, method, args, inv):
    global state, owner
    a = args.unpack()
    if method in ("AddNotification", "RemoveNotification") and state:
        inv.return_dbus_error("org.freedesktop.portal.Error.Failed", "broken")
        return
    if method == "Portal":
        if (state == "gone") != (a[0] == "gone"):
            owner = own() if state == "gone" else Gio.bus_unown_name(owner)
        state = a[0]
    elif method == "AddNotification":
        notes[a[0]] = a[1]
    elif method == "RemoveNotification":
        notes.pop(a[0], None)
    elif method == "Click":
        name = list(notes)[-1]
        bus.emit_signal(None, path, iface, "ActionInvoked", GLib.Variant("(ssav)", (name, notes[name]["default-action"], [])))
    inv.return_value(GLib.Variant("(as)", ([f"{n['title']}|{n.get('body', '')}" for n in notes.values()],)) if method == "Shown" else None)


def background(conn, sender, path, iface, method, args, inv):
    a = args.unpack()
    if method == "RequestBackground":
        asked.append((sender, f"{path}/request/{sender[1:].replace('.', '_')}/{a[1]['handle_token']}"))
        inv.return_value(GLib.Variant("(o)", (asked[-1][1],)))
        return
    who, handle = asked[-1 - a[0]]
    bus.emit_signal(who, handle, "org.freedesktop.portal.Request", "Response", GLib.Variant("(ua{sv})", (0, {"background": GLib.Variant("b", a[1])})))
    inv.return_value(None)


def get(conn, sender, path, iface, name):
    return {"Collections": lambda: GLib.Variant("ao", [HOME]), "Items": lambda: GLib.Variant("ao", list(items)),
            "Label": lambda: GLib.Variant("s", "test"), "Locked": lambda: GLib.Variant("b", False),
            "Attributes": lambda: GLib.Variant("a{ss}", items[path][0])}[name]()


def export(path, name):
    bus.register_object(path, NODE.lookup_interface("org.freedesktop.Secret." + name), call, get, None)


export(ROOT, "Service")
export(HOME, "Collection")
export(ROOT + "/session/s1", "Session")
bus.register_object(PORTAL, NODE.lookup_interface("org.freedesktop.portal.Notification"), notify, None, None)
bus.register_object(PORTAL, NODE.lookup_interface("org.freedesktop.portal.Background"), background, None, None)


def own():
    return Gio.bus_own_name_on_connection(bus, "org.freedesktop.portal.Desktop", 0, None, lambda *_: sys.exit(1))


owner = own()
loop = GLib.MainLoop()
Gio.bus_own_name_on_connection(bus, "org.freedesktop.secrets", 0, lambda *_: print("ready", flush=True), lambda *_: sys.exit(1))
loop.run()
