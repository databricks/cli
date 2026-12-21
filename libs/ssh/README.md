## SSH Tunnel for Databricks

The SSH tunnel lets customers connect any IDE to Databricks compute to run and debug all code - including non-Spark/ML - with environment parity, and simple setup.

## Compute Requirements
- Serverless compute, which is the default when `--cluster` is omitted, or
- A cluster in Dedicated access mode assigned to a single user, not to a group.

`ValidateClusterAccess` (`internal/client/client.go`) rejects every other access mode up front,
for terminal SSH sessions as well as for IDE Remote Development: the tunnel runs as a job that
attaches as a single user. Standard access mode (`USER_ISOLATION`), Dedicated-to-a-group, and
no-isolation clusters all fail with `cluster '<id>' must be a dedicated single-user cluster`.

## Network Requirements

The server is the Linux build of the CLI with the client's version. The client downloads it and
uploads it to `/Workspace/Users/<me>/.databricks/ssh-tunnel/<version>/` once per version (a
development build uploads again only when its release archive differs from the one last
uploaded, or the binary is missing), so the machine running `ssh connect` needs to reach one of:

- GitHub (`github.com` and `release-assets.githubusercontent.com`), which serves the CLI release
  archives, or
- PyPI (`pypi.org` and `files.pythonhosted.org`), which serves the CLI wheels of the `databricks`
  package. The client falls back to it when the GitHub download fails, and prints a warning that
  names the index host. It takes the release's own wheel file, by its exact name, and only if it
  matches the SHA-256 digest the index lists.

On a network that reaches neither, set `DATABRICKS_SSH_PYPI_INDEX_URL` to the HTTPS index URL of a
PyPI mirror, for example `https://mirror.example.com/simple`. The binary from that index runs as
the SSH server on your compute and is checked only against the digest the same index lists, so
name an index you trust for that. pip's own settings (`PIP_INDEX_URL`, pip config files) are not
read. Credentials in the index URL are sent only to the index host.

The variable has to be set for the process that runs `ssh connect`. For a host configured by
`ssh setup` that is the `ssh` client, or the IDE that starts it, which may not see the variables
of your shell profile. The upload happens once per CLI version and workspace, so running
`databricks ssh connect` once from a shell that has the variable set is enough for that workspace
until the next CLI upgrade.

Development builds are not published, so they need `--releases-dir` (see [Development](#development)).

## Usage
A. With local ssh config setup:
```shell
databricks ssh setup --name=hello --cluster=id # one time only
ssh hello # use system SSH client to create a session
```
B. Spawn an ssh session directly:
```shell
databricks ssh connect --cluster=id
```

### Connection names and host keys

`--name` is a stable handle for serverless compute, not a live session id: connecting with a
name reuses the SSH server still running under it, and starts a new one on the same name once
the previous server has shut down (`--shutdown-delay` after its last client disconnects).

Both cases verify the server's host key. The server generates the key on first use, keeps it in
the user's keys secret scope in the workspace, under the name of its session, and reuses it for
every `sshd` it launches, so the workspace is the authority on the key. The client reads it
from there and pins it in
`~/.databricks/ssh-tunnel-known-hosts/<name>` before each connection, and points ssh at that
file with `StrictHostKeyChecking yes`. Tunnel host keys therefore never land in
`~/.ssh/known_hosts`, where a name - unique only within one workspace - would collide with an
entry left by other compute.

### The keys secret scope

The CLI keeps the keys of all of a user's sessions in one secret scope named
`<user>-ssh-tunnel-keys`. A workspace limits the number of secret scopes it holds, and one
scope per user keeps that number independent of how many clusters and connection names its
users connect to.

A session is a dedicated cluster or a serverless connection name. Its keys are four secrets
in the scope: `client-private-key-<session>`, `client-public-key-<session>`,
`server-private-key-<session>` and `server-public-key-<session>`, where `<session>` is
`cluster-<cluster ID>` or `conn-<name>`. The prefix keeps a connection name that looks like a
cluster ID apart from that cluster. A secret name allows only letters, digits, `.`, `_` and
`-`, and at most 128 characters. A session name with other characters has them replaced by
`_`, and one that is too long is cut. Either then ends in `.` and a hash of the original
name, so names that differ only in what was replaced or cut keep secrets of their own. A name
with a `.` in it is hashed too, so it can't take the secrets of a name that was cut. The
client and the server derive the names the same way.

The CLI creates the scope if it is missing. It reuses an existing scope only if the scope is
Databricks-backed and its ACL is exactly one entry, MANAGE for the current user, which is what
a scope the CLI creates looks like; otherwise `ssh connect` fails, for every session. This
keeps other principals from reading or replacing the keys while the scope is in use: the ACL
of an Azure Key Vault-backed scope would not, because whoever controls the vault can read and
replace the keys regardless of it. The checks do not show who created the scope or wrote the
keys in it, and the CLI uses the keys an accepted scope holds as before.

To recover, delete the scope with `databricks secrets delete-scope <scope>` and connect again.
This removes the keys of all sessions. A session whose server is still running cannot connect
until that server shuts down (`--shutdown-delay` after its last client disconnects): the
server keeps authorizing the client key it read when it started, and the CLI reuses the
server.

Earlier CLI versions kept the keys of each session in a scope of its own,
`<user>-<session>-ssh-tunnel-keys`, which the CLI never reads or deletes. In a workspace at
its scope limit the per-user scope can't be created, so connecting fails until a scope is
deleted; the error then names the user's old scopes. A connection that an IDE
re-establishes through its saved SSH configuration goes to the server it connected to before.
If an earlier CLI version started that server, the per-user scope has no keys for the session
and the connection fails; run `databricks ssh connect` again to start a new server.

A session a caller starts through the attach hook (`air ssh`) is a serverless connection name,
so its keys are the same four secrets in the same scope. It also records the ID of its run and
the CLI version its server runs, as `run-id-conn-<name>` and `cli-version-conn-<name>`. Its
cleanup and its failed launches delete only these six secrets of the session, never the scope.

### Filesystem access

On dedicated compute, the tunnel server registers its own process with the filesystem
daemons. SSH sessions that remain descendants of that server can keep accessing
`/Workspace` and `/Volumes` if the bootstrap notebook exits and the server survives.
This does not keep the compute or server alive, preserve detached processes that leave
the server's process tree, or restore them after a server restart.

The server checks its workspace-file registration and current credential every 60 seconds.
It updates the workspace-file registration when the credential changes or the registered
process is lost, and retries failed registrations. Unchanged workspace-file registrations
do not generate updates. Volume registration is refreshed on every tick so it recovers
after an independent UC-FUSE restart.
The bootstrap supplies a fixed credential; checking it again cannot renew an expired or
revoked credential. Registration entries may remain until compute shutdown. Matching
the process start time prevents a reused PID from inheriting an old registration.

Registration failures are warnings. On compute where the daemon APIs are unavailable,
the tunnel starts and file access continues to depend on the bootstrap notebook as before.

On serverless, the server skips registration entirely: non-root sessions are firewalled off
the daemon ports, so every attempt would fail. `/Workspace` and `/Volumes` access comes from
the bootstrap REPL's own registration, which covers the server and its descendants. The
container is torn down about 35-60 seconds after the REPL exits, so nothing outlives the
bootstrap run. The server logs one line at startup saying registration was skipped.

When the current-user lookup succeeds, registration also includes the workspace home
directory so workspace files can prepopulate its directory cache. This does not change the
session's working directory or filesystem permissions.
See [filesystem troubleshooting](./FAILURE_MODES.md#filesystem-access-after-the-bootstrap-notebook-exits).

## Development

```shell
./task build snapshot-release
./cli ssh connect --cluster=<id> --releases-dir=./dist --debug # or modify ssh config accordingly
```

To reproduce and test the known `ssh connect` failure modes (container missing `sshd`, or a
container that can't run the Python bootstrap), see [FAILURE_MODES.md](./FAILURE_MODES.md).

## Keeping detached processes alive

By default nothing outlives the session: when the last client disconnects, the server shuts
down after `--shutdown-delay` and the bootstrap notebook sweeps every process it parents,
including work that was deliberately detached with `tmux`, `setsid` or `nohup`.

`--keep-detached-processes` prevents idle shutdown while detached work is still running.
It works with dedicated clusters and serverless compute:

```sh
databricks ssh connect --cluster=<id> --keep-detached-processes
databricks ssh connect --name=my-session --keep-detached-processes
```

When `--shutdown-delay` elapses with no SSH clients, the server checks for detached processes.
If it finds any, it stays available for reconnection and checks again every 15 seconds.
Once no detached work remains, it shuts down. A reconnect cancels the pending check; after
the last client disconnects again, the full `--shutdown-delay` applies again. If the process
tree cannot be read, the server postpones shutdown and retries rather than risking the work.

- **It keeps compute running.** On dedicated clusters the active job also
  suppresses autotermination. An idle `tmux` session counts as detached work even after the
  command in its pane finishes; close the session when you no longer need it.
- **Reconnect to the same session.** Use the same cluster ID or serverless connection name.
  The existing server and notebook remain alive, so a reconnect can attach to the original
  `tmux` session rather than creating a replacement run.
- **The maximum lifetime still applies.** `--server-timeout` (24h by default) bounds the job
  from its start, regardless of connected clients or detached work. The flag does not
  survive a job cancellation, notebook restart, or compute termination. Multi-day work
  belongs in Jobs/DABs.
- **The notebook must remain alive too.** It anchors the detached processes' workspace
  filesystem access. If the SSH server exits for another reason, the bootstrap still
  preserves detached work and holds the run open, as before. This fallback preserves work,
  not SSH access: it does not restart the server inside that run.

`databricks ssh setup` takes the same flag and bakes it into the host's `ProxyCommand`, so
`ssh <name>` sessions ask for it too. That is the only place a configured host can set it: the
`ProxyCommand` is the invocation that submits the run, and the mode is fixed at submission.

A reconnect that omits the flag reuses a running server that was started with it, hold
included, so a session that never asked for it can end up holding the cluster open. Asking for
it against a server that was started without it starts a fresh server instead.

When the flag is *not* set and the server does find detached processes at teardown, it logs a
warning naming them, so work that is about to be swept is no longer lost silently.

## Design

High level:
```mermaid
---
config:
  theme: redux
  layout: dagre
---
flowchart TD
 n1(["Client"])
 subgraph s1["Control Plane"]
        n3["Jobs API"]
        n2["Driver Proxy API"]
        n11["Workspace API"]
        n13["Secrets API"]
  end
 subgraph s2["Compute - dedicated single user, or root"]
        n4["SSH Server"]
        n7["sshd, one process per connection"]
  end
    n1 -. "1 - store the client key pair" .-> n13
    n1 -. "2 - upload the CLI binary" .-> n11
    n1 -. "3 - start an ssh server job" .-> n3
    n3 -. "4 - start ssh server" .-> n4
    n4 -. "5 - read the client public key and store the host key" .-> n13
    n4 -. "6 - publish the ssh server port number" .-> n11
    n1 -. "7 - get the ssh server port number" .-> n11
    n1 <-. "8 - websocket connection" .-> n2
    n2 <-. "9 - websocket connection" .-> n4
    n4 <-. "10 - stdio" .-> n7
    style s2 stroke:#757575
    style s1 stroke:#757575
```

The client public key reaches the server through a secret scope rather than through the
bootstrap notebook, and the server host key is persisted in the same scope so its fingerprint
survives a restart - which is what makes `StrictHostKeyChecking accept-new` safe here.

Connection flow:
```mermaid
---
config:
  theme: base
---
sequenceDiagram
  autonumber
  participant P1 as databricks ssh connect
  participant P2 as ssh client
  participant P3 as databricks ssh connect --proxy
  participant P4 as workspace api
  participant P5 as secrets api
  participant P6 as databricks ssh server
  participant P7 as sshd
  Note over P1,P6: Try to get a port and a remote user name of an existing server.<br/>$v is the databricks CLI version. $s is the session id:<br/>the cluster id, or the --name value for serverless.
  activate P1
  P1 ->> P4: GET /Workspace/Users/$me/.databricks/ssh-tunnel/$v/$s/metadata.json
  P4 -->> P1: {port, cluster_id, usage_policy_id} or error
  P1 ->> P6: GET /driver-proxy-api/o/$workspaceId/$cluster/$port/metadata
  P6 -->> P1: the OS user the server runs as - root - or error
  Note over P1,P6: Start a new server if either step failed, or if the<br/>running one was started under a different usage policy.
  opt
    P1 ->> P5: create scope $me-ssh-tunnel-keys unless already there,<br/>generate and store the client key pair of $s unless already there
    P1 -->> P4: PUT ssh-tunnel/$v/$cliName/databricks, unless it's already there
    P1 ->> P4: PUT ssh-tunnel/$v/$s/ssh-server-bootstrap
    P1 ->> P6: jobs/runs/submit ssh-server-bootstrap $cluster
    activate P6
    P6 ->> P6: pick a free port, starting at 7772
    P6 ->> P4: PUT ssh-tunnel/$v/$s/metadata.json<br/>{port, cluster_id, usage_policy_id}
    P6 ->> P5: read the client public key of $s,<br/>generate and store the server host key of $s unless already there
    P6 ->> P6: write authorized_keys and a custom sshd config<br/>start self-kill-timeout<br/>listen for /ssh, /metadata and /logs
    loop until successful or timed out - 30 attempts, 2s apart
      P1 -> P6: Get port and remote user name of the server (sequence 1 - 4 above)
    end
  end
  Note over P1,P7: We know the port and the user, spawn "ssh"
  P1 ->> P2: ssh -l $user -i $key -o ServerAliveInterval=30<br/> -o ProxyCommand="databricks ssh connect --proxy<br/> --cluster=$cluster --metadata=$user,$port,$cluster"
  activate P2
  P2 ->> P3: exec ProxyCommand
  activate P3
  P3 ->> P6: wss:/driver-proxy-api/o/$workspaceId/$cluster/$port/ssh?id=$connId
  P6 ->> P6: stop self-kill-timeout
  P6 ->> P7: /usr/sbin/sshd -f config -i
  activate P7
  P2 -> P7: pubkey auth
  loop until the connection is closed<br/>by ssh client, sshd, or driver-proxy
    P2 -> P7: stdin and stdout
    P1 -> P2: stdin, stdout, and stderr
    deactivate P7
    deactivate P3
    deactivate P2
    deactivate P1
  end
  break when the last ws connection drops
    P6 ->> P6: start self-kill-timeout, then exit when it fires
    deactivate P6
  end
```

Note that `metadata.json` is published before the server starts accepting connections, and is
left behind when the server exits. Neither its presence nor its contents prove that a server is
running, which is why the client always re-checks `/metadata` through the driver proxy before
reusing a port.

### Session resume protocol

Resume protocol v2 lets an SSH session survive a dropped websocket without losing or duplicating
bytes. The protocol is symmetric: the client and server keep separate offsets and replay buffers
for their outgoing streams.

For compute SSH, the client requests `/capabilities` before opening the websocket. It enables resume only when the
server returns `{"resume_version":2}`. A missing route, another version, an invalid response, or a
probe that takes more than ten seconds leaves resume disabled. The SSH connection still proceeds.
For sandbox SSH, the server reports `resume_version` in its command-output readiness response.
The client enables resume only for version 2 and authenticates each replacement WebSocket through
sandbox port forwarding using current workspace credentials and the invocation token.
When resume is enabled, the initial websocket URL includes these query parameters:

| Parameter | Initial value | Meaning |
| --- | --- | --- |
| `id` | A new session UUID | Identifies the SSH session across websocket connections. |
| `resume_version` | `2` | Selects this protocol version. |
| `delivered` | `0` | Reports how many peer payload bytes this side has written to its local stream. |

Binary websocket frames carry SSH payload. Text frames contain `{"delivered":N}` and acknowledge
that the receiver wrote the first `N` bytes to sshd's stdin on the server or stdout on the client.
Each side appends outgoing payload to a one MiB replay buffer before writing it to the websocket.
Acknowledgments release buffer space. The receiver sends them after 64 KiB or 100 milliseconds.
When the buffer is full, the sender stops reading its source until an acknowledgment frees space.

After an unexpected disconnect, the client retries for 60 seconds. The server retains the session
for 90 seconds so it remains available throughout that retry period.

```mermaid
sequenceDiagram
  participant C as Client proxy
  participant S as Server proxy
  C->>S: GET /ssh?id=ID&resume_version=2&delivered=C&reattach=1
  S->>S: Close the old socket and stop delivery at offset S
  S-->>C: Websocket upgrade
  S->>C: Text frame {"delivered":S}
  par Replay server output after C
    S->>C: Binary frames [C, server sent offset)
  and Replay client input after S
    C->>S: Binary frames [S, client sent offset)
  end
  C->>S: Continue payload and acknowledgments
  S->>C: Continue payload and acknowledgments
```

The `delivered` value on the reattach URL tells the server where to replay its output. The first
text frame on the new websocket gives the client the corresponding offset for its input. Each side
replays the buffered range from the peer's offset before sending new payload. The server returns
HTTP 409 when the existing session did not negotiate resume and HTTP 410 when the session no longer
exists. Those responses stop retries; other connection failures retry within the 60-second budget.

A normal websocket close with reason `finished` ends the session instead of starting a reattach.
This explicit reason distinguishes a clean EOF from a dropped connection. Scheduled authentication
handovers reuse the same session ID without `reattach=1`; if a handover itself drops, protocol v2
uses the same reattach exchange to recover it.
