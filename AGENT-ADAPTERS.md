# Agent adapter contract

This document defines the acceptance criteria for adding an agent to Agenux. System services use the execution broker. Private Linux instances have a separate, owner-managed launch path.

## One command surface

An instance name selects a deployment. Its trusted registration selects an adapter type. The model, provider and login method belong to that instance's native configuration. Changing any of them must not change instance identity or discovery routing.

Keep the existing `agenux --instance NAME` command families for service management, MFA, native configuration (`agent`), sessions and supported runtime operations. Use the same service templates and A2X discovery protocol across agent types. Do not add a vendor-specific executable wrapper, service manager, discovery protocol or fallback to the default instance.

## Ownership

| Component | Responsibilities |
| --- | --- |
| Core | Authenticate, enforce MFA and authorization, manage session ownership, exclusive control, tasks, cancellation and lifecycle. Dispatch through declared capabilities. |
| Multimedia processing | Validate configured inputs, resolve model capabilities and apply explicit conversion modes. Session policy controls attachment access. |
| Adapter registry | Resolve a stable type identifier from a trusted registration. Check scope, required runtime and implemented operations. Reject unknown, duplicate and incompatible entries. |
| Agent Adapter Interface | Define the operations Core can request. Each adapter supplies CLI-specific configuration, capabilities, runtime requirements, launch arguments, supported resume bindings and protocol conversion. Return a launch plan for validation. |
| Execution broker | Select and enforce the execution identity, approved executable, working directory, environment, credential access and process isolation. Reject an invalid plan before execution. |
| Runtime manager | Own version checks, installation, verification, upgrades and rollback. Use adapter metadata for package and version differences. |
| Transport and discovery | Publish authorized system instances and verify A2X connections over OpenSSH. For HTTPS, verify signed requests locally and ask Console to authorize each proof. Console owns the Redis replay store. Recheck ongoing streams by token introspection. Keep user registrations outside the system discovery trust boundary. |

A new type using existing capabilities should require an adapter, trusted registration, runtime metadata and tests. Review any new type switch in the core, broker, deployment, CLI or discovery code. If an agent needs a new shared operation, define its capability, authorization and failure behavior once. Keep vendor flags and wire formats in the adapter.

[A2X](internal/transport/a2x) and [HTTPS](internal/transport/https) authenticate through separate entry points. [Policy](internal/identity/policy.go) evaluates the verified subject, target and action against trusted capabilities. [Core](internal/core) coordinates [sessions](internal/session) and [tasks](internal/task). The [registry](internal/adapter/registry.go) selects a trusted [contract](internal/adapter/contracts.go). Implementation packages include [Pi](internal/adapter/pi), [OpenCode](internal/adapter/opencode), [Codex](internal/adapter/codex) and [shared terminal support](internal/adapter/terminalcli). [Runtime](internal/runtime) owns version selection, scheduling, leases and rollback. The [broker](internal/execution) binds execution identities and launches isolated processes. [Dependency checks](internal/core/boundaries_test.go) cover platform-specific source files too.

## Capabilities and trust

- Derive advertised A2X capabilities and methods from the registered implementation, deployment scope, runtime availability and applicable policy. Check authorization again on every request. Reject unsupported calls even if a client invokes them directly.
- Declare interactive terminals, native history, structured turns, external attachment and client tools independently. Every system adapter exposes its native capabilities in both personal and delegated sessions. A successful PTY launch proves only the terminal path.
- Use the same adapter contract in user and system scopes. A private Linux instance runs as one trusted OS account. Its session directories organize history. System deployments require a trusted system registration and broker-enforced isolation. Never promote a user manifest, socket or provider file into system authority.
- Adapters cannot choose an OS identity or launch outside the system broker. Keep provider authentication separate from Agenux MFA. Keep credentials out of registration records, command arguments, discovery results, logs and test fixtures.
- Bind each native conversation to the instance ID, authenticated principal, Agenux session ID and adapter type. Persist the exact native ID before reporting resumability. On missing, ambiguous or conflicting bindings, fail closed and require explicit recovery. Never select a conversation by recency.

## Managed CLI releases

Use the registered type for both the deployment and its execution profile. For example, install Claude Code into an existing administrator-owned directory, then register the absolute executable in the system deployment and its pins.

```sh
sudo agenux runtime install --agent claude-code --dest /opt/agents/claude
# Once the production instance is registered
sudo agenux --instance claude-main runtime status
sudo agenux --instance claude-main runtime upgrade --check
sudo agenux --instance claude-main runtime auto off
sudo agenux --instance claude-main runtime auto on
```

| Type | Release channel | Required files |
| --- | --- | --- |
| `claude-code` | [Claude Code](https://code.claude.com/docs/en/setup) platform package on npm | Native executable |
| `deepseek-harness` | [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/cli-help.md) via `@deepseek-ai/dsh` | Node.js and npm. The upstream latest tag may point to an RC |
| `antigravity` | [Antigravity CLI](https://formulae.brew.sh/cask/antigravity-cli) | Google archive with the platform SHA-256 from Homebrew |
| `grok-build` | [Grok Build](https://formulae.brew.sh/cask/grok-build) | xAI standalone executable with the platform SHA-256 from Homebrew |
| `kimi-code` | [Kimi Code](https://www.kimi.com/code/docs/en/kimi-code-cli/guides/getting-started) via `@moonshot-ai/kimi-code` | Node.js and npm |
| `codebuddy` | [CodeBuddy](https://www.codebuddy.ai/docs/cli/quickstart) via `@tencent-ai/codebuddy-code` | Node.js and npm |
| `zcode` | Administrator-built [ZCode Agent CLI](https://github.com/zai-org/ZCode/blob/main/apps/zcode-cli/README.md) | Local release and adjacent resources |

The adapters listed above expose native terminals in personal and delegated sessions. An Agenux session ID binds the workspace and live terminal. When the process exits, the next launch opens a fresh CLI. No adapter guesses a vendor session from the latest conversation. Set up the provider with `agenux --instance NAME agent` under the configured identity. Registering a terminal does not enable OAuth inference or add structured turns.

Node-based adapters require a system-owned Node.js binary and npm in the same trusted bin directory. Use a current Node.js 24 LTS patch or later that satisfies the package engines. The installer drops privileges, disables npm lifecycle scripts and checks the lockfile. Keep the sibling `PATH.runtime` directory with each bundle launcher. Grok Build and Antigravity use Homebrew metadata directly on Linux and macOS and do not require a local Homebrew installation. Only the release in the current manifest is downloadable. Use `runtime rollback` for a previously installed version.

For ZCode, stage a trusted build in `/etc/agenux/releases/zcode/`. Place an executable named `zcode` at the archive root with its required resources. Use regular files and directories with relative names. Name the tarball `X.Y.Z.tar.gz` matching the CLI version. Publish `latest` last as a single line containing `X.Y.Z SHA256_HEX`. All parent paths, files and manifests must be root-owned and protected against non-owner writes. Agenux checks this channel on the same schedule as network sources.

Automatic checks run only for admitted production instances. Checks use the normal upgrade lock, skip older versions, verify a staged program as an unprivileged account and atomically update the version selector. Adapters with native terminal bindings probe version and help. Pi, OpenCode and Codex retain their session compatibility checks. Network or probe failures leave the active release unchanged. An explicit version upgrade or rollback pauses automatic changes. Use `runtime auto on` to resume scheduled checks. Pi also respects a pinned requirement in the deployment's bundled requirements file.

## Native delegation

Agenux derives native delegation from the system adapter registration. Each CLI provides the same native operations as in a personal session, including each adapter's limits on history, structured turns, tools and recovery. The server advertises available operations through `agent.info`. Server support alone does not establish Janus or Facet client support.

| Access | Execution | Scope |
| --- | --- | --- |
| Personal SSH | Administrator-selected personal account | Personal sessions, provider configuration and allowed resources |
| Native delegation | Dedicated task account, same system adapter, runtime pinned per grant | Grant-specific sessions, workspace, durable tasks, terminal and supported adapter methods |
| Fixed background job | Approved program or Pi RPC worker | Durable `tasks.submit`, results, events and retries under a fixed profile |
| Application HTTPS | Isolated application worker | Same managed CLIs as personal SSH, private text history and approved media |

### Administrator configuration

Add a distinct name to the production deployment's `Tasks` array. Keep existing fixed profiles unchanged.

```json
{"Tasks":[{"Name":"super","Native":true}]}
```

In the administrator-owned execution policy referenced by `Policy`, add the corresponding profile and account to **each** admitted principal. This example shows fields to merge. Replace the account details with an existing dedicated account and private home (mode `0700`). Use distinct UID and GID values per principal, separate from control and login accounts.

```json
{
  "taskExecutor": {"username":"agx-task","uid":701,"gid":702,"home":"/srv/agenux/task"},
  "tasks": [{"name":"super","protocol":"native"}]
}
```

The native profile takes no executable, arguments, working directory, timeout or input media list. The broker validates the policy, resolves the registered runtime and selects credentials. Configure the delegated provider separately. Slots, session IDs and workspace paths are scoped to a grant. Grants under one principal share its task OS account, so use separate accounts or instances for mutually untrusted workloads. Optional `taskExecutor.history` and `taskExecutor.external` use the normal source and target schemas with `principalId` set to the intended grant ID. No personal history sources or external targets are inherited.

Recompute deployment pins for changed files and run deployment preflight before activation. Previously issued fixed grants cannot authorize native sessions. Use a new profile name and grant. Keep profiles referenced by existing ledger records.

### Super Agent connection sequence

1. The owner authenticates through OpenSSH / A2X, checks `agent.info.capabilities.delegatedNative` and calls `grant.create` with `{"actorId":"super-agent","profile":"super","ttlSeconds":3600,"maxConcurrent":1}`. Retain the returned instance ID and grant ID with the work item. Store the credential separately in protected storage.
2. Use a dedicated, idle connection for the same owner and instance. Complete `initialize` and MFA. Send `delegated.call` with the following parameters. This is an Agenux server extension. Only send it after capability discovery.

```json
{"method":"agent.bind","grantId":"<grant-id>","credential":"<grant-credential>"}
```

3. Verify the returned `agent.info`, including the instance, grant principal and methods. Use `session.open` and `terminal.open` or the adapter's advertised turn methods. Set `exclusive` on open to prevent input takeover. Keep the session ID and protect the recovery token. Grant management is unavailable on the bound connection.
4. For the same work item, reconnect and bind the same valid grant. Use `session.recover` with the session ID and recovery token for an exclusive controller, or `session.resume` for an ordinary session. A failed bind requires a fresh connection. Never fall back to personal execution.
5. Expiry and `grant.revoke` close delegated connections and stop managed work, including detached terminals. A server restart may interrupt live processes. Vendor history recovery follows the same rules as personal SSH.

### Durable native tasks

After `agent.bind`, check `agent.info.capabilities.nativeTasks` and the advertised methods. Version 1 supports two ways to submit work on the current session.

| Capability | `tasks.submit` parameters | Execution and completion |
| --- | --- | --- |
| `turn` | `sessionId`, `idempotencyKey`, `text` | The server runs a structured turn without client tools. It continues across a disconnect and records the adapter’s response. |
| `terminal` | The same fields plus the active `runId` | An attached exclusive controller records the intent in `text`. Agenux never sends it as keystrokes. The controller uses `terminal.input` and reports the result with `tasks.complete` using `sessionId`, `runId`, `taskId` and `artifact`. The result is marked `resultSource: controller`. |

Both accept an optional `dispatchContext`. Save the task ID and reuse the same key and unchanged parameters for a retry. New work requires a free slot. A busy session does not queue another task. After reconnecting, bind the same grant and use `tasks.get` with `taskId` to check progress. To resume terminal control, recover the exclusive session, save the rotated token and reattach to the same run. After cancellation or interruption, start a fresh run. A restart marks unfinished work as interrupted without replaying it.

Fixed queue workers advertise `capabilities.delegatedBackground`. Submit their jobs via `delegated.call` on an unbound connection. Fixed grants cannot open native terminals and native grants cannot select a fixed worker.

## Shared Agent Runtime

The registry declares application input support separately from native terminals and tasks. The HTTPS service uses a local unprivileged broker. It accepts an authorized text session handle and reads the persisted turn for that session. It has no connection to the system broker socket. Application output is text. Input formats are configured separately.

The [command entry point](cmd/agenux/consumer.go) reads the deployment configuration. The [HTTPS handler](internal/transport/https/sessions.go) receives an initialized service and the settings required for authorization and replay checks. [Core](internal/core/text.go) checks ownership, applies quotas, deduplicates submissions and persists model bindings and results. Closing an SSE stream leaves accepted work running. Revocation or service shutdown cancels execution. On restart, unfinished turns become errors and retries with the same key return the original message ID.

The [runtime selector](internal/runtime/revisions.go) checks the execution realm and adapter capabilities before choosing a version. Only delegated tasks can create persistent task pins. The [text broker](internal/execution/text_broker.go) reserves one invocation per conversation and holds its revision until the final write. The SSH broker and the HTTPS service resolve the same executable from the system instance, including the original deployed version.

### Bind an application to a system instance

Set `Runtime.Instance` in the **server** configuration passed to `agenux consumer serve --config FILE`. The application still uses one HTTPS URL. For example, use this fragment for a Linux system instance named `codex-main`.

```json
{
  "Runtime": {
    "Instance": "codex-main",
    "CodexAuthFile": "/var/lib/agenux-consumer/.codex/auth.json",
    "Model": "gpt-6.3-astra"
  }
}
```

1. Start the updated production instance first. Its supervisor publishes a read-only program reference under `/run/agenux-runtimes/` after admission. The reference contains no credentials, home directories or broker sockets. All native profiles must agree on the program and version directory.
2. For all managed CLIs, replace the old `Bundle`, `ManagedRoot` and `BunExecutable` settings with `Instance`. For Codex keep the consumer account's private `CodexAuthFile` (mode `0600`) and model settings. Restart the HTTPS service once. An explicit `Agent` must match the registered adapter. Standalone CLI configurations fail at startup.
3. Manage the installation with `sudo agenux --instance codex-main runtime status`, `runtime upgrade` and `runtime rollback`. The supervisor republishes older private version selectors with only the active and previous version names. New processes follow the same selection. Existing terminals and in-flight requests keep their current executable.

The HTTPS service checks the live registration on every turn and pins the system instance ID in its state directory. A stopped, unavailable or replaced instance blocks new execution. There is no fallback to another installation. A named binding shares executable files only. The consumer service keeps its own authorization, credentials, model policy, isolated worker processes and conversation history. The optional Codex `ModelPolicy` value `follow-astra` selects a visible newer Astra model for new conversations. Existing conversations retain their model.

All application deployments require a live `Runtime.Instance`. Remove legacy `Runtime.Endpoint` and `Runtime.APIKey` fields before starting the service. Use a fresh state directory when switching from an unbound provider and retain the old history separately. Pi requires the standard package layout and uses the instance's Bun executable.

Run Linux CLI workers under a dedicated unprivileged account with bubblewrap. Allow traversal to the runtime and read access to the selected program and packages. Restrict Pi and OpenCode network egress at deployment. Keep task pins, personal data and privileged broker leases private.

### Non-interactive application workers

Every system adapter must declare an application profile. Each HTTPS deployment chooses one instance. An application cannot choose the executable, model, arguments, environment or native session. The [non-interactive profiles](internal/adapter/terminalcli/application.go) start a fresh process per turn. Agenux supplies completed turns from that application session and the pending input. A successful exit publishes one text answer through the usual SSE channel. A failed exit discards stdout.

For example, a Linux deployment of Claude Code can use this server-side fragment. Replace the model with one enabled at the provider.

```json
{
  "Runtime": {
    "Instance": "claude-main",
    "Model": "provider-model-id",
    "ProviderProxySocket": "/run/agenux-egress/claude.sock",
    "CAFile": "/etc/agenux/egress-ca.pem"
  }
}
```

- Supply a dedicated HTTPS credential proxy separately. The socket speaks HTTP CONNECT. The proxy terminates the guest TLS connection using a certificate signed by the configured CA, verifies upstream TLS and replaces the placeholder credential only on allowed provider requests. Restrict destinations, paths, model and methods per deployment. Deny unrelated traffic and disable prompt logging. Treat this proxy as trusted with conversation content. A plain CONNECT relay cannot supply credentials.
- Use a root-owned socket with group access for the dedicated application account and no access for others. Keep the parent path and public CA file root-owned and protected from writes. Never mount private keys or a personal CLI home. The [worker](internal/execution/headless_linux.go) uses fresh home and workspace directories and a private network. A CLI that ignores the proxy cannot reach the provider.
- [Claude Code](https://code.claude.com/docs/en/cli-reference), [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/bundle/headless/README.md) and [CodeBuddy](https://www.codebuddy.ai/docs/cli/reference) read stdin. [Antigravity](https://antigravity.google/docs/cli/headless/) uses JSON events. [Grok Build](https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md) reads a sealed prompt file.
- [Kimi Code](https://www.kimi.com/code/docs/en/kimi-code-cli/reference/kimi-command.html) and [ZCode](https://github.com/zai-org/ZCode/blob/main/apps/zcode-cli/packages/cli/src/run.ts) receive a single prompt argument inside the worker. Require host procfs `hidepid=2` and a dedicated service UID. Keep command-line telemetry disabled. The entire serialized prompt must fit below 128 KiB. Larger prompts fail without truncation. ZCode receives a temporary [provider configuration](https://github.com/zai-org/ZCode/blob/main/apps/zcode-cli/docs/usage/03-config.md) for the [Z.AI model API](https://docs.z.ai/guides/overview/quick-start).
- Validate provider authentication, model selection, proxy compatibility, two-turn continuity and cross-session isolation for each vendor release before enabling traffic. The application profile grants no access to A2X tools, SSH terminals, delegation or personal files. Vendor tools may still operate within the disposable sandbox.

## Application attachments

Enable `Attachments: true` only for an approved OAuth client in Agenux Console. Keep the default text scopes and explicitly request `attachment:upload`, `attachment:read` and, when needed, `attachment:delete`. Existing tokens do not gain scopes on refresh. On the resource server, set `Runtime.InputMedia` to an array of MIME types supported by the selected model. An omitted or empty list disables new uploads and file input. Unsupported combinations fail at startup.

The following defaults apply **only to MIME types listed in `Runtime.InputMedia`**. Check that the configured model accepts every native input. Capability discovery reports server policy, not a probe of the model provider.

| Application runtime | Text and JSON | PNG and JPEG | PDF | WAV |
| --- | --- | --- | --- | --- |
| Pi | Native | Native via [RPC](https://docs.pi.dev/latest/rpc-commands) | Extract text | Transcribe speech |
| OpenCode | Native | Native via [CLI file input](https://opencode.ai/docs/cli/commands/) | Extract text | Transcribe speech |
| Codex CLI | Native | Native | Native | Native via [Responses](https://developers.openai.com/api/docs/guides/audio-understanding) |
| Other managed CLIs | Native | Explicit OCR | Extract text | Transcribe speech |

Use `Runtime.InputModes` to override individual defaults. For example, merge these fields into an existing Linux runtime configuration to recognize scanned PDFs and transcribe speech locally.

```json
{
  "InputMedia": ["text/plain", "application/json", "image/png", "image/jpeg", "application/pdf", "audio/wav"],
  "InputModes": {"application/pdf": "ocr", "audio/wav": "transcribe"},
  "OCRLanguage": "chi_sim+eng",
  "WhisperModel": "/var/lib/agenux/models/ggml-small.bin"
}
```

- `native` uses the [adapter](internal/adapter/media.go) to send the original data. Text and JSON are included as UTF-8. Pi receives inline images. OpenCode gets ephemeral read-only files with generated guest names. No worker can browse the attachment directory.
- `extract` uses `pdfinfo` and `pdftotext` for PDF text. `ocr` uses Tesseract for PNG and JPEG, adding `pdfinfo` and `pdftoppm` for PDFs. Install the requested language data (default `eng`). Local PDF conversion accepts up to 16 pages.
- `transcribe` uses whisper.cpp for WAV. Install `/usr/local/bin/whisper-cli` and set `WhisperModel` to the absolute path of a trusted model. Only the transcript reaches the model. Speech transcription loses other audio cues.

[Local conversion](internal/multimedia/processor.go) requires an unprivileged Linux worker, `/usr/bin/bwrap`, `/usr/bin/prlimit` and the selected tools under `/usr/bin` except for whisper-cli. Use root-owned binaries and model files under protected directories. Missing required executables or an invalid policy prevent startup. Converters have no network access and get at most 60 seconds and 64 KiB of output text per file. A conversion error or empty result fails the turn. Native input failures never trigger an automatic retry in another mode.

1. Read `GET /v1/capabilities` with a device-bound token. Check `upload`, `input_media` and `input_modes`. Treat unlisted types as unsupported.
2. POST raw bytes to `/v1/sessions/{id}/attachments` with the exact MIME type, a unique `Idempotency-Key` and lowercase hexadecimal `X-Content-SHA256`. Retry an uncertain result with the same key and contents. Use a fresh DPoP proof for every request.
3. POST to `/v1/sessions/{id}/messages` with a separate key and `{"parts":[{"type":"text","text":"Describe this"},{"type":"attachment","id":"<id>"}]}`. The leading text is optional. The original `{"text":"..."}` contract and SSE remain available.
4. GET the attachment collection to list metadata. GET or DELETE `/v1/sessions/{id}/attachments/{file}` to retrieve or remove an item. Resolve outstanding uploads before claiming an anonymous session by deleting files or waiting for expiry.

[Core](internal/core/attachments.go) checks session ownership and scope on each action. [Storage](internal/attachment/storage) uses private files under `StateDir/.attachments`. Use encrypted storage and exclude transient files from long-lived backups. Each file expires after 24 hours. Cleanup runs on startup, on upload and every 15 minutes. Limits are 4 MiB per file, four files and 8 MiB per turn, 32 files and 16 MiB per session, 32 MiB per owner, and 2,048 files or 512 MiB per service. Text and JSON are limited to 64 KiB each. Images are limited to 8 million pixels. WAV requires canonical 16-bit PCM, one or two channels and at most 60 seconds. PDF checks cover the header and end marker only. Enable PDF only for a trusted provider.

The service persists reference IDs and text. Explicitly reference an attachment again to reuse it. Deletion cannot retract data already sent to a provider or remove excerpts in earlier model answers.

## Codex implementation status

The current [Linux user planner](internal/adapter/user.go) and [user session host](internal/core/user_instance.go) support native configuration and managed terminals. The user planner scopes `CODEX_HOME` per session and currently uses `resume --last` when a history directory exists. This is a legacy limitation. Reattaching a live PTY does not prove that restarting a process recovers the right conversation.

The [system Codex broker](internal/execution/thread.go) binds the native thread ID to the instance, principal, session, project and execution profile. It verifies the binding on resume. Test with at least two interleaved sessions, including another principal and a newer unrelated conversation. Never use `resume --last` in system scope. A Codex report task, a local CLI installation or an entry in `agenux instances --user` cannot establish system discovery support.

## Standard service rollout and review checklist

1. Move Pi and OpenCode behind the trusted registry. Preserve their existing command behavior, capability sets, session ownership, access restrictions and discovery results. Use a fixture adapter to check that a new type can reuse existing operations without new vendor branches.
2. Register Codex with explicit capabilities. Test native configuration, terminal launch, input, resize, detach, reattach, stop and process restart with exact native binding. Check that unimplemented methods are absent and direct calls are denied.
3. Provision a system instance through the standard installer and execution broker. Test unknown types, forged profiles, unauthorized principals, cross-instance access, MFA failures and revoked access. Verify that an identically named user instance cannot shadow a system endpoint.
4. Exercise runtime installation, version checks, upgrade and rollback with preserved session bindings. Verify that an unsupported or unavailable runtime cannot silently select another agent.
5. Verify Janus A2X discovery with an authorized and an unauthorized account. Check the advertised instance name and type, then compare the authenticated `agent.info` identity and capabilities with the deployment. Verify an explicit instance selection never falls back.
6. Record results by scope, agent, runtime version and platform. Require Codex end-to-end system evidence and Pi/OpenCode regression results before declaring the system adapter ready. Keep user PTY results separate.

See [Linux user instances](USER-INSTANCES.md) for the current private deployment procedure.
