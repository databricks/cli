#!/usr/bin/env python3
"""
Print space-separated free TCP ports on the loopback interface.
Usage: free_port.py [count]

The ports are picked outside the kernel's ephemeral range. bind(("127.0.0.1", 0)) returns a port
from that range, so once this script released it, any other process could take it before the
test bound it: as its own bind(0) port, or as the source port of an outgoing connection. With
many acceptance tests running in parallel, each with its own test server and connections, that
happened often enough to fail tests with "bind: address already in use".

If too few such ports are free (an ephemeral range that covers almost everything), the rest come
from bind(0) as before.
"""

import errno
import random
import socket
import sys

# Candidate ports start at LOW: many local services listen below it. (The bind(0) fallback below
# can still return a lower port when the ephemeral range starts lower.)
LOW = 10000

# Kubernetes NodePorts: kube-proxy routes local connections to them even when nothing listens.
NODE_PORTS = range(30000, 32768)


def ephemeral_range():
    """Return the ephemeral port range as [low, high)."""
    try:
        with open("/proc/sys/net/ipv4/ip_local_port_range") as f:
            low, high = map(int, f.read().split())
            return low, high + 1
    except (OSError, ValueError):
        # Not Linux. Assume the default ephemeral ranges: they start at 49152 on macOS and
        # Windows, and 32768 covers both with room to spare.
        return 32768, 65536


def reserved_ports():
    """Return the ports Linux reserves for services that bind them later (ip_local_reserved_ports)."""
    reserved = set()
    try:
        with open("/proc/sys/net/ipv4/ip_local_reserved_ports") as f:
            for item in f.read().strip().split(","):
                if item:
                    first, _, last = item.partition("-")
                    reserved.update(range(int(first), int(last or first) + 1))
    except (OSError, ValueError):
        pass
    return reserved


def candidates():
    low, high = ephemeral_range()
    skip = reserved_ports()
    ports = [p for p in range(LOW, 65536) if not low <= p < high and p not in NODE_PORTS and p not in skip]
    random.shuffle(ports)
    return ports


def bind(family, host, port):
    """Return a socket bound to host:port, or the OSError if the bind fails.

    Errors that another port cannot fix (such as running out of file descriptors) are raised.
    """
    s = socket.socket(family)
    try:
        if family == socket.AF_INET6:
            s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
        s.bind((host, port))
    except OSError as e:
        # In use, or reserved (Windows excludes port ranges for Hyper-V).
        s.close()
        return e
    return s


ADDR_IN_USE = {errno.EADDRINUSE, getattr(errno, "WSAEADDRINUSE", errno.EADDRINUSE)}
# Windows reports Winsock codes in errno, so match both the CRT and the WSA value.
NO_FAMILY = {errno.EAFNOSUPPORT, getattr(errno, "WSAEAFNOSUPPORT", errno.EAFNOSUPPORT)}


def held_elsewhere(family, wildcard, port):
    """Report whether some address of the family holds port, by binding the wildcard address.

    kill_port.py matches listeners by port alone, so a port held on another address (127.0.0.2,
    ::1, a LAN address) is not ours to hand out. Only "address in use" counts: other errors (no
    IPv6, a policy against binding every interface) say nothing about the port.
    """
    try:
        s = bind(family, wildcard, port)
    except OSError as e:
        if e.errno in NO_FAMILY:
            return False
        raise
    if isinstance(s, OSError):
        return s.errno in ADDR_IN_USE
    s.close()
    return False


def take(port, sockets):
    """Bind 127.0.0.1:port (0 for any) and keep the socket if the port is usable."""
    # Probe IPv4 first: our own 127.0.0.1 socket would make the wildcard bind fail. Windows can
    # defer that conflict until listen(), so the 127.0.0.1 bind below stays the check there.
    if port and held_elsewhere(socket.AF_INET, "0.0.0.0", port):
        return False
    s = bind(socket.AF_INET, "127.0.0.1", port)
    if isinstance(s, OSError):
        return False
    port = s.getsockname()[1]
    if port in NODE_PORTS or held_elsewhere(socket.AF_INET6, "::", port):
        s.close()
        return False
    sockets.append(s)
    return True


def main():
    count = int(sys.argv[1]) if len(sys.argv) > 1 else 1

    # Keep every socket bound until all ports are picked, so that no port is returned twice.
    sockets = []
    for port in candidates():
        if len(sockets) >= count:
            break
        take(port, sockets)

    failures = 0
    while len(sockets) < count and failures < 100:
        if not take(0, sockets):
            failures += 1

    if len(sockets) < count:
        sys.exit(f"free_port.py: found only {len(sockets)} of {count} free ports")

    print(" ".join(str(s.getsockname()[1]) for s in sockets))

    for s in sockets:
        s.close()


if __name__ == "__main__":
    main()
