#!/usr/bin/env python3
"""
Run a command with some of its standard streams on a pseudo-terminal.

Usage: pty_run.py [--stdout FILE] [--answer PROMPT=REPLY]... [--answer-delay SECONDS] [--wait-for TEXT] [--timeout SECONDS] -- COMMAND...

stdin and stderr are always the pty. stdout is the pty too, unless --stdout
redirects it to FILE. Each time the terminal output shows PROMPT, the helper
types REPLY followed by Enter, once per --answer. With --answer-delay it
waits that long after PROMPT shows before it types, as a person reading it
would: the CLI discards a reply to the aitools question typed right after it
showed (typedAheadWindow in cmd/aitools/autoinstall_ask.go).

With --wait-for, the helper reports whether TEXT appeared on the terminal
before the command exited or the timeout passed. If TEXT appears, the helper
kills the command rather than answer it. It prints one line:

    "<TEXT>" shown: yes|no

followed by "exit code: N" when the command exited on its own. The
terminal output is written to pty.log in the current directory.

Unix only: Python's pty module does not support Windows.
"""

import argparse
import fcntl
import os
import pty
import select
import signal
import struct
import subprocess
import termios
import time


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--stdout")
    parser.add_argument("--answer", action="append", default=[])
    parser.add_argument("--answer-delay", type=float, default=0)
    parser.add_argument("--wait-for")
    parser.add_argument("--timeout", type=float, default=30)
    parser.add_argument("command", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    command = args.command
    if command and command[0] == "--":
        command = command[1:]
    if not command:
        parser.error("no command")

    answers = []
    for a in args.answer:
        prompt, _, reply = a.partition("=")
        answers.append((prompt, reply))

    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 120, 0, 0))

    stdout = slave
    stdout_file = None
    if args.stdout:
        stdout_file = open(args.stdout, "wb")
        stdout = stdout_file

    proc = subprocess.Popen(
        command,
        stdin=slave,
        stdout=stdout,
        stderr=slave,
        start_new_session=True,
        close_fds=True,
    )
    os.close(slave)
    if stdout_file:
        stdout_file.close()

    output = b""
    # Where the search for the next prompt starts.
    searched = 0
    shown = False
    eof = False
    deadline = time.monotonic() + args.timeout
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            break
        ready, _, _ = select.select([master], [], [], min(remaining, 0.1))
        if ready:
            try:
                data = os.read(master, 65536)
            except OSError:
                data = b""
            if not data:
                eof = True
                break
            output += data
        text = output.decode("utf-8", errors="replace")
        if args.wait_for and args.wait_for in text:
            shown = True
            break
        if answers and answers[0][0] in text[searched:]:
            prompt, reply = answers.pop(0)
            searched = text.index(prompt, searched) + len(prompt)
            time.sleep(args.answer_delay)
            os.write(master, reply.encode() + b"\r")
        if not ready and proc.poll() is not None:
            break

    if eof:
        # The pty ends when the command closes its streams, which can be
        # slightly before the command can be reaped.
        try:
            proc.wait(timeout=max(deadline - time.monotonic(), 0))
        except subprocess.TimeoutExpired:
            pass
    exited = proc.poll() is not None
    if not exited:
        os.killpg(proc.pid, signal.SIGKILL)
    code = proc.wait()
    os.close(master)

    with open("pty.log", "wb") as f:
        f.write(output)

    if args.wait_for:
        print(f'"{args.wait_for}" shown: {"yes" if shown else "no"}')
    if exited:
        print(f"exit code: {code}")
    elif not shown:
        print(f"timed out after {args.timeout:g}s")


if __name__ == "__main__":
    main()
