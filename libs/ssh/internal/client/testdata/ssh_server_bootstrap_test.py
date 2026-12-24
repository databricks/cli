#!/usr/bin/env python3
"""Test notebook linger helpers without importing Databricks runtime dependencies."""

import importlib.util
import os
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, call, patch


def load_bootstrap():
    source = Path(__file__).resolve().parents[1] / "ssh-server-bootstrap.py"
    spec = importlib.util.spec_from_file_location("ssh_server_bootstrap", source)
    bootstrap = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(bootstrap)
    return bootstrap


class LingerTest(unittest.TestCase):
    def test_wait_for_detached_descendants(self):
        bootstrap = load_bootstrap()

        cases = {
            "no children": ([[]], [ChildProcessError()], [], 0),
            "child awaiting adoption": ([[], ["42"], []], [None, ChildProcessError()], [0, 1], 2),
            "exited child awaiting reaping": ([[], []], [object(), ChildProcessError()], [0], 1),
            "adopted child": ([["42"], []], [ChildProcessError()], [0], 1),
            "pending adoption spans multiple polls": (
                [[], [], ["42"], []],
                [None, None, ChildProcessError()],
                [0, 1, 2],
                2,
            ),
            "pending adoption report interval": ([[], [], []], [None, None, ChildProcessError()], [0, 300], 2),
        }
        for name, (survivors, children, timestamps, report_count) in cases.items():
            with self.subTest(name=name):
                mock_os = SimpleNamespace(P_ALL=0, WEXITED=1, WNOHANG=2, WNOWAIT=4, waitid=Mock(side_effect=children))
                mock_time = SimpleNamespace(monotonic=Mock(side_effect=timestamps), sleep=Mock())
                mock_descendants = Mock(side_effect=survivors)
                # Nested with-statements rather than a parenthesized context
                # manager so the test also parses on older interpreters.
                with patch.object(bootstrap, "os", mock_os):
                    with patch.object(bootstrap, "time", mock_time):
                        with patch.object(bootstrap, "detached_descendants", mock_descendants):
                            with patch("builtins.print") as mock_print:
                                bootstrap.wait_for_detached_descendants(123)

                self.assertEqual(mock_descendants.call_args_list, [call(123)] * len(survivors))
                self.assertEqual(
                    mock_os.waitid.call_args_list,
                    [call(mock_os.P_ALL, 0, mock_os.WEXITED | mock_os.WNOHANG | mock_os.WNOWAIT)] * len(children),
                )
                self.assertEqual(
                    mock_time.sleep.call_args_list, [call(bootstrap.LINGER_POLL_SECONDS)] * (len(survivors) - 1)
                )
                self.assertEqual(mock_time.monotonic.call_count, len(timestamps))
                self.assertEqual(mock_print.call_count, report_count + 1)
                self.assertIn("No detached processes left", mock_print.call_args[0][0])


class ServerArgsTest(unittest.TestCase):
    """The notebook passes the job's parameters on to the server, which records them in metadata.json."""

    def server_args(self, widgets):
        bootstrap = load_bootstrap()
        # The globals the notebook runtime provides.
        client = Mock()
        client.current_user.me.return_value.user_name = "me@example.test"
        bootstrap.WorkspaceClient = Mock(return_value=client)
        bootstrap.get_context = Mock(
            return_value=SimpleNamespace(workspaceUrl="https://workspace.test", apiToken="token", clusterId="cluster-1")
        )
        values = {
            "secretScopeName": "scope",
            "authorizedKeySecretName": "client-public-key",
            "version": "1.0.0",
            "sessionId": "conn",
            "serverless": "true",
            **widgets,
        }
        bootstrap.dbutils = SimpleNamespace(widgets=SimpleNamespace(get=lambda name: values.get(name, "")))
        bootstrap.spark = Mock()

        proc = Mock(pid=4242, stdout=iter([]), wait=Mock(return_value=0))
        # Nested with-statements rather than a parenthesized context
        # manager so the test also parses on older interpreters.
        with patch.dict(os.environ):
            with patch("platform.machine", return_value="x86_64"):
                with patch("builtins.open", side_effect=OSError("no /Workspace")):
                    with patch("subprocess.Popen", return_value=proc) as popen:
                        with patch.object(bootstrap, "kill_server_group"):
                            with patch.object(bootstrap, "kill_all_children"):
                                with patch("builtins.print"):
                                    bootstrap.run_ssh_server()
        return popen.call_args[0][0]

    def test_lifecycle_settings(self):
        args = self.server_args({"maxClients": "3", "shutdownDelay": "5m0s", "serverTimeout": "2h0m0s"})
        self.assertEqual(args[1:4], ["ssh", "server", "--cluster=cluster-1"])
        self.assertIn("--max-clients=3", args)
        self.assertIn("--shutdown-delay=5m0s", args)
        self.assertIn("--server-timeout=2h0m0s", args)

    def test_without_server_timeout(self):
        # A run submitted without the parameter, by a client that predates it, still starts.
        args = self.server_args({"maxClients": "3", "shutdownDelay": "5m0s"})
        self.assertFalse([arg for arg in args if arg.startswith("--server-timeout")], args)


if __name__ == "__main__":
    unittest.main()
