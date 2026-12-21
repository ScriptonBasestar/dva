#!/usr/bin/env python3
"""Hold installer destination locks while the existing transaction runs."""
import fcntl
import os
from pathlib import Path
import signal
import stat
import sys
import time

local, go_dir, source, binary = sys.argv[1:]
dirs = (local, go_dir)
deadline = time.monotonic() + 3600
locks = []
try:
    for directory in sorted(set(dirs)):
        path = str(Path(directory) / ".dva-install.lock")
        fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
        locks.append(fd)
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
            sys.exit(f"make install: unsafe lock {path}")
        warned = False
        while True:
            try:
                fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if not warned:
                    print(f"make install: waiting for DVA users: {path}", file=sys.stderr, flush=True)
                    warned = True
                if time.monotonic() >= deadline:
                    sys.exit(f"make install: timed out waiting for {path}")
                time.sleep(0.1)
    # The shell owns the same open file descriptions through its EXIT trap.
    for fd in locks:
        os.set_inheritable(fd, True)
    transaction = Path(__file__).with_name("install_transaction.sh")
    # Python ignores SIGPIPE. Shell producers in the version probe must
    # terminate normally when head closes the pipe after the first line.
    signal.signal(signal.SIGPIPE, signal.SIG_DFL)
    os.execv("/bin/sh", ["sh", str(transaction), local, go_dir, source, binary])
finally:
    for fd in locks:
        os.close(fd)
