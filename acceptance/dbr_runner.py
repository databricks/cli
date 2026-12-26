# Databricks notebook source

# This notebook runs CLI acceptance tests on a DBR cluster.
# It is meant to be submitted as a job task from the TestDbrAcceptance* tests.
#
# The notebook expects the following parameters:
# - archive_path: Path to the archive.tar.gz file in the workspace
# - test_type: "cloud" (real workspace) or "local" (fake server)
# - cloud_env: Cloud environment (e.g., "aws", "azure", "gcp"); cloud tests only
# - test_filter: Optional regex filter for test names (e.g., "bundle/generate")
# - test_default_warehouse_id: Default SQL warehouse ID
# - test_default_cluster_id: Default cluster ID
# - test_instance_pool_id: Instance pool ID
# - test_metastore_id: Unity Catalog metastore ID
# - test_sp_application_id: Service principal application ID
# - debug_log_path: Workspace path for the debug log file (pre-created by the test runner)
# - test_output_path: Workspace path for the gzipped `go test -json` output, which the test runner downloads for CI
# - workspace_tmp_root: FUSE path for test directories (deleted by the test runner after the job)

import gzip
import io
import json
import os
import platform
import subprocess
import tarfile
from pathlib import Path

# COMMAND ----------


def get_workspace_client():
    """Get the workspace client using dbruntime context."""
    from databricks.sdk import WorkspaceClient

    return WorkspaceClient()


def get_auth_token():
    """Get the authentication token from the notebook context."""
    from dbruntime.databricks_repl_context import get_context

    ctx = get_context()
    return ctx.apiToken


def get_workspace_url():
    """Get the workspace URL from spark config."""
    url = spark.conf.get("spark.databricks.workspaceUrl")
    if not url.startswith("https://"):
        url = "https://" + url
    return url


def upload_file(data: bytes, workspace_path: str, what: str):
    """Upload a file once via the workspace API."""
    # Streaming it through FUSE line by line made multi-MB logs fail the task with AsyncFlushFailedException.
    from databricks.sdk.service.workspace import ImportFormat

    # The tests' return code must decide the task, so a failed upload only warns.
    try:
        get_workspace_client().workspace.upload(
            workspace_path, io.BytesIO(data), format=ImportFormat.AUTO, overwrite=True
        )
    except Exception as e:
        print(f"WARNING: failed to upload the {what} to {workspace_path}: {e}")


def upload_debug_log(local_log_path: Path, debug_log_path: str):
    # The workspace import API rejects content over 10 MB, so keep the log's tail.
    upload_file(local_log_path.read_bytes()[-9 * 1024 * 1024 :], debug_log_path, "debug log")


def upload_test_output(local_json_path: Path, test_output_path: str):
    # Compressed, since the workspace import API rejects content over 10 MB and the json is several times the log.
    try:
        data = gzip.compress(local_json_path.read_bytes())
    except Exception as e:
        print(f"WARNING: failed to read the test output {local_json_path}: {e}")
        return
    upload_file(data, test_output_path, "test output")


def output_text(line: str):
    r"""The text a `go test -json` line stands for, and whether it is a json event to keep.

    >>> output_text('{"Action": "output", "Test": "T", "Output": "=== RUN   T\\n"}\n')
    ('=== RUN   T\n', True)
    >>> output_text('{"Action": "pass", "Test": "T"}\n')
    ('', True)
    >>> output_text("# github.com/databricks/cli/acceptance\n")
    ('# github.com/databricks/cli/acceptance\n', False)
    >>> output_text("42\n")
    ('42\n', False)
    """
    try:
        event = json.loads(line)
    except ValueError:
        return line, False
    if not isinstance(event, dict):
        return line, False
    return event.get("Output", ""), True


# COMMAND ----------


def extract_archive(archive_path: str) -> Path:
    """Extract the archive to the home directory."""
    import uuid

    home = Path.home()
    unique_id = uuid.uuid4().hex[:8]
    extract_dir = home / f"acceptance_test_{unique_id}"

    extract_dir.mkdir(parents=True, exist_ok=True)

    print(f"Extracting archive from {archive_path} to {extract_dir}")

    # The archive_path may be a FUSE path (with /Workspace prefix) or an API path.
    # The workspace API expects paths without the /Workspace prefix.
    api_path = archive_path
    api_path = api_path.removeprefix("/Workspace")

    w = get_workspace_client()

    # Download the archive to a temp location (use unique name to avoid conflicts)
    temp_archive = home / f"archive_{unique_id}.tar.gz"
    with open(temp_archive, "wb") as f:
        resp = w.workspace.download(api_path)
        f.write(resp.read())

    # Extract the archive
    with tarfile.open(temp_archive, "r:gz") as tar:
        tar.extractall(path=extract_dir)

    # Clean up temp archive (use missing_ok for FUSE filesystem quirks)
    temp_archive.unlink(missing_ok=True)

    print(f"Archive extracted to {extract_dir}")
    return extract_dir


# COMMAND ----------


def setup_environment(extract_dir: Path) -> dict:
    """Set up the environment variables for running tests."""
    env = os.environ.copy()

    # Determine architecture
    machine = platform.machine().lower()
    if machine in ("x86_64", "amd64"):
        arch = "amd64"
    elif machine in ("aarch64", "arm64"):
        arch = "arm64"
    else:
        raise ValueError(f"Unsupported architecture: {machine}")

    print(f"Detected architecture: {arch}")

    # Set up PATH to include our binaries
    bin_dir = extract_dir / "bin" / arch
    go_bin_dir = bin_dir / "go" / "bin"

    # Serverless does not guarantee the driver CPU architecture, so it may run one
    # the archive was not built for. Fail with the detected architecture instead of
    # a bare "FileNotFoundError: 'go'" that hides which architecture was missing.
    if not (go_bin_dir / "go").is_file():
        raise RuntimeError(
            f"no Go toolchain for architecture {arch!r} (platform.machine()={machine!r}) "
            f"in the test archive at {go_bin_dir}"
        )

    path_entries = [
        str(go_bin_dir),
        str(bin_dir),
        env.get("PATH", ""),
        # Last, so python3 stays the system interpreter; uv finds python3.10 here for UV_PYTHON=3.10.
        str(bin_dir / "python" / "bin"),
    ]
    env["PATH"] = os.pathsep.join(path_entries)

    # Set GOROOT for the Go installation
    env["GOROOT"] = str(bin_dir / "go")

    # Set up authentication
    env["DATABRICKS_HOST"] = get_workspace_url()
    env["DATABRICKS_TOKEN"] = get_auth_token()

    # Disable telemetry for tests. Just for a marginally faster test execution.
    env["DATABRICKS_CLI_TELEMETRY_DISABLED"] = "true"

    # Serverless refuses IPv4 loopback connections to most ports (including every
    # kernel-assigned one) but allows IPv6 loopback, so local test servers use ::1.
    env["DATABRICKS_TEST_LOOPBACK_HOST"] = "::1"

    return env


# COMMAND ----------


class TestResult:
    """Holds the result of running tests."""

    def __init__(self, return_code: int, stdout: str, stderr: str):
        self.return_code = return_code
        self.stdout = stdout
        self.stderr = stderr


def run_tests(
    extract_dir: Path,
    env: dict,
    test_type: str,
    workspace_tmp_root: str,
    test_filter: str = "",
    cloud_env: str = "",
    test_default_warehouse_id: str = "",
    test_default_cluster_id: str = "",
    test_instance_pool_id: str = "",
    test_metastore_id: str = "",
    test_user_email: str = "",
    test_sp_application_id: str = "",
    debug_log_path: str = "",
    test_output_path: str = "",
) -> TestResult:
    """Run CLI acceptance tests."""
    cli_dir = extract_dir / "cli"

    local_log_path = extract_dir / "debug.log"
    local_json_path = extract_dir / "test-output.json"

    cmd = [
        "go",
        "test",
        "./acceptance",
        "-timeout",
        "14400s",
        "-json",
        "-workspace-tmp-dir",
        "-workspace-tmp-root",
        workspace_tmp_root,
    ]

    if test_filter:
        cmd.extend(["-run", f"^TestAccept/{test_filter}"])
    else:
        cmd.extend(["-run", "^TestAccept"])

    if test_type == "local":
        # Local tests run against the fake server; CLOUD_ENV would switch them to the real workspace.
        env.pop("CLOUD_ENV", None)
    else:
        # Cloud tests: run with CLOUD_ENV set and workspace access
        env["CLOUD_ENV"] = cloud_env

    if test_default_warehouse_id:
        env["TEST_DEFAULT_WAREHOUSE_ID"] = test_default_warehouse_id
    if test_default_cluster_id:
        env["TEST_DEFAULT_CLUSTER_ID"] = test_default_cluster_id
    if test_instance_pool_id:
        env["TEST_INSTANCE_POOL_ID"] = test_instance_pool_id
    if test_metastore_id:
        env["TEST_METASTORE_ID"] = test_metastore_id
    if test_user_email:
        env["TEST_USER_EMAIL"] = test_user_email
    if test_sp_application_id:
        env["TEST_SP_APPLICATION_ID"] = test_sp_application_id

    # Write header to debug log
    with open(local_log_path, "w") as log_file:
        log_file.write(f"Command: {' '.join(cmd)}\n")
        log_file.write(f"Working directory: {cli_dir}\n")
        log_file.write(f"Test type: {test_type}\n")
        log_file.write(f"CLOUD_ENV: {env.get('CLOUD_ENV', '')}\n")
        log_file.write(f"Test filter: {test_filter or '(all tests)'}\n")
        log_file.write(f"PATH: {env.get('PATH', '')[:200]}...\n")
        log_file.write(f"GOROOT: {env.get('GOROOT', '')}\n")
        log_file.write("\n" + "=" * 60 + "\n")
        log_file.write("TEST OUTPUT:\n")
        log_file.write("=" * 60 + "\n")
    print(f"Running command: {' '.join(cmd)}")
    print(f"Working directory: {cli_dir}")
    print(f"Test type: {test_type}")
    print(f"CLOUD_ENV: {env.get('CLOUD_ENV', '')}")
    print(f"Test filter: {test_filter or '(all tests)'}")
    print("Go version: ", end="", flush=True)

    # Print Go version for debugging
    subprocess.run(["go", "version"], cwd=cli_dir, env=env)

    print(f"PATH: {env.get('PATH', '')[:200]}...")
    print(f"GOROOT: {env.get('GOROOT', '')}")

    print("\n" + "=" * 60)
    print("TEST OUTPUT (streaming):")
    print("=" * 60, flush=True)

    # Run tests with streaming output using Popen.
    # Merge stderr into stdout for simpler streaming.
    process = subprocess.Popen(
        cmd,
        cwd=cli_dir,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        bufsize=1,  # Line buffered
    )

    # Collect output while streaming it as text and write to debug log; keep the json events for CI.
    output_lines = []
    try:
        with open(local_log_path, "a") as log_file, open(local_json_path, "w") as json_file:
            for line in process.stdout:
                text, is_event = output_text(line)
                if is_event:
                    json_file.write(line)
                print(text, end="", flush=True)
                output_lines.append(text)
                log_file.write(text)

        process.wait()

        # Write footer to debug log
        with open(local_log_path, "a") as log_file:
            log_file.write("\n" + "=" * 60 + "\n")
            log_file.write(f"Tests finished with return code: {process.returncode}\n")
            log_file.write("=" * 60 + "\n")
    finally:
        # Upload even if streaming failed, so a crashed run still leaves its partial log and test output.
        upload_debug_log(local_log_path, debug_log_path)
        if local_json_path.exists():
            upload_test_output(local_json_path, test_output_path)
    stdout = "".join(output_lines)

    print("\n" + "=" * 60)
    print(f"Tests finished with return code: {process.returncode}")
    print("=" * 60)

    return TestResult(process.returncode, stdout, "")


# COMMAND ----------


def main():
    """Main entry point for the notebook."""
    # Get parameters from widgets
    dbutils.widgets.text("archive_path", "")
    dbutils.widgets.text("test_type", "")
    dbutils.widgets.text("cloud_env", "")
    dbutils.widgets.text("test_filter", "")
    dbutils.widgets.text("test_default_warehouse_id", "")
    dbutils.widgets.text("test_default_cluster_id", "")
    dbutils.widgets.text("test_instance_pool_id", "")
    dbutils.widgets.text("test_metastore_id", "")
    dbutils.widgets.text("test_user_email", "")
    dbutils.widgets.text("test_sp_application_id", "")
    dbutils.widgets.text("debug_log_path", "")
    dbutils.widgets.text("workspace_tmp_root", "")
    dbutils.widgets.text("test_output_path", "")

    archive_path = dbutils.widgets.get("archive_path")
    test_type = dbutils.widgets.get("test_type")
    cloud_env = dbutils.widgets.get("cloud_env")
    test_filter = dbutils.widgets.get("test_filter")
    test_default_warehouse_id = dbutils.widgets.get("test_default_warehouse_id")
    test_default_cluster_id = dbutils.widgets.get("test_default_cluster_id")
    test_instance_pool_id = dbutils.widgets.get("test_instance_pool_id")
    test_metastore_id = dbutils.widgets.get("test_metastore_id")
    test_user_email = dbutils.widgets.get("test_user_email")
    test_sp_application_id = dbutils.widgets.get("test_sp_application_id")
    debug_log_path = dbutils.widgets.get("debug_log_path")
    workspace_tmp_root = dbutils.widgets.get("workspace_tmp_root")
    test_output_path = dbutils.widgets.get("test_output_path")

    if not archive_path:
        raise ValueError("archive_path parameter is required")
    if test_type not in ("cloud", "local"):
        raise ValueError(f"test_type must be 'cloud' or 'local', got {test_type!r}")
    if test_type == "cloud" and not cloud_env:
        raise ValueError("cloud_env parameter is required for cloud tests")
    if not debug_log_path:
        raise ValueError("debug_log_path parameter is required")
    if not workspace_tmp_root:
        raise ValueError("workspace_tmp_root parameter is required")
    if not test_output_path:
        raise ValueError("test_output_path parameter is required")

    print("=" * 60)
    print(f"DBR Test Runner ({test_type})")
    print("=" * 60)
    print(f"Archive path: {archive_path}")
    print(f"Cloud environment: {cloud_env or '(none)'}")
    print(f"Test filter: {test_filter or '(none)'}")
    print("=" * 60)

    # Extract the archive
    extract_dir = extract_archive(archive_path)

    # Set up the environment
    env = setup_environment(extract_dir)

    # Run the tests
    result = run_tests(
        extract_dir=extract_dir,
        env=env,
        test_type=test_type,
        test_filter=test_filter,
        cloud_env=cloud_env,
        test_default_warehouse_id=test_default_warehouse_id,
        test_default_cluster_id=test_default_cluster_id,
        test_instance_pool_id=test_instance_pool_id,
        test_metastore_id=test_metastore_id,
        test_user_email=test_user_email,
        test_sp_application_id=test_sp_application_id,
        debug_log_path=debug_log_path,
        workspace_tmp_root=workspace_tmp_root,
        test_output_path=test_output_path,
    )

    print("=" * 60)
    print(f"Tests completed with return code: {result.return_code}")
    print("=" * 60)

    if result.return_code != 0:
        # Include relevant output in the exception for debugging
        stdout_preview = result.stdout[-100000:] if result.stdout else "(no stdout)"
        stderr_preview = result.stderr[-100000:] if result.stderr else "(no stderr)"
        error_msg = f"""{test_type.capitalize()} tests failed with return code {result.return_code}

=== STDOUT (last 100000 chars) ===
{stdout_preview}

=== STDERR (last 100000 chars) ===
{stderr_preview}
"""
        raise Exception(error_msg)


# COMMAND ----------

if __name__ == "__main__":
    main()
