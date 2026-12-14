"""Single-threaded Linux launcher. Never exec the converter if setup fails."""

import ctypes as c
import errno
import os
import resource
import socket
import sys


class Comparison(c.Structure):
    _fields_ = [
        ("arg", c.c_uint),
        ("op", c.c_int),
        ("a", c.c_uint64),
        ("b", c.c_uint64),
    ]


def restrict_sockets():
    # libseccomp translates the syscall names for the native architecture.
    lib = c.CDLL("libseccomp.so.2")
    lib.seccomp_init.argtypes = [c.c_uint32]
    lib.seccomp_init.restype = c.c_void_p
    lib.seccomp_syscall_resolve_name.argtypes = [c.c_char_p]
    lib.seccomp_rule_add_array.argtypes = [
        c.c_void_p,
        c.c_uint32,
        c.c_int,
        c.c_uint,
        c.POINTER(Comparison),
    ]
    lib.seccomp_load.argtypes = [c.c_void_p]
    lib.seccomp_release.argtypes = [c.c_void_p]
    allow = 0x7FFF0000  # SCMP_ACT_ALLOW
    deny = 0x00050000 | errno.EPERM  # SCMP_ACT_ERRNO
    ctx = lib.seccomp_init(allow)
    if not ctx:
        raise RuntimeError("Cannot initialize converter isolation")
    try:
        # Local IPC is required by LibreOffice. Prevent asynchronous socket
        # creation via io_uring too. The filter survives exec and fork.
        nonlocal_family = Comparison(0, 1, socket.AF_UNIX, 0)  # SCMP_CMP_NE
        for name, condition in (
            (b"socket", nonlocal_family),
            (b"io_uring_setup", None),
        ):
            number = lib.seccomp_syscall_resolve_name(name)
            if (
                number < 0
                or lib.seccomp_rule_add_array(
                    ctx,
                    deny,
                    number,
                    int(condition is not None),
                    c.byref(condition) if condition is not None else None,
                )
                != 0
            ):
                raise RuntimeError("Cannot configure converter isolation")
        if lib.seccomp_load(ctx) != 0:
            raise RuntimeError("Cannot enforce converter isolation")
    finally:
        lib.seccomp_release(ctx)


def limit(kind, cap):
    soft, hard = resource.getrlimit(kind)
    bound = min(n for n in (soft, hard, cap) if n != resource.RLIM_INFINITY)
    resource.setrlimit(kind, (bound, bound))


if __name__ == "__main__":
    limit(resource.RLIMIT_FSIZE, 128 << 20)
    limit(resource.RLIMIT_AS, 3 << 30)
    limit(resource.RLIMIT_CORE, 0)
    restrict_sockets()
    os.execvp(sys.argv[1], sys.argv[1:])
