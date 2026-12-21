#!/usr/bin/env python3
"""Hold installer destination locks while the existing transaction runs."""
import fcntl
import os
from pathlib import Path
import stat
import subprocess
import sys
import time

local, go_dir, source, make = sys.argv[1:]
if not go_dir:
    go_dir = os.environ.get("GOBIN") or subprocess.check_output(["go", "env", "GOBIN"], text=True).strip()
    if not go_dir:
        go_dir = subprocess.check_output(["go", "env", "GOPATH"], text=True).strip().split(os.pathsep)[0]
        if not go_dir:
            sys.exit("make install: empty GOPATH")
        go_dir = str(Path(go_dir) / "bin")
dirs = []
for item in (local, go_dir):
    path = Path(item)
    path.mkdir(parents=True, exist_ok=True)
    dirs.append(str(path.resolve(strict=True)))
locks = []
try:
    for directory in sorted(set(dirs)):
        path = str(Path(directory) / ".dva-install.lock")
        fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
        locks.append(fd)
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
            sys.exit(f"make install: unsafe lock {path}")
        deadline = time.monotonic() + 3600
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
    result = subprocess.run([make, "--no-print-directory", "install-binary-locked", "LOCAL_BIN_DIR=" + dirs[0],
                             "GO_BIN_DIR=" + dirs[1], "INSTALL_SOURCE=" + source], pass_fds=tuple(locks))
    sys.exit(result.returncode)
finally:
    for fd in locks:
        os.close(fd)
