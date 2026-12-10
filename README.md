# Agenux

[English](README.md) · [简体中文](README.zh-CN.md)

Agenux implements the [Agent-to-Execution (A2X) protocol](https://github.com/leo1394/A2X) in Go. Connect over SSH to the machine running your agent, then use Janus or the local CLI to open sessions, resume work and manage tasks.

- **Secure connections and instance discovery.** Sign in over SSH and complete MFA when the instance requires it. The client selects the sole accessible instance automatically or lets the caller choose among several. An explicit selection disables fallback, and reconnecting verifies the original binding.
- **Per-user isolation.** Agenux identifies users from trusted connections and scopes API access to their projects, sessions, terminals and tasks. OS accounts or model credentials can still be shared.
- **Cross-device viewing, control and recovery.** Several devices can watch one managed terminal, and an authorized device can request input control. After a disconnect, reattach to the running process. After the process exits, continue from saved session history.
- **Model choice and adapter capabilities.** Choose a provider and model in runtimes such as Pi. Clients enable native terminals, structured messages, local tools and delegated tasks independently according to the capabilities each adapter advertises.
- **Workstation tools for remote agents.** Share selected tools through Janus for the current connection. When a remote agent calls back, the client checks the tool name and session on each call.
- **Delegation and durable tasks.** Delegate work with expiring, revocable grants. An accepted durable task can continue after the client disconnects. Callers can retry with an idempotency key and inspect status, events, artifacts and usage within the grant’s scope.

[Install](#install) · [Quick start](#quickstart) · [Commands](#commands)

<a id="install"></a>

## Install the CLI

**macOS — Homebrew**

Install from the Agenux tap:

```sh
brew tap leo1394/agenux https://github.com/leo1394/agenux.git
brew install leo1394/agenux/agenux
```

**Ubuntu / Linux — standalone installer**

Download and run the installer. It selects the stable release for your architecture and verifies its SHA-256 checksum.

```sh
curl -fsSL https://raw.githubusercontent.com/leo1394/agenux/HEAD/install.sh -o install.sh
bash install.sh --prefix "$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
agenux --help
```

Supports amd64 and arm64. Use `--version X.Y.Z` to select a release.

**Windows support.** Agenux currently has no native Windows build. If you already use WSL 2, you can follow the Linux instructions inside your distribution. This setup has not been tested on WSL 2.

### Fallback: download and build from source

Install Go 1.23 or later and make (available through Xcode Command Line Tools on macOS). Download the source, open the directory containing the Makefile and run the following commands. Managed Linux system services also require systemd and OpenSSH.

```sh
make install PREFIX="$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
agenux --help
```

This installs the programs in `~/.local/bin`. The last command should print usage and the command list. Add the PATH setting to your shell profile to use the CLI in new terminals.

<a id="quickstart"></a>

## Quick start

**Run Pi locally.** Install Bun, then run the commands below as the user who will use Pi. In the Pi interface, use `/login` to sign in to your provider and `/model` to select a model.

```sh
agenux runtime install
agenux agent
```

By default, Agenux installs only the latest release of `pi-agent`. To customize the installation, edit [requirements.txt](requirements.txt) using its comments as a guide and run `agenux runtime install -r requirements.txt`.

**Connect to a deployed instance.** On the service host, run the following as an authorized user. Replace NAME with an accessible instance and ID with a session ID from the list. Add `--control` to request input control.

```sh
agenux instances --json --accessible
agenux --instance NAME session new
agenux --instance NAME session list
agenux --instance NAME session attach ID
```

Use `agenux session new --exclusive` or `janus connect DEVICE --exclusive` to create a session for a single controlling connection. Other authorized connections can watch the running terminal and read history. Only the creator can send input, take control, or stop the session. If the creator disconnects, a running terminal stays protected until its process exits. A Super Agent can check `terminalMultiplex.exclusiveSession` in `initialize` and request `{"exclusive":true}` in `session.open` on the same A2X connection.

## Architecture

Agenux implements the [Agent-to-Execution (A2X) protocol](https://github.com/leo1394/A2X) on the agent host.

[Janus Confidential CLI](https://github.com/leo1394/homebrew-janus) manages SSH connections and remote AI agents. It uses A2X over SSH to open or resume sessions on an Agenux host.

### End-to-end design

A2X carries newline-delimited JSON-RPC 2.0 over authenticated SSH. The client calls `initialize`, completes MFA if required, then confirms the instance identity with `agent.info`. The `principal-v1` declaration signals per-user API isolation. Clients use `capabilities` and `methods` to determine which operations are available.

The Janus local connection service receives requests from the CLI and the Super Agent, identifies the user or delegation for each request.

![Agenux and Janus Confidential CLI architecture](assets/architecture-en.png)

<!--
```mermaid
flowchart TD
    CLI["Janus Confidential CLI"] --&gt; Local["Janus Confidential local connection service"]
    Super["Super Agent"] --&gt; Local
    Local --&gt; Bind["Identify user identity or delegation"]
    Local --&gt; Conn["Hold SSH master connection and MFA-authenticated A2X session"]
    Bind --&gt; Agenux["Agenux (A2X) service"]
    Conn --&gt; Agenux
    Agenux --&gt; Auth["Authentication (MFA) and authorization"]
    Agenux --&gt; Task["A2A task service"]
    Agenux --&gt; Terminal["Native terminal service"]
    Task --&gt; Pi["Pi"]
    Task --&gt; OpenCode["OpenCode"]
    Task --&gt; Codex["Codex CLI"]
    Task --&gt; Claude["Claude Code"]
    Task -.-> Adapter["Future adapters"]
```
-->

## Commands

Except for `instances`, use `agenux [--instance NAME] COMMAND`.

Omit `--instance` to select the `default` instance.

| Command | Purpose |
| --- | --- |
| `agenux instances [--json]` | List registered instances, including stopped ones |
| `agenux runtime install [-r FILE]` | Install agent dependencies and register skills from the manifest (latest Pi by default) |
| `agenux runtime status` | Show the active, previous and in-use managed Pi or OpenCode revisions |
| `agenux runtime upgrade [--check] [--version X.Y.Z] [-r FILE]` | Stage and verify a stable Pi or OpenCode release for the selected instance. `--check` leaves the active version unchanged |
| `agenux runtime rollback` | Use the previous runtime revision for future starts |
| `agenux agent [-- ARGS...]` | Open the instance’s native agent to configure a provider or sign in |
| `agenux service start [--type subsystem\|stdio] [--agent TYPE] [--mfa]` | Start a registered service and enable it at boot. Registration or updates via flags require the legacy runtime |
| `agenux service stop` | Stop temporarily and preserve the boot setting |
| `agenux service stop --forever` | Stop and disable startup at boot |
| `agenux service restart` | Restart with saved settings and retain the MFA configuration and key |
| `agenux service status` | Show service state, agent type, transport, boot and MFA settings |
| `agenux service logs [--follow]` | Read logs or follow new entries with `--follow` |
| `agenux service uninstall` | Legacy runtime only. Remove the service and its SSH registration, preserving data |
| `agenux mfa enroll` | Enroll and verify MFA, preserving any existing key |
| `agenux mfa status` | Show MFA enrollment and enablement without revealing the key |
| `agenux mfa rotate` | Replace the MFA key after confirmation and verification |
| `agenux version` / `agenux --version` | Show the CLI version, release date and repository URL |
| `agenux upgrade` | Upgrade the CLI using its owning Homebrew formula or standalone Linux installer |
| `agenux help` | Show CLI help |

Managed runtime commands use the production deployment and require administrator access. For example, run `sudo agenux --instance NAME runtime upgrade --version 1.9.0`. The command selects the instance’s agent automatically. OpenCode supports an exact version or the latest stable release. The optional requirements file applies to Pi. A running terminal keeps its runtime version when you reconnect. New processes use the selected version, and retries of an already dispatched task retain its original version. The broker keeps previous releases for rollback. Major runtime version changes require an offline migration. Deploy the updated Agenux service and execution broker before using this feature.

### Install and start

With Agenux and Bun installed, run the following as the service account to install the Pi runtime and open Pi:

```sh
agenux runtime install
agenux agent
```

In Pi, use `/login` and `/model` to configure the provider. Then register and start
the system service on macOS or Ubuntu:

```sh
sudo agenux service start --type subsystem
sudo agenux service status
```

This preserves existing instance data and user bindings. Add `--mfa` to enable MFA. First
installation defaults to Pi. OpenSSH must already be installed and enabled.
Ubuntu also needs `systemd` and `acl`. See service commands (internal documentation)
for lifecycle, MFA, named instances and deployment options.

`runtime install -r requirements.txt` installs the requested Agent dependencies and
registers `skill ./skills/NAME` entries. It does not register or start a service.
Pi is always launched with Bun.

### Cross-machine acceptance

On the server put a unique release identifier in ~/.agenux/release.log.
On the workstation use tests/local-ticket.mjs as a stdio MCP server and
explicitly share only read_ticket. Ask the remote agent to read both tools
and return the exact ticket and release identifiers. The ticket is generated
on the workstation. Do not include either identifier in the prompt.

A2X v1 uses newline-delimited JSON-RPC over the SSH channel. A client sends
initialize with version 1 and an explicit tools array, then session.open or
session.resume, then task.send with sessionId and text. Output arrives via
task.delta and the final result. clientTool.call goes back to that client.
Disconnecting stops an in-flight Pi turn. Completed Pi history persists on
disk and can be resumed. Resumption does not replay partial output.

The tested Bun version is 1.4.3 (Darwin arm64). Use a deployment-local Bun
when the runner has an older system installation. `service start --bun PATH`
saves the selected Bun executable for subsequent managed starts.
A2X carries A2A v0.3 text messages over the authenticated SSH connection.
After initialize and any required auth.verify, agent.info returns execution
OS and capabilities; agent.status reports active RPC turns and open terminals.
message/send accepts text parts and an optional contextId. Its reply reports
main-model usage when supplied by Pi. These are synchronous message turns.
The legacy HTTP listener and bearer token are no longer used.
An already running old service retains its listener until migrated.

tests/provider-fixture.mjs is an isolated loopback model fixture for transport
regression tests. Its responses are deterministic and exercise real Pi tool
dispatch. It does not verify production provider authorization or reasoning.
### Native interactive terminal and optional MFA

Interactive Janus connections attach to a server-side PTY running the installed
Pi interactive CLI. Pi renders the editor, completion menus, Markdown colors
and shortcuts. Janus forwards terminal bytes and window-size changes. Fonts,
color settings, Pi version and extensions affect the visible result.
Shared tools continue to call the attached client over A2X.

For a password plus a second factor, configure the SSH account for password
authentication. After SSH, Agenux independently enforces MFA on each new A2X
connection, including connections using an existing SSH master. Run
`sudo agenux mfa enroll` in a private terminal. Bind the setup
key and enter a code to verify it, then run `sudo agenux service start --mfa`.
Changing MFA through start restarts a running service and saves the setting. Restarting never generates a new key.

`mfa enroll` preserves an existing key. Only `mfa rotate` explicitly replaces it,
after confirmation and verification of the replacement authenticator. The state
directory remains service-owned with mode `0700`; the key uses mode `0400`.
Starting without `--mfa` disables MFA and retains the key. App-level MFA guards Agenux; SSH shell access
remains controlled by OpenSSH.

### Delegated background tasks

The M1 deployment and acceptance record (internal documentation) covers the
persistent Janus connection, scoped grants, fixed build/test profiles, Pi
reports, reconnecting to a running task, and revocation.

### Standard A2A and additional runtimes

See M2/M3 deployment and acceptance (internal documentation) for the local JSON-RPC/SSE endpoint, grant scope, optional signed webhooks, Docker volume and Codex report adapter. Managed PTYs continue after client detachment until explicit stop or process exit. Multiple clients can view a session; only its current controller can send input. A server restart does not promise continuation of an interrupted interactive turn.

For a delegated Pi report, send inline A2A Parts with `mediaType` and base64
`raw`. PNG parts go to the model as images. Text PDFs require Poppler's
`pdftotext` on the service PATH at startup; the Agent Card advertises PDF
when the tool is available. Extraction covers the first 16 pages and up to
64 KiB of text per document. Image-only PDFs require OCR upstream. The
combined encoded binary parts per message must fit within 349,528 bytes,
each decoded attachment within 256 KiB, and each PNG within 16 megapixels.
Use a vision-capable Pi provider for images.

### Go launcher and ACP harnesses

The project name is **Agenux-cli**. The executable, OpenSSH subsystem and
existing launchers remain **agenux**. 
The Go executable resolves the installed service under ../libexec/agenux.
Pi remains the default and runs under Bun. The existing AGENUX_HOME holds
the same instance, grants, sessions and job database.

OpenCode and claude-agent-acp must already be installed for the corresponding
local preset. Local mode runs with the deployment account's privileges.
Provider setup belongs to that account. For example:

    type: opencode
    executable: opencode
    args: [acp]
    sandbox: local

A Docker manifest instead selects sandbox: docker, an image pinned by
repository@sha256 digest, its executable, optional secret environment names
and network: none (default) or bridge. Run this on a Linux host with a local
Docker daemon and an accessible task work directory. Docker mounts only that
task directory, runs without capabilities, and uses a read-only root and
ephemeral /tmp. The worker never receives the owner's SSH or Janus sockets.
An ACP session receives no client filesystem/MCP/terminal capabilities;
unattended permission requests are declined. The harness's own local-mode
tools remain subject to the deployment account and harness policy.

Janus registers platform `a2x` and type `pi`, `codex`, `opencode`,
`claude-code` or the deployed ACP type. Use one AGENUX_HOME per harness.
Connect with `janus spawn agent USER@HOST -p PORT` after configuring the
SSH subsystem. Background jobs use the corresponding TYPE-report profile.
ACP adds delegated background tasks; the native PTY is available on Pi.
Task.metadata["a2x.failure"] carries the safe machine-readable failure
classification. A pending provider login requires action on the execution host.

### Project and chat archive

Projects and chats support reversible archive. Archived items are hidden from
normal lists; history and files remain intact. Projects can be deleted after
their sessions are deleted. See workspace lifecycle (internal documentation)
for the authenticated A2X methods and retention semantics.

`service start --subsystem` and `service start --stdio` are equivalent to
`service start --type subsystem` and `service start --type stdio`. These options
are mutually exclusive.

To enable MFA on startup and keep it enabled for subsequent starts/restarts:

```sh
sudo agenux mfa enroll
sudo agenux service start --subsystem --mfa
sudo agenux service restart
```

`start --mfa` enables and saves MFA enforcement; `start` without the flag
disables it. `restart` retains the saved MFA setting. Neither changes the key.
Every start enables startup on boot. Use `stop --forever` to stop and disable
boot startup; plain `stop` is temporary.

### Local and remote managed sessions

Use `agenux --instance NAME session new` locally, then attach from Janus CLI or
Facet to view the same session and explicitly take control. Run the local client
as the authorized user, without sudo; it uses the public authenticated ingress
and the same instance MFA. `agenux agent` remains the provider configuration
entry and does not create a managed session.

The internal implementation and acceptance checklist covers M1–M3 scope, supported imports, external-service attachment and remaining
real-machine checks. The new client/service changes are local development builds.

</details>

## License

[Apache License 2.0](LICENSE)
