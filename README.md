# Agenux

[English](README.md) · [简体中文](README.zh-CN.md)

Agenux implements the [Agent-to-Execution (A2X) protocol](https://github.com/leo1394/A2X) in Go. Connect over SSH to the machine running your agent, then use Janus or the local CLI to open sessions, resume work and manage tasks. Apps can use HTTPS and OAuth for isolated conversations with text and multimedia, and share selected business functions with a remote agent through the Agenux Host SDK.

- **Secure connections and instance discovery.** Sign in over SSH and complete MFA when the instance requires it. The client selects the sole accessible instance automatically or lets the caller choose among several. An explicit selection disables fallback, and reconnecting verifies the original binding.
- **Per-user isolation.** Agenux identifies users from trusted connections and scopes API access to their projects, sessions, terminals and tasks. OS accounts or model credentials can still be shared.
- **Cross-device viewing, control and recovery.** Several devices can watch one managed terminal, and an authorized device can request input control. After a disconnect, reattach to the running process. Adapters with history support can resume after process exit.
- **Model choice and adapter capabilities.** Choose a provider and model in runtimes such as Pi. Clients enable native terminals, structured messages, local tools and delegated tasks independently according to the capabilities each adapter advertises.
- **Shared MCP tools.** Janus shares selected tools for one A2X connection. An app can start with a single button such as “Explain upload failure” and share one read-only tool for that HTTPS message. The host approves each call and returns the result.
- **Delegation and durable tasks.** Delegate work with expiring, revocable grants. An accepted durable task can continue after the client disconnects. Callers can retry with an idempotency key and inspect status, events, artifacts and usage within the grant’s scope.

[First deployment](#first-deploy) · [Install the CLI](#install) · [Quick start](#quickstart) · [Architecture](#architecture) · [Commands](#commands)

<a id="first-deploy"></a>

## First deployment on Ubuntu with Codex

On a fresh Ubuntu host running systemd, use a private terminal as a regular member of the `sudo` group. The system installer includes the CLI. For an existing deployment, run `agenux upgrade`.

### 1. Install Agenux and create an A2X instance

A2X requires OpenSSH to be enabled. Enroll MFA when prompted during instance creation. Sign in to Codex, exit the agent, then run the health check.

**For HTTPS alone**, omit `openssh-server acl`, replace the creation command below with `sudo agenux instance create codex-main --agent codex --https-only`, skip MFA and the `agent` login, and continue to step 2.

```sh
sudo apt-get update
sudo apt-get install -y ca-certificates curl python3 iproute2 util-linux passwd openssh-server acl
curl -fsSL https://raw.githubusercontent.com/leo1394/agenux/HEAD/install.sh -o install.sh
sudo bash install.sh --system
sudo agenux instance create codex-main --agent codex
sudo agenux --instance codex-main agent
sudo agenux doctor
```

Once you see `agenux-codex-main.service OK` and `agenux-discovery.service OK`, connect from Janus using the same login and select `codex-main`. **For A2X alone, stop here.**

### 2. Optional HTTPS access with a one-time code

One-time binding requires Agenux v1.0.5 or later and a compatible Console. Check with `agenux consumer bind --help`. For v1.0.4, see [manual gateway setup](SYSTEM-DEPLOYMENT.md#3-启用-https).

This example assumes Console has enabled its private `/nodes/v1/` endpoints. Save a dedicated Codex credential file as `$HOME/consumer-auth.json`. The pool uses the `codex-main` runtime with one replica and two slots by default. Include `coding` or `tools` in the app’s `AgentTags`.

```sh
sudo apt-get install -y bubblewrap
sudo install -o root -g root -m 600 "$HOME/consumer-auth.json" /etc/agenux/auth.json
```

In Console, open **Agent 管理 → Agent Consumer节点 → 生成接入码**. Enter a unique device name, select the target audience and confirm with the administrator’s authenticator code. Replace the example URL with Console’s `ConsumerURL`, a trusted private HTTPS origin with an optional port and no path. Enter the one-time code at the hidden prompt within five minutes.

```sh
sudo agenux consumer bind --console https://console.example.org --config /etc/agenux/resource.json
sudo agenux https enable --instance codex-main
sudo agenux doctor
```

`bind` writes `/etc/agenux/gateway.json`. The `https enable` command copies the binding, creates an isolated account and service configuration, starts the service and enables it at boot. Once you see `agenux-consumer@codex-main.service OK`, confirm the node is online in Console.

<details>
<summary>Check the node from the CLI and verify application access</summary>

Allow about ten seconds for the first ready report, then query the deployed configuration as the service owner.

```sh
owner=$(systemctl show -p User --value agenux-consumer@codex-main.service)
sudo -H -u "$owner" /usr/local/bin/agenux consumer status --json --config /var/lib/agenux-host/https.codex-main/resource.json
```

Check that `node.audience` matches the selected resource and that the node shows `online=true`, `ready=1` and `slots=2`. Configure the app’s AI Service URL separately. Route `/oauth/*` to Console and `/v1/*` to `127.0.0.1:19462` via the TLS reverse proxy, then sign in and send a message from the app.

</details>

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

Install Go 1.26 or later and make (available through Xcode Command Line Tools on macOS). Download the source, open the directory containing the Makefile and run the following commands. Managed Linux system services also require systemd and OpenSSH.

```sh
make install PREFIX="$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
agenux --help
```

This installs the programs in `~/.local/bin`. The last command should print usage and the command list. Add the PATH setting to your shell profile to use the CLI in new terminals.

<a id="quickstart"></a>

## Quick start

Run `agenux doctor` to check a standalone installation. It reports local Pi dependencies and the default Consumer configuration file without launching tools or connecting to a model. Missing optional components are normal on a new host. If permissions prevent a file check, its presence field is `null` and the report includes a hint. Other checks still run. On a managed Linux installation, `agenux doctor` verifies the registered services instead.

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
agenux --instance NAME session history ID | less
agenux --instance NAME session rename ID "Release review"
agenux --instance NAME session attach ID
```

With a compatible Janus client, `janus connect` opens an isolated Agent viewport. Scroll up or use Page Up to browse earlier output and available conversation history. End returns to live output. See [viewport v1](docs/terminal-viewport-v1.md) for limits and compatibility.

Use `agenux session new --exclusive` or `janus connect DEVICE --exclusive` to create a session for a single controlling connection. Other authorized connections can watch the running terminal and read history. Only the creator can send input, take control, or stop the session. If the creator disconnects, a running terminal stays protected until its process exits. A Super Agent can check `terminalMultiplex.exclusiveSession` in `initialize` and request `{"exclusive":true}` in `session.open` on the same A2X connection.

## Architecture

Agenux implements the [Agent-to-Execution (A2X) protocol](https://github.com/leo1394/A2X) on the agent host. Use **OpenSSH + A2X** for native terminals and delegated tasks. Use **HTTPS + OAuth** for in-app chat and tool calls without giving users a server account.

![Agenux architecture showing Janus over OpenSSH/A2X and apps reaching Console and the Consumer Router through HTTPS.](assets/architecture-en.svg)

[Compare slot allocation and tool waits before and after the upgrade](assets/architecture-comparison-en.svg)

**Slot allocation.** Administrators configure each channel independently. The `--exclusive` flag on `agenux session new` controls terminal input only.

| Channel | Setting | Default behavior |
| --- | --- | --- |
| OpenSSH / A2X | `Core.A2XSlotMode` | `exclusive` reserves a slot per connection until disconnect |
| HTTPS via Router | `Limits.HTTPSSlotMode` | `multiplexed` schedules execution steps fairly across tenants, apps and users |

**Session isolation.** A slot represents execution capacity. Each step loads history by owner and session ID. Sessions that reuse a slot keep separate contexts.

**Session storage and monitoring.** For HTTPS application sessions, SQLite WAL stores messages, queue state, checkpoints and tool receipts. SSE resumes event delivery by cursor. Metrics track queue, execution and tool wait times. Storage queries are scoped by owner and session ID. Core rechecks access and message bindings at execution and recovery.

**Tool waits and recovery.** A resumable step closes its sandbox and releases capacity while waiting for MCP. Agenux encrypts its checkpoint with a per-turn key held in memory and binds it to the session, message, grant and execution step. Tool results must match the original message, call ID and ticket. Once the receipt is committed, the task requeues. Agenux checks authorization, runtime version and checkpoint integrity before resuming with the original history and result in a fresh sandbox. A restart discards the key and prevents automatic recovery. Codex currently supports this feature.

**Unified authorization** checks the verified subject, instance, resource owner, operation and expiry. Personal SSH sessions can run as the login account. Delegated tasks require a valid grant and use its fixed execution profile. OAuth users can access only their authorized sessions and attachments. Console limits built-in scopes and allowed extension tools per application. The host must also approve each call.

**Shared Agent Runtime** selects the executable by instance name. Administrators set `Runtime.Instance` on each Consumer. Set it to `codex-main` to use the same Codex CLI installation as Janus CLI. After an upgrade or rollback, new terminals and the next application turn use the selected version. Running processes and pinned delegated work keep their current version. Each access path has separate credentials, permissions and history. See [runtime configuration](AGENT-ADAPTERS.md#shared-agent-runtime).

**Persistent storage** keeps session records, task context, execution events, artifacts and private attachments. Personal sessions are isolated by user, delegated task context by grant, and application sessions by tenant, application and user identity. Private attachments are accessible only within their owning session. `tasks.submit` records the input and dispatch details of each task. To continue an A2A conversation, reuse the `contextId` under the same `grantId`. Agenux includes history from up to eight recent tasks within the input limit. Native conversation recovery after process exit depends on the CLI.

### Agenux Core responsibilities

| Module | Responsibilities |
| --- | --- |
| **Transport** | **OpenSSH / A2X** handles instance discovery, connections and reconnection. **HTTPS / OAuth / DPoP** accepts access tokens and device key proofs for messages, attachments and SSE event streams |
| **Identity and lifecycle** | Maps identities, verifies MFA when required and enforces authorization. Manages instance bindings, session lifecycles, exclusive terminal control, delegated tasks, message deduplication and quotas |
| **Slot policy selection** | Configures exclusive or multiplexed capacity separately for A2X and HTTPS. Resumable steps requeue after a tool receipt in multiplexed mode |
| **Session isolation** | Scopes history by identity and session, and matches tool results to messages and calls |
| **Multimedia Processing** | Checks formats and configured input capabilities. Extracts PDF text, runs OCR or transcribes audio when enabled. Session authorization and storage stay separate |
| **Shared MCP** | Checks tool catalogs and permissions, routes calls by connection or message, matches results and handles cancellation. The host or an approved extension service runs the tool |
| **Adapter Registry** | Registers trusted adapters, declares their capabilities, selects an adapter for the instance and request, and rejects unsupported operations |
| **Agent Adapter Interface** | Defines how Core requests native launch, configuration, protocol translation and session recovery where supported. Each adapter handles the details of its CLI |
| **Shared Runtime** | Installs runtimes, detects versions, pins delegated work, checks upgrade compatibility, activates upgrades and supports rollback |
| **Execution Broker** | Selects personal, delegated or application execution environments and isolates OS accounts, processes, working directories, credentials and permissions |

### System instances and managed Agent CLIs

[Janus Confidential CLI](https://github.com/leo1394/homebrew-janus) and Super Agent use the Janus local connection service. It maintains the SSH master connection and identifies the user or delegation behind each request. A2X carries newline-delimited JSON-RPC 2.0 over authenticated SSH. The client calls `initialize`, completes MFA if required, then confirms the instance identity with `agent.info`.

The instance manager selects a registered instance by name, manages service configuration and lifecycle, and checks the binding on reconnect. The session manager verifies ownership and tracks native session IDs, terminal control and application chat histories separately.

The **Managed Agent CLIs** section shows the CLIs currently supported. Core calls each instance’s adapter through a common interface. Developers can add support for a new CLI by implementing and registering an adapter.

Personal SSH sessions and [native delegated sessions](AGENT-ADAPTERS.md#native-delegation) use **the same system agents and adapter capabilities**. Delegation requires a new grant, a dedicated execution account and a separate workspace. [Durable native tasks](AGENT-ADAPTERS.md#durable-native-tasks) stay linked to the grant and session. Pi and OpenCode can finish structured turns after disconnect. For terminal work, the exclusive controller reports the result. Fixed background jobs keep their existing contracts.

**HTTPS applications can use the same Agent CLIs as personal SSH and native delegation.** Administrators select an instance with `Runtime.Instance`. Applications send messages and approved attachments in isolated sessions without access to personal terminals or workspaces. The CLIs below require [non-interactive profiles and a credential proxy](AGENT-ADAPTERS.md#non-interactive-application-workers). Verify each deployed vendor version. Native sessions support exclusive input and reattachment while the process runs. After process exit, they start a new vendor conversation.

| Agent | `--agent TYPE` | Native command |
| --- | --- | --- |
| Claude Code | `claude-code` | `claude` |
| DeepSeek Harness | `deepseek-harness` | `dsh tui` |
| Antigravity | `antigravity` | `agy` |
| Grok Build | `grok-build` | `grok` |
| Kimi Code | `kimi-code` | `kimi` |
| CodeBuddy | `codebuddy` | `codebuddy` |
| ZCode | `zcode` | `zcode` |

The `principal-v1` declaration signals per-user API isolation. Clients check `capabilities` and `methods` independently for native terminals, local tools and delegated tasks. System Codex sessions resume by their bound native thread ID. [Private Linux user instances](USER-INSTANCES.md) have a separate registration. To add an agent, follow the [adapter contract and acceptance checklist](AGENT-ADAPTERS.md).

### Managed plugins

Use `agenux plugins` for registered system instances. `agenux skill` remains a skill-only alias. Existing managed skills require no migration. Select an instance with `-i NAME` (default `default`) or use `--all`. Batch installation skips incompatible agents. Replace sample names, endpoints and IDs with trusted values.

```sh
agenux plugins search "grill me"
sudo agenux plugins list --all --tree
sudo agenux plugins list --all --type mcp --json
sudo agenux plugins install -i default mattpocock/skills --skill grill-me
sudo agenux plugins install --all https://github.com/OWNER/REPO/tree/REF/PATH
sudo agenux plugins install -i opencode-main --type mcp --name docs https://example.org/mcp
sudo agenux plugins install -i codex-main --type app connector_example
sudo agenux plugins install -i default ./my-plugin
sudo agenux plugins info -i default grill-me
sudo agenux plugins disable -i default grill-me
sudo agenux plugins enable -i default grill-me
sudo agenux plugins update -i default grill-me
sudo agenux plugins remove -i default grill-me
```

| Type | Management |
| --- | --- |
| Skill | Pi, OpenCode and Codex CLI. Install a GitHub skill or a local folder containing `SKILL.md` with YAML name and description. |
| MCP | OpenCode and Codex CLI support managed HTTPS endpoints. Existing stdio entries appear as native MCP servers. |
| App | Codex CLI app ID in `apps`. Enabling an app sets local policy. Account access and authorization are separate. |
| Plugin | All three agents support skill bundles with a root `plugin.json` containing `{"name":"tools","skills":"./skills/"}` and `skills/<name>/SKILL.md`. Pi and OpenCode also accept `--type plugin --name tools package@1.2.3` to register a pinned npm package. |

Use `search QUERY --marketplace OWNER/REPO` to find marketplace bundles. Install the returned GitHub URL including `#NAME` to import the declared skills only. `update` refreshes GitHub content. Reinstall local directories or pinned packages to update them. Review all scripts before installing. New sessions load the updated configuration. Status reflects configuration, not runtime connectivity.

Only entries marked `managed` can be changed. Use `--type` for ambiguous names. OpenCode JSONC is read-only. A shared SSH login home requires an isolated OpenCode XDG configuration. Changes apply to the invoking administrator's execution profile or the sole runtime-only profile. All commands accept `--json`. Authenticated A2X clients can use `plugins.list`, `plugins.info`, and the skill operations `plugins.search/install/update/enable/disable/remove`. Native configuration changes require the local CLI. Existing `skill.search` and `skill.install` remain available.

### Application access and OAuth

Apps use one HTTPS service URL and create sessions with `{}`. The gateway routes requests by path. The server selects the agent.

| Path | Handler |
| --- | --- |
| `/oauth/*` | Console handles sign-in, anonymous access, token issuance, refresh and revocation |
| `/v1/capabilities` | The Router returns capabilities shared by all eligible services |
| `/v1/sessions` | The Router assigns new sessions and combines session lists for the caller |
| `/v1/sessions/{sid}/…` | The Router sends messages, attachments, tool calls and SSE requests to the original Consumer |

**Optional page context.** When `GET /v1/capabilities` returns `"app_context": true`, an app can include a snapshot such as `"app_context": {"pane":"logs","focusedService":"api"}` in a message. The model sees this data only for the current turn. It grants no permissions. Check live state before executing tools. Reuse the original snapshot when retrying with the same idempotency key. Changing or removing it returns HTTP 409.

**Setup and scaling**

For a central Console, install `agenux-console` separately on the management host. Run `agenux console init` and `agenux console start` there. Both accept `--config FILE` and default to `~/.config/agenux-console/issuer.json`.

**For a standalone foreground pool**, issue a one-time code in Console. As the Consumer service account, bind and start the pool using the same file in a writable private directory. Skip this step if you already enabled the systemd service in the [first deployment example](#first-deploy).

```sh
agenux consumer bind --console https://console.example.org --config /path/to/resource.json
# Set Runtime.Instance, runtime credentials and Tags in resource.json.
agenux consumer start --config /path/to/resource.json
```

Enter the code at the hidden prompt or pipe it from a secret manager with `--code-stdin`. Use an HTTPS origin with a trusted certificate and private, loopback or shared (100.64.0.0/10) addresses. Redirects and HTTP proxies are disabled. Binding creates a missing service template and writes the adjacent private `gateway.json`. For an existing binding, use `rebind` or `bind --replace` with a fresh code.

**Manage a Consumer pool**

Run the following commands as the pool owner. Each accepts `--config /path/to/resource.json`. On Linux, changes prefer the only running pool. If several are running, select one interactively or pass its configuration explicitly. Status lists all discovered pools.

| Command | Effect |
|---|---|
| `agenux consumer status [--json]` | Check the local service and Console credentials, node identity, bound resource (`audience`), online state, readiness, capacity, tasks and pending rotation. JSON output is an array. |
| `agenux consumer rebind [--console URL] [--code-stdin]` | Bind a new node. Omit the URL to reuse the Console. Retire the previous node after verification. |
| `agenux consumer migrate --from /old/resource.json --config /new/resource.json` | Transfer an offline node without a new code. Stop the source and wait at least 35 seconds for its last report to expire. The source gateway is cleared. The target keeps its listener, TLS, runtime settings and database. |
| `agenux consumer refresh` | Keep the node ID. Verify a new secret and profile before committing the rotation. |
| `agenux consumer restart` | Restart an existing systemd service and verify local health and a fresh ready report. |
| `agenux consumer unbind` | Stop the service, revoke the node and clear local credentials. A 401 permits local removal with a warning because remote removal cannot be confirmed. |

Use a systemd service whose main command is `/absolute/path/agenux consumer start --config /absolute/path/resource.json`. Stop unmanaged foreground pools first. Drain client connections and tasks before a change. The CLI backs up private gateway files, checks local workers and database identity, and verifies reports using the new credentials. Without a service, it verifies the configuration and Console credentials only. Do not reuse existing Router state with a different issuer or audience.

Keep the printed backup paths private. On failure the CLI restores the previous binding where safe. If a commit or deletion cannot be confirmed, check the Console and `consumer status` before restoring any backup. An old secret may already be invalid.

The bound Router reports agent status on startup and every ten seconds without sharing prompts or credentials in the payload. The next report includes usage matches for the grant references requested by Console. A 401 stops reporting. Binding preserves `AgentStatusSocket`. Bound pools include `NodeID` in their local status response so a compatible Console can count the local and remote reports once when the issuer, audience and registered node ID all match. Unbound pools keep their original response.

For manual setup with an existing Console, follow these steps.

1. Run `agenux consumer init` and fill in [gateway.json](cmd/agenux/gateway.example.json) and [resource.json](cmd/agenux/resource.example.json). Each Consumer binds to one agent instance and has its own SQLite WAL state directory.
2. Set comma-separated `Tags` on the service and assign `AgentTags` to the app in Console. A service needs at least one matching tag to qualify.
3. Run `agenux consumer start` to start the Router and one Consumer by default. Increase `Replicas` and restart to add capacity. Existing sessions stay on their original service.

When launching processes separately, set `Route` on each Consumer. For direct access, use `agenux consumer serve --config FILE` with `"RouterEnabled":false` and omit `Route`.

**Agent monitoring.** Set the same absolute `AgentStatusSocket` path in the Router's `gateway.json` (direct mode uses `resource.json`) and Console's `issuer.json` to inspect replicas, slots, queued tasks and the agents used by each grant. Share the socket (0660) and its Agenux-owned directory (0750) only with a dedicated Console group. Never proxy it publicly. Each Consumer records a grant ID digest, device key thumbprint and last execution time in local SQLite. Lookups cover 30 days and subsequent executions remove expired entries.

**Request verification.** In routed mode, the Router verifies the DPoP signature and request binding. For each proof, it calls Console once over a private channel to check the token, device key and replay status. Consumers redeem single-use tickets for authorization. SSE streams recheck access through token introspection. Only Console connects to Redis.

When upgrading, deploy Console first. Remove `RedisSocket`, `RedisUser` and `RedisPassword` from the Agenux resource configuration. Keep the private connection settings. Drain all old HTTPS resource workers and wait at least 66 seconds before routing traffic to the new workers. This prevents reuse of proofs across the two stores.

The client ID identifies the application. The token identifies the user. Agenux isolates sessions by issuer, tenant, application, subject and audience, and loads only the current conversation for each turn. This interface excludes SSH terminals, personal server workspaces and delegated tasks.

**Start with one action.** Add an “Explain failure” button to an upload screen. Disable built-ins, share only `upload_summary` through an extension, and allow that tool for the app in Console. Once the user approves, the tool reads a summary of errors for the current task. The app displays the agent’s advice on the same screen. Retrying uploads requires a separately authorized action.

**Availability.** The restricted gateway for managed Codex currently supports HTTPS tool calls. Check `client_tools` on `/v1/capabilities` before sending a catalog with a message. SSE signals a pending call. The bound device claims it, asks for approval and returns the result. Built-ins and extensions are independent. When enabled, built-in file edits target the selected workspace and shell commands run in a temporary copy.

**Workspace search.** `builtin/workspace_search` requires `workspace:read` and a literal `query`. The optional relative directory `path` defaults to `.`. A successful page with `truncated: true` is incomplete, even when `files` is empty. To continue, send the same query and path with the returned `nextCursor` unchanged as `cursor`. If no usable cursor or tool budget remains, report the partial results. Search errors stop the turn. SSE distinguishes host approval failure (`[search_approval_denied]`) from explicit user refusal (`[search_user_denied]`).

**Host app automation.** Enable only the UI tools the host implements. Console grants scopes for the application. The host discovers windows, controls and actions at runtime, checks each request and executes approved actions locally. UI tools are independent of workspace and shell access.

| Granted scope | Reserved tools on `server=builtin` | Purpose |
| --- | --- | --- |
| `app:inspect` | `app_inspect`, `app_wait` | Inspect controls or wait for a UI state |
| `app:execute` | `app_execute` | Perform a host-approved action |
| `app:snapshot` | `app_snapshot` | Request a snapshot from the host |

Use the existing `client_tools` flag and require both `mcp:discover` and `mcp:invoke`. Include a UI tool in the message’s `tool_binding` only when the token grants its exact scope. Without UI grants, omit these tools and keep existing extensions unchanged. Extensions cannot use the built-in server or reserved tool names.

**Tool grants.** Anonymous requests for tools must include both MCP scopes and an explicit `mcp_tools` catalog of up to 48 keys, for example `["builtin/app_inspect","guard/guard_usage"]`. Submit the catalog again on refresh. Validate `scope` and the complete `mcp_access` decision before binding any tool. Refresh cannot increase access. Omit `tool_binding` and `Agenux-Tools` when no tools were granted.

Agenux checks the private Console decision by name, including tools sharing a scope. A grant for `app_inspect` alone excludes `app_wait`. An unauthorized entry rejects the entire catalog with HTTP 403 before execution. Never automatically resubmit a message. Private authorization requires an explicit `mcp_tools` array, including `[]` for chat only.

**Intent checks for host actions.** A tool claim can include `intent` with `version` 1, `decision` (`allow`, `ask` or `deny`), `message_id` and `call_id`. Before acting, reclaim the same ticket and verify the IDs, decision, arguments and expiry. The host enforces its own approval policy and current target state. A missing decision provides no automatic approval. Honor denials. Screenshots, shell commands and deletion stay under local approval.

The Codex gateway uses a separate, potentially billable request to the configured model with tools disabled. It sends the operation type, the current user text and up to three recent user messages from the same session, grant and device within ten minutes. Assistant output, tool results and attachments cannot supply permission. The server checks the proposed target separately. Ambiguity, missing evidence, invalid responses and a 12-second review timeout lead to `ask`.

For Guard, check the current binding with `guard_status` or `guard_services`. Before `guard_start`, refresh `guard_services` and match the protected selection exactly. A draft selection via `app_execute` requires a unique enabled control marked `intentEligible: true` and a matching option from the latest inspection. Approving a draft selection does not approve saving or granting access. File edits require explicit paths and content. A patch also requires a matching hash from a current-turn read.

**Application snapshots.** The host asks for native approval on each `app_snapshot` call and redacts sensitive controls before capture. It can return plain text or a JSON string in `result.text` with a string `summary` and an optional `imageJPEG`. Use standard Base64 without a data URL prefix or line breaks. The decoded JPEG must fit within 960 × 960 pixels and 800 KiB. With an image, `result.text` can contain up to 1152 KiB of UTF-8 data. Summaries, text-only results and other tools retain the 32 KiB limit. Allow a 1536 KiB HTTP body on the gateway’s `/v1/sessions/{id}/tool-calls/{call}/result` route.

For an authorized `builtin/app_snapshot`, Agenux sends the summary as untrusted text and the validated image as `input_image` in the same tool result. An invalid image stops the turn. The image stays out of the user message, attachment store and session history.

**Multimedia input is optional.** Applications start with text chat. When the application, token and runtime allow attachments, upload a file to the current session and send its ID with the message. Only explicitly referenced files reach the model. Pi, OpenCode and Codex CLI accept text files, JSON, PNG, JPEG, PDF and WAV with the appropriate configuration. The other CLIs accept text and JSON, with optional OCR for images, text extraction for PDFs and transcription for WAV. Check `input_modes` for native input, text extraction, OCR or speech transcription. Responses remain text. See [supported formats and limits](AGENT-ADAPTERS.md#application-attachments).

## Commands

Use `agenux --help` to list commands and `agenux COMMAND --help` for details. To select an instance, put `--instance NAME` before the command. The default instance is `default`.

| Command | Purpose |
| --- | --- |
| `agenux instances [--json]` | List system instances, including stopped ones |
| `agenux instances --json --accessible` | Discover instances accessible to the current account |
| `agenux instances --user [--json]` | List the current account's [Linux user instances](USER-INSTANCES.md) |
| `agenux session new [--exclusive]` | Create and connect to a terminal session |
| `agenux session list` | List sessions for the selected instance |
| `agenux session attach ID [--control]` | Attach to a session and optionally request input control |
| `agenux session stop ID` | End a session |
| `agenux runtime install [-r FILE]` | Install agent dependencies and register skills from the manifest (latest Pi by default) |
| `agenux runtime install --agent TYPE --dest PATH [--version VERSION]` | Install a non-Pi runtime at a new absolute path for a system deployment |
| `agenux runtime status` | Show automatic upgrade policy, current, previous and in-use releases |
| `agenux runtime auto on\|off` | Enable or pause automatic upgrades for this system instance |
| `agenux runtime upgrade [--check] [--version VERSION] [-r FILE]` | Upgrade now. Use `--check` to verify only and `-r` for Pi requirements |
| `agenux runtime rollback` | Use the previous runtime revision for future starts |
| `agenux agent [--] [ARGS...]` | Open the instance’s native agent to configure a provider or sign in |
| `agenux agent --version` | Show the native agent’s version if its CLI supports this flag |
| `agenux service start` | Start the registered service and enable it at boot |
| `agenux service stop` | Stop temporarily and preserve the boot setting |
| `agenux service stop --forever` | Stop and disable startup at boot |
| `agenux service restart` | Restart with saved settings and retain the MFA configuration and key |
| `agenux service status` | Show service state, agent type, transport, boot and MFA settings |
| `agenux service logs [--follow]` | Read logs or follow new entries with `--follow` |
| `agenux installation preflight\|apply\|recover\|rollback --plan FILE` | Manage a system installation with a pinned plan |
| `agenux mfa enroll` | Enroll and verify MFA, preserving any existing key |
| `agenux mfa status` | Show MFA enrollment and enablement without revealing the key |
| `agenux mfa rotate` | Replace the MFA key after confirmation and verification |
| `agenux consumer init [--config FILE]` | Create private gateway and service templates without overwriting existing files. |
| `agenux consumer bind --console URL [--config FILE] [--code-stdin] [--replace]` | Bind a Router to a private Console. |
| `agenux console init` / `agenux console start` | Run the separate Console executable on the management host. |
| `agenux consumer start [--config FILE]` | Start the Router and its Consumers in the foreground. |
| `agenux consumer router --config FILE` | Start the shared entry point for one or more Consumers. |
| `agenux consumer serve --config FILE` | Start one Consumer behind the Router by default. Configure a separate OAuth issuer for login and token lifecycle. |
| `agenux version` / `agenux --version` / `agenux -v` | Show the CLI version, release date and repository URL |
| `agenux init` | Check the system installation and create a missing gateway template |
| `agenux instance create NAME --agent pi\|codex [--https-only]` | Register and start an isolated instance with A2X enabled by default |
| `agenux https enable --instance NAME` | Deploy a dedicated HTTPS Consumer for the selected runtime |
| `agenux service start --all` | Enable and start registered system instances and CLI-provisioned Consumers |
| `agenux doctor` | Check local CLI prerequisites or verify managed Linux instances, transports and running Consumers |
| `agenux upgrade` | Upgrade Homebrew, standalone Linux or managed instances and HTTPS Consumers |
| `agenux help [command]` | Show CLI help or open a command page, e.g. `agenux help consumer` or `agenux consumer --help`. |

**macOS upgrades.** Drain A2X sessions and tasks, then run `agenux upgrade` as the Homebrew owner without sudo. CLI-only Macs use Homebrew alone. On managed Macs with the official tap, an Apple Silicon bottle and system Python 3, the command also updates registered launchd A2X instances, Discovery and SSH subsystem routes. When the system installation lags, it requests administrator privileges, checks the cached bottle against the official GitHub release digest and backs up the service bindings before switching. Instance settings, isolated accounts, data paths and stopped states are preserved. No HTTPS Consumer is started.

For the first upgrade from v1.0.5 or earlier, run `brew update && brew upgrade leo1394/agenux/agenux` followed by `agenux upgrade`. Use only the latter on subsequent upgrades. If the system switch fails, the installer attempts to restore the previous services and leaves the updated Homebrew CLI in place. Resolve the error and rerun the same command to synchronize the services. Check `agenux version` and `agenux discover`.

**Linux upgrades.** Run `agenux upgrade` as the installation owner. On managed Linux A2X hosts the CLI checks the latest version before requesting sudo. Drain A2X sessions, HTTPS traffic and pending tasks first. Keep the ingress drained until verification finishes. The upgrade requires Python 3 with SQLite, curl, iproute2 and systemd. A2X hosts also need OpenSSH.

**Share the installed program.** For each system or user systemd unit, use the shared executable directly as the main process, for example `ExecStart=/usr/local/bin/agenux consumer start --config /absolute/path/resource.json`. The same rule applies to `consumer serve` and `consumer router`. Keep the existing unprivileged service account, working directory, private configuration and state. For a system unit set `User=` to the service account. For a user unit keep the user manager running. To migrate a pinned binary or private copy, back up the unit, change only the executable path, reload its manager and restart that unit before upgrading.

The transaction updates registered A2X instances and discovery, finds running Consumer units and restarts them through their original managers. It checks A2X handshakes, running binaries, listeners, replica counts, configuration hashes and SQLite file identities. A failed switch restores the previous program and service bindings. Stopped units stay stopped and use the shared path on next start. Console has its own release cycle. For the first upgrade from 1.0.2 or earlier, an administrator must run the verified latest Linux binary from a root-owned directory with `upgrade --bootstrap` on the standard `/usr/local` deployment. Subsequent releases use `agenux upgrade`.

**Linux system upgrades behind a proxy.** Before sudo, the version check honors `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY` and their lowercase forms. Root repeats the check and downloads the release using a direct connection unless an administrator sets up `/etc/agenux/upgrade-proxy`. Put one HTTP or HTTPS proxy URL in this file, for example `http://127.0.0.1:7890`, without credentials, a path or query parameters. The file and its parent directories must be root-owned, free of symlinks and extended ACLs, and writable only by root. On proxy-only networks, configure both steps.

**Automatic Agent runtime upgrades are enabled by default for production instances.** Deploy the updated service and broker first. Each supervisor checks about one minute after startup and every six hours thereafter. A release must pass integrity and compatibility checks before activation. Running terminals and pinned tasks retain their versions. Major semantic version changes require offline migration.

An explicit version upgrade or a rollback pauses automatic upgrades. Run `sudo agenux --instance NAME runtime auto on` to resume, or `sudo agenux --instance NAME runtime upgrade` to check and upgrade now. Pi requirements pins still apply. DeepSeek Harness follows the upstream `latest` tag, which can include release candidates. ZCode uses administrator-supplied local releases. See [installation requirements and channels](AGENT-ADAPTERS.md#managed-cli-releases).

### Install and start

With Agenux and Bun installed, run the following as the service account to install the Pi runtime and open Pi:

```sh
agenux runtime install
agenux agent
```

Use `/login` and `/model` in Pi. System registration requires an administrator-owned installation plan. Run preflight before applying it. To start an already registered instance, use the following commands.

```sh
sudo agenux service start
sudo agenux service status
```

OpenSSH must be enabled. Ubuntu also requires `systemd` and `acl`.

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

The tested Bun version is 1.4.3 (Darwin arm64). Configure the executable in the managed runtime.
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
key and enter a code to verify it. Starting or restarting a registered instance preserves MFA.

`mfa enroll` preserves an existing key. Only `mfa rotate` explicitly replaces it,
after confirmation and verification of the replacement authenticator. The state
directory remains service-owned with mode `0700`; the key uses mode `0400`.
OpenSSH controls shell access separately.

### Delegated background tasks

The M1 deployment and acceptance record (internal documentation) covers the
persistent Janus connection, scoped grants, fixed build/test profiles, Pi
reports, reconnecting to a running task, and revocation.

### Standard A2A and additional runtimes

See M2/M3 deployment and acceptance (internal documentation) for the local JSON-RPC/SSE endpoint, grant scope, optional signed webhooks, Docker volume and Codex report adapter. Managed PTYs continue after client detachment until explicit stop or process exit. Multiple clients can view a session; only its current controller can send input. A server restart does not promise continuation of an interrupted interactive turn.

For a delegated Pi report, send up to four inline A2A parts with `mediaType` and base64 `raw`. Allow up to 349,528 encoded bytes in total and 256 KiB per decoded file. PNGs require a vision-capable provider and may contain up to 8 million pixels. For text PDFs, pin Poppler's `pdftotext` and sibling `pdfinfo` in the deployment and configure `pdfExecutable`. The processor rejects documents over 16 pages or 64 KiB of extracted text. Run OCR on scans before submission.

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

Janus registers platform `a2x` with the type of an accessible system
instance. Check the deployed instance's advertised methods before use.
Use one AGENUX_HOME per harness.
Connect with `janus spawn agent USER@HOST -p PORT` after configuring the
SSH subsystem. Background jobs use the corresponding TYPE-report profile.
ACP adds delegated background tasks. Pi, OpenCode and Codex CLI support
native terminals in managed system instances.
Task.metadata["a2x.failure"] carries the safe machine-readable failure
classification. A pending provider login requires action on the execution host.

### Project and chat archive

Projects and chats support reversible archive. Archived items are hidden from
normal lists; history and files remain intact. Projects can be deleted after
their sessions are deleted. See workspace lifecycle (internal documentation)
for the authenticated A2X methods and retention semantics.

### Local and remote managed sessions

Use `agenux --instance NAME session new` locally, then attach from Janus CLI or
Facet to view the same session and explicitly take control. Run the local client
as the authorized user, without sudo; it uses the public authenticated ingress
and the same instance MFA. `agenux agent` remains the provider configuration
entry and does not create a managed session.

The internal implementation and acceptance checklist covers M1–M3 scope, supported imports, external-service attachment and remaining
real-machine checks. The new client/service changes are local development builds.

## License

[Apache License 2.0](LICENSE)
