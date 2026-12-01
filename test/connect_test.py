"""End-to-end test of `rtterm connect` against a real rtty device.

Drives the client in a pseudo-terminal, as a person would: login, window size
and resize, a large output through rtty's flow control, logout, the "~."
escape and an unknown device.

    printf '%s' "$DEVICE_ROOT_PASSWORD" | \
      RTTERM_SOCKET=/run/rtterm/rtterm.sock RTTERM_DEVICE=mydevice \
      uv run --with pexpect python test/connect_test.py

The password is read from standard input, so it isn't on a command line. The
device needs a way to print its window size: `stty size` where it exists, or
test/winsize.c (set RTTERM_WINSIZE to its path on the device). BusyBox
devices such as OpenWrt often have no stty.
"""
import os
import sys
import time

import pexpect

SOCK = os.environ.get("RTTERM_SOCKET", "/run/rtterm/rtterm.sock")
DEV = os.environ["RTTERM_DEVICE"]
WINSIZE = os.environ.get("RTTERM_WINSIZE", "stty size")
RTTERM = os.environ.get("RTTERM", "rtterm")
PW = sys.stdin.read().strip()
CMD = f"{RTTERM} connect -socket {SOCK} {DEV}"


def ok(label):
    print("ok  ", label, flush=True)


p = pexpect.spawn(CMD, dimensions=(30, 100), encoding="utf-8", timeout=15)
p.expect("login: "); ok("login prompt")
p.sendline("root"); p.expect("Password: "); p.sendline(PW)
p.expect("# "); ok("logged in")
p.sendline(f"{WINSIZE}; echo MARK-$((6*7))"); p.expect("30 100"); p.expect("MARK-42")
ok("window size 30x100 passed on")
p.setwinsize(40, 120); time.sleep(0.5)
p.sendline(WINSIZE); p.expect("40 120"); ok("resize to 40x120 passed on")
t = time.time()
p.sendline("dd if=/dev/urandom bs=1k count=64 2>/dev/null | hexdump -C; echo DONE-$((1+1))")
p.expect("DONE-2", timeout=60); ok(f"~280 KB of output through flow control in {time.time() - t:.1f} s")
p.sendline("exit"); p.expect(f"Connection to {DEV} closed."); p.expect(pexpect.EOF)
ok("logout closes the client")

q = pexpect.spawn(CMD, encoding="utf-8", timeout=15)
q.expect("login: "); q.send("\r"); time.sleep(0.3); q.send("~.")
q.expect("Disconnected."); q.expect(pexpect.EOF); ok("~. disconnects")

r = pexpect.spawn(f"{RTTERM} connect -socket {SOCK} no-such-device", encoding="utf-8", timeout=10)
r.expect("Device no-such-device isn't connected."); r.expect(pexpect.EOF)
ok("unknown device reported")
