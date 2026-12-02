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

# Ports below LOW are left alone: many local services listen there.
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


def bind(host, port):
    """Return a socket bound to host:port, or the OSError if that fails."""
    try:
        s = socket.socket(socket.AF_INET6 if ":" in host else socket.AF_INET)
    except OSError as e:
        return e
    try:
        s.bind((host, port))
    except OSError as e:
        # In use, or reserved (Windows excludes port ranges for Hyper-V).
        s.close()
        return e
    return s


def free_on_ipv6(port):
    """Report whether nothing holds [::1]:port.

    A listener there would be reaped along with the test's own by kill_port.py, and clients that
    resolve localhost to ::1 would reach it. Without IPv6 loopback there is nothing to collide with.
    """
    s = bind("::1", port)
    if isinstance(s, OSError):
        return s.errno in (errno.EADDRNOTAVAIL, errno.EAFNOSUPPORT)
    s.close()
    return True


def take(port, sockets):
    """Bind 127.0.0.1:port (0 for any) and keep the socket if the port is usable."""
    s = bind("127.0.0.1", port)
    if isinstance(s, OSError):
        return
    port = s.getsockname()[1]
    if port in NODE_PORTS or not free_on_ipv6(port):
        s.close()
        return
    sockets.append(s)


def main():
    count = int(sys.argv[1]) if len(sys.argv) > 1 else 1

    # Keep every socket bound until all ports are picked, so that no port is returned twice.
    sockets = []
    for port in candidates():
        if len(sockets) >= count:
            break
        take(port, sockets)

    for _ in range(100):
        if len(sockets) >= count:
            break
        take(0, sockets)

    if len(sockets) < count:
        sys.exit(f"free_port.py: found only {len(sockets)} of {count} free ports")

    print(" ".join(str(s.getsockname()[1]) for s in sockets))

    for s in sockets:
        s.close()


if __name__ == "__main__":
    main()
