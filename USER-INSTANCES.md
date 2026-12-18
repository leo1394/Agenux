# Linux user instances

Use one Agenux binary for local instances. A user unit runs the selected agent under the invoking account. Only the owner can reach its Unix socket. The controller checks the kernel peer identity, the principal mapping, access group membership and MFA. Codex sessions share the instance working directory. The [seven terminal-only adapters](AGENT-ADAPTERS.md#managed-cli-releases) use separate working directories under `sessions/ID` and one instance home. Private Linux executables remain owner-managed. Automatic updates apply to production instances. This scope is intended for one trusted developer. It does not provide separate OS identities for sessions.

System instances keep the existing root-managed launcher, discovery and Janus A2X registration. The private registry cannot replace a registered system endpoint or the default instance. It does not add public or SSH subsystem endpoints.

## Usage

Run these commands as the owning account, without sudo. Use `agenux instances --user` to find the name of your private instance. The examples use `codex-main`.

```sh
agenux instances --user
agenux --instance codex-main service status
agenux --instance codex-main agent --version
```

`agenux --version` prints the Agenux version. Adding `agent` forwards `--version` to the selected instance's native CLI, here Codex. Use the optional `--` separator when Agenux handles a flag itself.

| Command | Output |
| --- | --- |
| `agenux --instance codex-main agent --help` | Agenux help for the `agent` command |
| `agenux --instance codex-main agent -- --help` | Codex help |

### Start the service and open a session

After [provisioning](#provisioning), enable the service and enroll MFA in a private terminal.

```sh
agenux --instance codex-main service start
agenux --instance codex-main mfa enroll
agenux --instance codex-main session new
```

To reconnect, run `session list` in another terminal. Replace `SESSION_ID` with the ID it returns. Use `--control` to request input control.

```sh
agenux --instance codex-main session list
agenux --instance codex-main session attach SESSION_ID --control
```

To end the session, run `agenux --instance codex-main session stop SESSION_ID`.

For provider setup, run `agenux --instance codex-main agent` in a private terminal. Keep credentials out of the registry, unit and command arguments.

## Provisioning

Install the Agenux executable at `~/.local/bin/agenux` and the [unit template](assets/systemd/agenux-instance@.service) in `~/.config/systemd/user/`. Run `systemctl --user daemon-reload`. Each `~/.config/agenux/instances/NAME.json` must be an owner-only file (0600) inside a private registry directory (0700). It specifies an adapter, an absolute private directory and an executable path relative to that directory.

```json
{"type":"codex","root":"/absolute/private/instance","executable":"runtime/codex"}
```

Optional top-level fields `A2XSlotMode` and `A2XMaxSlots` set the local service policy. The default `exclusive` mode reserves capacity per connection (up to 128). Use `multiplexed` to allocate capacity per live terminal (up to 32). Detached terminals keep their slot until exit. This setting is independent of HTTPS and the client session ownership flag.

Each instance needs a unique root (0700), an instance-id file (0600) containing a fresh UUID, private state, home, user, sessions and work directories (0700), and an executable (0700). Provision state/principals.json (0600) for only the owner's uid, username and unique principal UUID, using the standard Agenux principals array. Do not copy another instance's credentials or identity. Keep the executable and its parent paths free of symlinks.

Run `service start` to enable the template unit. A fresh instance waits for `mfa enroll` before opening a socket. A successful enrollment starts an enabled unit. Use `service stop --forever` to disable startup and `service logs` for diagnostics. Provider state belongs to the instance. Codex uses a separate CODEX_HOME for each managed session and links owner-only provider configuration files from the instance home directory on launch.

## Adding an adapter

Read the [agent adapter contract](AGENT-ADAPTERS.md) before extending the registry. The steps below cover private user instances only. System support requires broker isolation, verified native session IDs, runtime management and Janus A2X acceptance. A live PTY reconnect only establishes that the original process survived.

Register one launch planner in [internal/adapter/user.go](internal/adapter/user.go). It receives a validated deployment profile and an optional session ID. An empty ID selects native configuration mode. A session plan must define its working directory, an explicit environment, native startup arguments and history scope. New types share the same CLI, service template and MFA logic. Production broker support requires independent review and registration.
