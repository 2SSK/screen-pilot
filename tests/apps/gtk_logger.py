"""Native Wayland test client (GTK4): logs clicks (window coords) and typed text. Usage: gtk_logger.py OUTFILE."""

import sys

import gi

gi.require_version("Gtk", "4.0")
from gi.repository import Gtk  # noqa: E402

out = open(sys.argv[1], "a", buffering=1)  # noqa: SIM115 - lives for the whole process


def activate(app: Gtk.Application) -> None:
    win = Gtk.ApplicationWindow(application=app, title="gtk-logger")
    box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL)
    entry = Gtk.Entry()
    area = Gtk.DrawingArea(vexpand=True, hexpand=True)
    box.append(entry)
    box.append(area)
    win.set_child(box)

    click = Gtk.GestureClick(button=0)

    def pressed(g: Gtk.GestureClick, _n: int, x: float, y: float) -> None:
        out.write(f"click {g.get_current_button()} {x:.0f} {y:.0f}\n")

    click.connect("pressed", pressed)
    area.add_controller(click)
    entry.connect("changed", lambda e: out.write(f"text {e.get_text()}\n"))
    win.present()
    entry.grab_focus()
    out.write("ready\n")


app = Gtk.Application(application_id="dev.screenpilot.gtklogger")
app.connect("activate", activate)
app.run([])
