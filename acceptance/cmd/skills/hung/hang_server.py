"""A server that accepts connections and never answers, for the latency budget test.

Usage: hang_server.py PORT (0 picks a free port). It prints "port N" when it
listens and "connection" for every client.
"""

import socket
import sys

server = socket.socket()
server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
server.bind(("127.0.0.1", int(sys.argv[1])))
server.listen(16)
print("port", server.getsockname()[1], flush=True)
held = []
while True:
    held.append(server.accept()[0])
    print("connection", flush=True)
