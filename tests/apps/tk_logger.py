"""Xwayland test client: logs clicks (window coords) and typed text to a file. Usage: tk_logger.py OUTFILE."""

import sys
import tkinter as tk

out = open(sys.argv[1], "a", buffering=1)  # noqa: SIM115 - lives for the whole process
root = tk.Tk()
root.title("tk-logger")
root.geometry("1280x800+0+0")
canvas = tk.Canvas(root, bg="white", highlightthickness=0)
canvas.pack(fill="both", expand=True)
entry = tk.Entry(root)
entry.place(x=20, y=20, width=600)


def on_click(e: tk.Event) -> None:  # type: ignore[type-arg]
    out.write(f"click {e.num} {e.x_root} {e.y_root}\n")


def on_key(_: tk.Event) -> None:  # type: ignore[type-arg]
    out.write(f"text {entry.get()}\n")


canvas.bind("<ButtonPress>", on_click)
entry.bind("<KeyRelease>", on_key)
entry.focus_set()
out.write("ready\n")
root.mainloop()
