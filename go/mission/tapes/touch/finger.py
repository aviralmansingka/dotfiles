import json, os, subprocess, sys, time, unicodedata

sock = ["tmux", "-S", os.environ["TOUCH_TMUX"]]
rows = 30


def tmux(*a):
    return subprocess.run(sock + list(a), capture_output=True, text=True, check=True).stdout


def width(s):
    return sum(2 if unicodedata.east_asian_width(c) in "WF" else 1 for c in s)


def screen():
    return tmux("capture-pane", "-p", "-t", "holo").split("\n")


def find(text):
    end = time.time() + 12
    while time.time() < end:
        for y, row in reversed(list(enumerate(screen()))):
            at = row.find(text)
            if at >= 0:
                return width(row[:at]) + 1 + width(text) // 2, y + 1
        time.sleep(0.1)
    sys.exit(f"{text!r} is not on screen:\n" + "\n".join(screen()))


def sgr(code, x, y, end="M"):
    raw = f"\x1b[<{code};{x};{y}{end}".encode()
    tmux("send-keys", "-t", "holo", "-H", *[f"{b:02x}" for b in raw])


def say(text):
    tmux("set", "-g", "@finger", text)


def place(at):
    return at if isinstance(at, list) else find(at)


def tap(at, label=None):
    x, y = place(at)
    say(f"tap {label or at}")
    time.sleep(0.5)
    sgr(0, x, y)
    time.sleep(0.08)
    sgr(0, x, y, "m")


def hold(at, label=None):
    x, y = place(at)
    say(f"hold {label or at}")
    time.sleep(0.4)
    sgr(0, x, y)
    time.sleep(0.8)
    sgr(0, x, y, "m")


def drag(at, dx, dy, label):
    x, y = place(at)
    say(label)
    n = max(abs(dx), abs(dy))
    sgr(0, x, y)
    for i in range(1, n + 1):
        time.sleep(0.03)
        sgr(32, x + dx * i // n, y + dy * i // n)
    sgr(0, x + dx, y + dy, "m")


def text(s):
    say(f"type {s}")
    for c in s:
        tmux("send-keys", "-t", "holo", "-l", c)
        time.sleep(0.06)


for step in json.load(open(sys.argv[1])):
    globals()[step[0]](*step[1:]) if step[0] != "wait" else find(step[1])
    time.sleep(1.3)
say("all steps done")
