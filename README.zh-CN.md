# Agenux

[English](README.md) · [简体中文](README.zh-CN.md)

Agenux 是 [Agent-to-Execution（A2X）协议](https://github.com/leo1394/A2X) 的 Go 实现。它让你通过 SSH 连接到运行 Agent 的主机，从 Janus 或本地 CLI 创建会话、恢复历史和管理任务。应用可以通过 HTTPS 和 OAuth 接入隔离会话，发送文本或多媒体，借助 Agenux Host SDK 将已有业务功能按需开放给远端 Agent。

- **安全连接与实例发现。** 通过 SSH 登录，按实例要求完成 MFA。客户端发现当前用户可访问的实例：只有一个时自动选择，有多个时由调用方选择。指定实例后不会回退到其他实例，重连时校验原绑定。
- **用户身份隔离。** Agenux 根据可信连接识别用户，按身份限制项目、会话、终端和任务的 API 访问。该隔离可与共享的操作系统账号或模型凭据并存。
- **跨设备观测、接管与恢复。** 多台设备可同时查看同一托管终端，获授权的设备可申请输入控制权。断线后可重新附着到仍在运行的进程；支持历史恢复的适配器可在进程退出后继续工作。
- **多模型与适配器。** 在 Pi 等运行时中选择提供商和模型。客户端按适配器声明的能力分别启用原生终端、结构化消息、本地工具和委派任务。
- **按需共享工具（Shared MCP）。** Janus 为当前 A2X 连接共享工具。应用可从一个按钮开始，例如“解释上传失败”，只为本轮 HTTPS 消息共享一个只读查询工具。宿主逐次审批调用并回传结果。
- **委派与持久任务。** 使用可过期、可撤销的授权委派任务。已接受的持久任务可在客户端断线后继续；调用方可用幂等键重试，并在授权范围内查看状态、事件、产物和用量。

[首次部署](#first-deploy) · [安装 CLI](#install) · [快速上手](#quickstart) · [架构](#架构) · [命令参考](#命令参考)

<a id="first-deploy"></a>

## 首次部署示例（Ubuntu + Codex）

在使用 systemd 的全新 Ubuntu 主机上，以 `sudo` 组的普通用户在私有终端执行。下面直接安装系统服务，无需另装用户版 CLI。已有部署用 `agenux upgrade` 升级。

### 1. 安装并创建 A2X 实例

A2X 需要启用 OpenSSH。创建实例时按提示绑定 MFA，进入 Codex 后完成登录并退出，再运行验收命令。

**只用 HTTPS** 时，省略 `openssh-server acl`，将下面的创建命令换成 `sudo agenux instance create codex-main --agent codex --https-only`，跳过 MFA 和 `agent` 登录，继续第 2 步。

```sh
sudo apt-get update
sudo apt-get install -y ca-certificates curl python3 iproute2 util-linux passwd openssh-server acl
curl -fsSL https://raw.githubusercontent.com/leo1394/agenux/HEAD/install.sh -o install.sh
sudo bash install.sh --system
sudo agenux instance create codex-main --agent codex
sudo agenux --instance codex-main agent
sudo agenux doctor
```

看到 `agenux-codex-main.service OK` 和 `agenux-discovery.service OK` 后，即可用当前登录账号从 Janus 连接并选择 `codex-main`。**只用 A2X 到这里即可。**

### 2. 可选：用一次性接入码启用 HTTPS

一次性接入码需要 Agenux v1.0.5 或更高版本和配套的 Console。运行 `agenux consumer bind --help` 可检查支持情况。v1.0.4 可按[兼容部署指南](SYSTEM-DEPLOYMENT.md#3-启用-https)手工配置网关。

假设 Console 已启用私网节点接口 `/nodes/v1/`。准备一份 HTTPS 专用的 Codex 凭据文件 `$HOME/consumer-auth.json`。本例复用 `codex-main` 运行时，默认启动 1 个副本、2 个并发槽位，应用的 `AgentTags` 需包含 `coding` 或 `tools`。

```sh
sudo apt-get install -y bubblewrap
sudo install -o root -g root -m 600 "$HOME/consumer-auth.json" /etc/agenux/auth.json
```

在 Console 打开 **Agent 管理 → Agent Consumer节点 → 生成接入码**，填写唯一设备名、选择目标资源（Audience），输入管理员动态码确认。用 Console 的 `ConsumerURL` 替换示例地址，须为系统信任的私网 HTTPS 地址，可带端口、不带路径。5 分钟内按终端提示输入一次性接入码，输入不回显。

```sh
sudo agenux consumer bind --console https://console.example.org --config /etc/agenux/resource.json
sudo agenux https enable --instance codex-main
sudo agenux doctor
```

`bind` 写入 `/etc/agenux/gateway.json`。`https enable` 复制绑定，创建独立服务账号和业务配置，自动启动并设置开机自启。看到 `agenux-consumer@codex-main.service OK` 后，在 Console 确认节点上线。

<details>
<summary>从命令行核对节点并验证应用接入</summary>

等待约 10 秒，让副本完成就绪上报，再以实际服务账号读取部署后的配置。

```sh
owner=$(systemctl show -p User --value agenux-consumer@codex-main.service)
sudo -H -u "$owner" /usr/local/bin/agenux consumer status --json --config /var/lib/agenux-host/https.codex-main/resource.json
```

确认 `node.audience` 与目标资源一致、`online=true`、`ready=1`、`slots=2`。应用另配 AI Service URL，通过 TLS 反向代理将 `/oauth/*` 转给 Console、`/v1/*` 转给本机 `127.0.0.1:19462`，再完成一次授权和对话。

</details>

<a id="install"></a>

## 安装 CLI

**macOS · Homebrew**

通过 Agenux Tap 安装：

```sh
brew tap leo1394/agenux https://github.com/leo1394/agenux.git
brew install leo1394/agenux/agenux
```

**Ubuntu / Linux · 独立安装器**

下载并运行安装脚本。脚本选择对应架构的稳定版发行包，并校验 SHA-256。

```sh
curl -fsSL https://raw.githubusercontent.com/leo1394/agenux/HEAD/install.sh -o install.sh
bash install.sh --prefix "$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
agenux --help
```

支持 amd64 和 arm64。使用 `--version X.Y.Z` 指定版本。

**Windows 平台说明**　Agenux 目前不支持原生 Windows。已使用 WSL 2 的用户可在其 Linux 发行版内参考上述 Linux 安装步骤；该环境尚未实机验收。

### 备选：下载源码并编译

安装 Go 1.26 或更新版本及 make（macOS 可通过 Xcode Command Line Tools 获取 make）。下载项目源码并进入包含 Makefile 的目录，运行以下命令。Linux 主机如需托管系统服务，还需要 systemd 和 OpenSSH。

```sh
make install PREFIX="$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
agenux --help
```

这会把程序安装到 `~/.local/bin`。最后一条命令应显示用法和子命令。把 PATH 设置加入 shell 配置，即可在新终端中使用。

<a id="quickstart"></a>

## 快速上手

独立安装后运行 `agenux doctor`，可查看本地 Pi 依赖和默认 Consumer 配置文件是否存在。首次安装时可选组件缺失属正常情况，检查不会启动 Agent 或连接模型。若当前账号无权检查某个文件，对应字段显示为 `null` 并给出提示，其余检查继续执行。Linux 系统级安装沿用受管服务验收流程。

**第一次在本机运行 Pi：** 安装 Bun，以将要使用 Pi 的普通用户运行以下命令。在 Pi 界面用 `/login` 登录提供商，使用 `/model` 选择模型。

```sh
agenux runtime install
agenux agent
```

默认仅安装最新版 `pi-agent`。如需自定义，请按 [requirements.txt](requirements.txt) 中的注释修改清单，然后运行 `agenux runtime install -r requirements.txt`。

**连接已部署的实例：** 在服务主机上，以获授权的用户运行以下命令。先查看可访问实例，用其名称替换 NAME，再用列表返回的会话 ID 替换 ID。添加 `--control` 可申请输入控制权。

```sh
agenux instances --json --accessible
agenux --instance NAME session new
agenux --instance NAME session list
agenux --instance NAME session history ID | less
agenux --instance NAME session rename ID "Release review"
agenux --instance NAME session attach ID
```

配合支持[视口协议 v1](docs/terminal-viewport-v1.md) 的 Janus 客户端，`janus connect` 连接 Agent 时会打开独立视口。上滚或按 Page Up 可浏览保留的终端行及可用的原生对话，按 End 回到实时画面。

使用 `agenux session new --exclusive` 或 `janus connect DEVICE --exclusive` 创建独占会话。其他已授权连接可以观测运行中的终端、读取历史；只有创建连接可以输入、获取控制权或停止会话。创建连接断开后，运行中的终端仍受保护，直到进程退出。Super Agent 可在 `initialize` 响应中确认 `terminalMultiplex.exclusiveSession`，再通过同一条 A2X 连接调用 `session.open` 并传入 `{"exclusive":true}`。

## 架构

Agenux 在 Agent 所在的主机上实现 [Agent-to-Execution（A2X）协议](https://github.com/leo1394/A2X)。需要操作原生终端或委派任务时，使用 **OpenSSH + A2X**。应用内对话与工具调用使用 **HTTPS + OAuth**，用户无需服务器账号。

![Agenux 架构：Janus 经 OpenSSH / A2X 访问实例，应用经 HTTPS 网关接入 Console 和 Consumer Router。](assets/architecture-zh-CN.svg)

[查看升级前后对比图：槽位分配与工具等待](assets/architecture-comparison-zh-CN.svg)

**槽位分配。** 管理员在服务端分别配置两条通道的策略。`agenux session new` 的 `--exclusive` 只控制终端操作权。

| 通道 | 配置项 | 默认行为 |
| --- | --- | --- |
| OpenSSH / A2X | `Core.A2XSlotMode` | `exclusive`，每条连接占用一个槽位，断开后释放 |
| HTTPS 经 Router | `Limits.HTTPSSlotMode` | `multiplexed`，按租户、应用和用户公平排队，调度执行步骤 |

**会话隔离。** 槽位只代表执行容量。每次执行按身份和会话 ID 加载历史。两个会话即使先后使用同一槽位，也各自保留独立上下文。

**会话存储与运行监控** 面向 HTTPS 应用会话。SQLite WAL 保存消息、队列状态、检查点和工具回执。SSE 按游标续读事件，运行指标记录排队、执行和工具等待耗时。存储层按归属和会话 ID 查询记录，Core 在执行和恢复时复核权限与消息绑定。

**工具等待与恢复** 支持挂起的步骤在等待 MCP 时关闭沙箱并让出容量。Agenux 用本轮内存密钥加密检查点，将其绑定到会话、消息、授权和执行轮次。工具回执须匹配原消息、调用 ID 和票据。回执入库后任务重新排队，复核授权、运行时版本和检查点后，在新沙箱中用原会话历史和回执继续执行。进程重启后密钥丢失，无法自动恢复。目前仅 Codex 支持这项挂起能力。

**统一授权层**在各入口完成身份验证后，按访问主体、目标实例、资源归属、操作和有效期决定是否放行。个人 SSH 会话可按配置使用登录账号。委派任务必须持有有效授权，只能使用授权指定的执行配置。OAuth 用户只能访问获准的会话与附件。Console 按应用限定内置工具权限和扩展允许清单。共享工具还需本机许可。

**共用 Agent Runtime** 按实例名选择程序。管理员为每个 Consumer 配置 `Runtime.Instance`。设为 `codex-main` 后，Janus CLI 和应用使用同一份 Codex CLI。升级或回滚一次即可，新终端和下一轮应用请求使用同一激活版本。已运行的进程和已锁定版本的委派任务继续使用原版本。各入口分别管理凭据、权限和会话历史。详见[运行时配置](AGENT-ADAPTERS.md#shared-agent-runtime)。

**持久化存储** 保存会话记录、任务上下文、执行事件、产物和私有附件。个人会话按用户隔离，委派任务上下文按授权隔离，应用会话按租户、应用和用户身份隔离。私有附件仅限所属会话访问。`tasks.submit` 保存每次提交的任务输入和调度信息。通过 A2A 消息延续同一需求时，在同一 `grantId` 下复用 `contextId`，Agenux 会按长度限制带入最近最多八个任务的历史。原生终端进程退出后能否恢复对话，取决于对应 CLI 的恢复能力。

### Agenux Core 的职责

| 模块 | 职责 |
| --- | --- |
| **Transport**（传输层） | **OpenSSH / A2X** 负责实例发现、连接管理和重连。**HTTPS / OAuth / DPoP** 接收访问令牌与设备密钥持有证明，提供消息、附件和 SSE 事件流 |
| **身份与生命周期管理** | 映射身份，按需验证 MFA，统一校验访问权限。管理实例绑定、会话生命周期、终端独占控制、委派任务及消息去重与配额 |
| **槽位策略选择** | 分别配置 A2X 和 HTTPS 的独占或多路复用模式。HTTPS 复用时，支持挂起的步骤收到工具回执后重新排队 |
| **会话上下文隔离** | 按身份与会话加载历史，按消息与调用 ID 关联工具回执 |
| **Multimedia Processing**（多媒体处理） | 校验格式、匹配已启用的输入能力，按配置提取 PDF 文本、执行 OCR 或转写音频。会话授权与附件存储分别管理 |
| **Shared MCP**（工具调用协调） | 校验工具目录与授权，按连接或消息路由请求、关联结果并处理取消。工具由宿主或获准的扩展服务执行 |
| **Adapter Registry**（适配器注册表） | 注册受信任的适配器，声明各自的能力，按实例配置和请求类型选择适配器，拒绝不支持的操作 |
| **Agent Adapter Interface**（统一适配接口） | 定义原生启动、配置、协议转换和会话恢复等操作的调用方式。各适配器处理对应 CLI 的差异，并声明支持的操作 |
| **Shared Runtime**（共用运行时） | 安装运行时，检测版本，锁定委派任务版本，验证升级兼容性，切换版本并支持回滚 |
| **Execution Broker**（执行代理） | 按个人、委派或应用身份选择执行环境，隔离系统账号、进程、工作目录、凭据和执行权限 |

### 系统实例与托管的 Agent CLI

[Janus Confidential CLI](https://github.com/leo1394/homebrew-janus) 和 Super Agent 通过 Janus 本机连接服务访问实例。连接服务维护 SSH 主连接，识别用户身份或委派。A2X 在已认证的 SSH 通道上逐行传输 JSON-RPC 2.0。客户端先调用 `initialize`，按需完成 MFA，再用 `agent.info` 确认实例身份。

实例管理器按名称选择已注册实例，管理服务配置和启停，重连时校验实例绑定。会话管理器检查资源归属，分别管理原生会话 ID、终端控制权与应用文本历史。

架构图底部列出当前支持的 Agent CLI。Core 通过统一接口调用各实例的适配器。接入新的 CLI 时，可实现并注册对应的适配器。

个人 SSH 和[原生委派会话](AGENT-ADAPTERS.md#native-delegation)支持**相同的系统级 Agent 和对应的适配器能力**。原生委派需要新授权，使用独立执行账号和工作区。[持久化委派任务](AGENT-ADAPTERS.md#durable-native-tasks)绑定授权和会话。Pi 和 OpenCode 的结构化请求可在断线后继续执行。终端任务由独占控制端提交结果。固定后台任务仍按原配置执行。

**HTTPS 应用与个人 SSH、原生委派可选择相同的 Agent CLI。** 管理员通过 `Runtime.Instance` 选择实例。应用只能在自己的隔离环境中发送消息和获准的附件，无权接管个人终端或访问个人工作区。下表中的 CLI 使用[独立的非交互配置和凭据代理](AGENT-ADAPTERS.md#non-interactive-application-workers)，需按厂商版本验证。它们在原生会话中支持独占输入和运行中重连，进程退出后再启动会开启新的厂商会话。

| Agent | `--agent TYPE` | 原生命令 |
| --- | --- | --- |
| Claude Code | `claude-code` | `claude` |
| DeepSeek Harness | `deepseek-harness` | `dsh tui` |
| Antigravity | `antigravity` | `agy` |
| Grok Build | `grok-build` | `grok` |
| Kimi Code | `kimi-code` | `kimi` |
| CodeBuddy | `codebuddy` | `codebuddy` |
| ZCode | `zcode` | `zcode` |

`principal-v1` 表示 API 按用户身份隔离。客户端根据握手中的 `capabilities` 和 `methods` 分别判断原生终端、本地工具和委派任务是否可用。系统级 Codex 按绑定的原生线程 ID 恢复会话。[Linux 用户级实例](USER-INSTANCES.md) 单独注册。新增 Agent 请参阅[适配器职责边界和验收清单](AGENT-ADAPTERS.md)。

### 托管 Plugins

使用 `agenux plugins` 管理系统实例。旧命令 `agenux skill` 仍可管理 Skill，原有安装记录无需迁移。用 `-i NAME` 选择实例，默认目标为 `default`。使用 `--all` 批量安装会跳过不支持该类型的 Agent。请替换示例中的实例名、服务地址和应用 ID。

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

| 类型 | 支持范围 |
| --- | --- |
| Skill | Pi、OpenCode、Codex CLI 均支持 GitHub 和本地目录。本地 `SKILL.md` 的 YAML 头部需包含 name 和 description。 |
| MCP | OpenCode 和 Codex CLI 支持托管 HTTPS 服务。已有的 stdio 服务也会列为原生 MCP。 |
| App | 按 Codex CLI 应用 ID 管理 `apps` 中的启用策略。账户授权需另行完成。 |
| Plugin | 三种 Agent 都支持 Skill 组合包。根目录 `plugin.json` 可写为 `{"name":"tools","skills":"./skills/"}`，组件放在 `skills/<name>/SKILL.md`。Pi 和 OpenCode 还可用 `--type plugin --name tools package@1.2.3` 注册固定版本的 npm 包。 |

使用 `search QUERY --marketplace OWNER/REPO` 搜索组合包。安装返回的带 `#NAME` 的 GitHub 链接时，仅导入其中的 Skill。用 `update` 更新 GitHub 内容。本地目录与 npm 包通过重新安装更新。安装前请审查脚本，变更后新建会话。状态反映配置，无法证明服务已连接。

只有 `managed` 条目可修改。遇到同名项用 `--type` 区分。OpenCode JSONC 只读。共用 SSH 登录主目录时只支持具备独立 XDG 配置的 OpenCode。操作作用于当前管理员绑定的执行身份或仅运行时实例的唯一执行身份。所有命令支持 `--json`。通过认证的 A2X 客户端可用 `plugins.list`、`plugins.info`，并通过 `plugins.search/install/update/enable/disable/remove` 管理 Skill。原生配置变更需在本机执行。保留 `skill.search` 和 `skill.install`。

### 应用接入与 OAuth

应用只配置一个 HTTPS 服务地址。网关按路径转发请求，应用用 `{}` 创建会话，无需选择 Agent。

| 路径 | 处理方式 |
| --- | --- |
| `/oauth/*` | Console 处理登录、匿名授权、令牌签发、刷新和撤销 |
| `/v1/capabilities` | Router 返回获准服务都支持的能力 |
| `/v1/sessions` | Router 为新会话分配服务，查询时汇总当前身份的会话列表 |
| `/v1/sessions/{sid}/…` | Router 按会话 ID 转给原 Consumer，处理消息、附件、工具调用和 SSE 事件流 |

**可选页面上下文。** 当 `GET /v1/capabilities` 返回 `"app_context": true` 时，应用可以在消息中附带页面快照，例如 `"app_context": {"pane":"logs","focusedService":"api"}`。模型仅在本轮看到这份数据。快照不授予任何权限，应用执行工具前仍需核验实时状态。使用同一幂等键重试时须沿用原快照，更改或移除快照会返回 HTTP 409。

**启动与扩容**

多机集中管理时，在管理机单独安装 `agenux-console`，运行 `agenux console init` 和 `agenux console start`。两条命令均可使用 `--config FILE`，默认路径为 `~/.config/agenux-console/issuer.json`。

**独立前台运行**时，管理员在 Console 签发接入码后，以 Consumer 服务账号在可写的私有目录中绑定并启动，两条命令使用同一份业务配置。已按[首次部署示例](#first-deploy)启用 systemd 服务的主机跳过这一步。

```sh
agenux consumer bind --console https://console.example.org --config /path/to/resource.json
# 在 resource.json 中配置 Runtime.Instance、运行时凭据和 Tags
agenux consumer start --config /path/to/resource.json
```

按提示输入接入码，终端不回显。自动化时可通过 `--code-stdin` 从凭据管理器管道读取。Console 必须使用系统信任的 HTTPS 证书，实际连接地址仅限私网、回环或 100.64.0.0/10，禁用重定向和 HTTP 代理。绑定会在业务文件缺失时创建模板，并在同目录写入私有的 `gateway.json`。已有绑定使用 `rebind` 或 `bind --replace` 配合新接入码换绑。

**管理 Consumer 实例**

以服务账号执行以下命令，均支持 `--config /path/to/resource.json`。Linux 下变更命令优先选择唯一运行实例。多个实例运行时，交互选择或显式指定配置。状态命令默认列出所有发现的实例。

| 命令 | 行为 |
|---|---|
| `agenux consumer status [--json]` | 核查本机服务、Console 凭据、节点身份、绑定资源（`audience`）、在线状态、就绪副本、槽位、任务和待提交的轮换。JSON 输出为数组。 |
| `agenux consumer rebind [--console URL] [--code-stdin]` | 兑换新码，验证通过后注销旧节点。省略 URL 时沿用原 Console。 |
| `agenux consumer migrate --from /old/resource.json --config /new/resource.json` | 无需新码，迁移离线节点。先停止源实例，等待末次上报至少 35 秒后再迁移。源网关会清除绑定，目标保留监听端口、TLS、业务配置和数据库。 |
| `agenux consumer refresh` | 保留节点 ID，轮换密钥并同步配置，验收后提交新密钥。 |
| `agenux consumer restart` | 重启已有 systemd 服务，检查本机健康状态和重启后的就绪上报。 |
| `agenux consumer unbind` | 停止服务、注销节点并清除本地凭据。若凭据已失效并返回 401，仅清除本地绑定并提示无法确认远端删除。 |

systemd 主进程命令应为 `/绝对路径/agenux consumer start --config /绝对路径/resource.json`。手工前台运行的实例需先停止。变更前排空客户端连接和任务。CLI 会备份私有网关文件，核查本机副本和数据库身份，并验证新凭据的上报。没有服务时只验证配置和 Console 凭据。现有 Router 状态不能跨签发方或受众复用。

备份含敏感凭据，请妥善保管。失败时 CLI 会在安全条件下恢复原绑定。如果提交或注销结果不确定，请先核对 Console 和 `consumer status`，避免恢复已经失效的密钥。

已绑定的 Router 启动时立即上报 Agent 状态，此后每 10 秒上报一次。下一轮采集会查询 Console 指定的授权摘要并回传匹配结果。上报正文不包含提示词或凭据。收到 401 后停止上报。绑定会保留已有的 `AgentStatusSocket`。已绑定实例的本地状态响应会带上 `NodeID`，支持去重的 Console 在签发方、受众和已注册节点 ID 均匹配时只统计一次。未绑定实例的响应保持原样。

手工配置已有 Console 时按以下步骤操作。

1. 运行 `agenux consumer init`，填写[平台配置](cmd/agenux/gateway.example.json) `gateway.json` 和[服务配置](cmd/agenux/resource.example.json) `resource.json`。每个 Consumer 绑定一个 Agent 实例，使用独立的 SQLite WAL 状态目录。
2. 在服务的 `Tags` 中填写逗号分隔的标签，在 Console 为应用分配 `AgentTags`。至少一个标签匹配时，该服务才可参与分配。
3. 运行 `agenux consumer start`，默认启动 Router 和一个 Consumer。增加 `Replicas` 并重启即可扩容，已有会话仍归原服务。

分进程部署时为每个 Consumer 配置 `Route`。如需直连，使用 `agenux consumer serve --config FILE`，设置 `"RouterEnabled":false` 并省略 `Route`。

**Agent 管理**。在 Router 的 `gateway.json`（直连时使用 `resource.json`）和 Console 的 `issuer.json` 中设置相同的 `AgentStatusSocket` 绝对路径，即可查看副本、槽位、排队任务和授权实际使用的 Agent。套接字权限为 0660，父目录由 Agenux 持有，仅与 Console 的专用组共享（0750）。禁止公开转发。Consumer 在本地 SQLite 中记录执行过的授权 ID 摘要、设备公钥指纹和最近执行时间。查询窗口为 30 天，后续执行会清理过期记录。

**请求验证。** 路由模式下，Router 校验 DPoP 签名和请求绑定。每份证明由 Console 通过私有接口核对一次令牌、设备密钥和重放状态。Consumer 通过一次性票据取得授权，SSE 期间通过内省持续复核。只有 Console 连接 Redis。

升级时先更新 Console。从 Agenux 资源服务配置移除 `RedisSocket`、`RedisUser` 和 `RedisPassword`，保留私有连接设置。所有旧版 HTTPS 资源进程停止接收请求并处理完已有请求后，至少等待 66 秒再向新版转发流量，避免切换存储期间重复接受同一份证明。

应用 ID 标识接入应用，用户身份来自授权令牌。服务端按令牌签发方、租户、应用、用户及目标资源隔离会话，每轮只加载当前会话的上下文。该入口不开放 SSH 终端、服务端个人工作区或委派任务。

**从一个业务动作接入。** 在上传页添加“解释失败”按钮。应用关闭内置 MCP，通过扩展清单仅共享 `upload_summary`，Console 为该应用允许同名工具。用户确认后，工具读取当前任务的错误摘要。Agent 给出建议，应用将结果显示在原页面。重试上传需要另外开放并授权写操作。

**能力边界。** 当前 HTTPS 工具调用由托管 Codex 的受限网关支持。应用先检查 `/v1/capabilities` 的 `client_tools`，再随本轮消息发送工具目录。SSE 只通知有待领取的调用，原绑定设备领取、审批并回传结果。内置工具组和扩展清单可独立使用。启用内置组后，文件修改作用于选定工作区，Shell 在临时副本中运行。

**工作区搜索。** `builtin/workspace_search` 需要 `workspace:read` 权限和搜索文本 `query`，可选相对目录 `path` 默认为 `.`。返回 `truncated: true` 表示本页搜索成功但尚未搜完，即使 `files` 为空也不能断定没有匹配项。续页时保留原查询和目录，将 `nextCursor` 原样传给 `cursor`。缺少可用游标或调用次数耗尽时，应说明结果不完整。搜索出错会停止本轮操作，SSE 分别提示宿主未批准（`[search_approval_denied]`）和用户明确拒绝（`[search_user_denied]`）。

**宿主应用 UI 自动化。** 应用按需启用已实现的 UI 工具。Console 只配置应用权限，窗口、控件和可用操作由宿主在运行时发现。宿主逐次核验请求，在本机执行获准操作。UI 工具与工作区、Shell 权限相互独立。

| 授予的权限 | `server=builtin` 保留工具名 | 用途 |
| --- | --- | --- |
| `app:inspect` | `app_inspect`、`app_wait` | 查看控件或等待界面进入指定状态 |
| `app:execute` | `app_execute` | 执行宿主批准的操作 |
| `app:snapshot` | `app_snapshot` | 向宿主请求界面快照 |

客户端沿用 `client_tools` 字段，并确认令牌同时具备 `mcp:discover` 和 `mcp:invoke`。只有令牌授予了表中对应的权限，才将该工具加入本轮消息的 `tool_binding`。未获 UI 权限时，省略这些工具，原有扩展照常使用。扩展不得冒用内置服务名或保留工具名。

**工具部分授权。** 匿名申请工具时必须显式提交包含 `mcp:discover mcp:invoke` 和相应工具范围的 `scope`，以及最多 48 项的 `mcp_tools` JSON 数组。工具授权刷新时也须提交清单，刷新不能扩权。宿主核对返回的 `scope` 和完整的 `mcp_access` 决定后再绑定获准工具。全部被拒时省略 `tool_binding` 和 `Agenux-Tools` 请求头，继续纯聊天。

Agenux 按 Console 私有鉴权结果逐项核对工具名。即使两个工具共用权限范围，单独获准的 `app_inspect` 也不能调用 `app_wait`。目录夹带未授权工具时，服务端在执行前返回 HTTP 403，客户端不要自动重发消息。私有授权必须包含 `mcp_tools` 数组，纯聊天返回 `[]`。

**宿主操作意图判定。** 领取工具调用时，响应可包含 `intent`，字段为 `version`（当前为 1）、`decision`（`allow`、`ask` 或 `deny`）、`message_id` 和 `call_id`。执行前再次领取同一票据，核对 ID、判定、参数和有效期。宿主仍须执行本地审批策略并核实目标状态。缺少判定时不能据此自动批准，收到 `deny` 时拒绝执行。截图、Shell 和删除仍由宿主审批。

Codex 网关会向配置的模型发起独立的无工具请求，可能产生额外费用。请求仅包含操作类型、本轮用户原文和同一会话、授权及设备下最近十分钟内最多三条用户消息。助手回复、工具结果和附件不能提供授权。服务端另行核对具体目标。意图不明、证据不足、响应无效或判定超过 12 秒时返回 `ask`。

Guard 通过 `guard_status` 或 `guard_services` 获取当前绑定。调用 `guard_start` 前重新查询 `guard_services`，确认保护已开启且服务清单与已选项完全一致。通过 `app_execute` 修改草稿选项时，最近一次检查必须能唯一匹配已启用且标记为 `intentEligible: true` 的控件和选项。批准草稿选择不会授权保存或资源访问。文件修改须明确路径和内容，补丁还须匹配本轮读取的文件哈希。

**应用快照。** 每次调用 `app_snapshot`，宿主都应通过原生界面请求批准，并在截图前遮蔽敏感控件。`result.text` 可以返回纯文本，也可以返回 JSON 字符串，包含字符串字段 `summary` 和可选字段 `imageJPEG`。图片使用标准 Base64 编码，不带数据 URL 前缀或换行。解码后的 JPEG 宽高各不超过 960 像素，文件不超过 800 KiB。含图的 `result.text` 按 UTF-8 计算最多 1152 KiB，摘要、无图结果及其他工具结果仍限 32 KiB。网关的 `/v1/sessions/{id}/tool-calls/{call}/result` 路由应允许 1536 KiB 的请求体。

对于已授权的 `builtin/app_snapshot`，Agenux 将摘要作为不可信文本，将校验通过的截图作为 `input_image`，随同一条工具结果交给模型。图片无效时终止本轮。截图不会写入用户消息、附件存储或会话历史。

**多媒体输入按需启用。** 应用默认使用文本对话。应用配置、令牌权限与运行时均支持附件时，先将文件上传到当前会话，再在消息中引用附件 ID。每轮只向模型发送本次明确引用的附件，Pi、OpenCode 和 Codex CLI 均可配置为接收文本文件、JSON、PNG、JPEG、PDF 和 WAV。其余 CLI 接收文本和 JSON，图片可显式启用 OCR，PDF 和 WAV 可先提取文本或转写。通过 `input_modes` 可区分原生输入、文本提取、OCR 和语音转写。回复仍为文本。详见[支持的格式和限额](AGENT-ADAPTERS.md#application-attachments)。

## 命令参考

使用 `agenux --help` 查看命令列表，用 `agenux COMMAND --help` 查看具体用法。操作指定实例时，把 `--instance NAME` 放在命令前，省略时使用 `default`。

| 命令 | 作用 |
| --- | --- |
| `agenux instances [--json]` | 列出系统实例，包括已停止的实例 |
| `agenux instances --json --accessible` | 查询当前账号可访问的实例 |
| `agenux instances --user [--json]` | 列出当前账号的 [Linux 用户级实例](USER-INSTANCES.md) |
| `agenux session new [--exclusive]` | 创建并连接终端会话 |
| `agenux session list` | 列出当前实例的会话 |
| `agenux session attach ID [--control]` | 连接已有会话，可申请输入控制权 |
| `agenux session stop ID` | 结束指定会话 |
| `agenux runtime install [-r FILE]` | 按清单安装 Agent 依赖并注册 skills，默认安装最新版 Pi |
| `agenux runtime install --agent TYPE --dest PATH [--version VERSION]` | 将非 Pi 运行时安装到新的绝对路径。注册系统实例时指定该程序 |
| `agenux runtime status` | 查看自动升级开关、当前版本、上一版本及使用中的版本 |
| `agenux runtime auto on\|off` | 启用或暂停当前系统实例的自动升级 |
| `agenux runtime upgrade [--check] [--version VERSION] [-r FILE]` | 立即检查并升级，`--check` 仅验证，`-r` 仅适用于 Pi |
| `agenux runtime rollback` | 后续启动使用上一个运行时版本 |
| `agenux agent [--] [ARGS...]` | 打开当前实例的原生 Agent，配置提供商或登录 |
| `agenux agent --version` | 查看当前实例的原生 Agent 版本（需原生 CLI 支持） |
| `agenux service start` | 启动已注册服务并启用开机启动 |
| `agenux service stop` | 临时停止，保留开机启动设置 |
| `agenux service stop --forever` | 停止并关闭开机启动 |
| `agenux service restart` | 按已保存配置重启，保留 MFA 设置和密钥 |
| `agenux service status` | 查看运行状态、Agent 类型、传输方式、开机启动及 MFA 设置 |
| `agenux service logs [--follow]` | 查看日志，`--follow` 持续跟踪 |
| `agenux installation preflight\|apply\|recover\|rollback --plan FILE` | 按固定计划管理系统安装 |
| `agenux mfa enroll` | 注册并验证 MFA，保留已有密钥 |
| `agenux mfa status` | 查看 MFA 注册和启用状态，隐藏密钥 |
| `agenux mfa rotate` | 确认并验证后更换 MFA 密钥 |
| `agenux consumer init [--config FILE]` | 创建平台和服务两份私有配置模板，不覆盖已有文件。 |
| `agenux consumer bind --console URL [--config FILE] [--code-stdin] [--replace]` | 将 Router 绑定到私有 Console。 |
| `agenux console init` / `agenux console start` | 在管理机调用单独安装的 Console 程序。 |
| `agenux consumer start [--config FILE]` | 前台启动 Router 和所有 Consumer。 |
| `agenux consumer router --config FILE` | 启动一个或多个 Consumer 共用的路由入口。 |
| `agenux consumer serve --config FILE` | 启动单个 Consumer，默认接入 Router。登录、发令牌、刷新和撤销由独立 OAuth 授权服务负责。 |
| `agenux version` / `agenux --version` / `agenux -v` | 显示 CLI 版本、发布日期及项目地址 |
| `agenux init` | 检查系统安装并创建缺失的网关模板 |
| `agenux instance create NAME --agent pi\|codex [--https-only]` | 注册、隔离并启动实例，默认启用 A2X |
| `agenux https enable --instance NAME` | 为指定实例部署独立的 HTTPS Consumer |
| `agenux service start --all` | 启用并启动已注册的系统实例及通过 CLI 部署的 Consumer |
| `agenux doctor` | 检查本地 CLI 环境，或验收 Linux 系统实例、接入点与运行中的 Consumer |
| `agenux upgrade` | 升级 Homebrew、Linux 独立安装或受管系统实例与 HTTPS Consumer |
| `agenux help [command]` | 显示 CLI 帮助。用 `agenux help consumer` 或 `agenux consumer --help` 查看具体命令。 |

**macOS 升级**。先排空 A2X 会话和任务，再用 Homebrew 安装账号执行 `agenux upgrade`，不要给整条命令加 sudo。仅安装 CLI 时只更新 Homebrew。使用官方 tap、Apple Silicon 瓶装包和系统 Python 3 的受管主机会同步更新已注册的 launchd A2X 实例、发现服务和 SSH 子系统入口。系统版本落后时才会请求管理员授权，独立从 GitHub 查询正式包摘要，核验后备份并切换。保留各实例配置、隔离账号、数据目录和停用状态，不启动 HTTPS Consumer。

从 v1.0.5 及更早版本首次迁移时，先运行 `brew update && brew upgrade leo1394/agenux/agenux`，再运行 `agenux upgrade`。此后只需后者。若系统切换失败，升级器会尝试恢复原服务，Homebrew CLI 保留新版。解决报错后再次执行同一命令即可补齐系统版本。用 `agenux version` 和 `agenux discover` 核对版本和实例。

**Linux 升级**。使用安装账号运行 `agenux upgrade`。托管 A2X 的 Linux 主机会先检查新版本，需要提权时才调用 sudo。升级前排空 A2X 会话、HTTPS 流量和待处理任务，验证通过后再恢复流量。升级依赖带 SQLite 的 Python 3、curl、iproute2 和 systemd。启用 A2X 的主机还需要 OpenSSH。

**共用安装程序**。系统级和用户级 systemd 服务都应直接使用共享程序作为主进程，例如 `ExecStart=/usr/local/bin/agenux consumer start --config /绝对路径/resource.json`。`consumer serve` 和 `consumer router` 同样适用。保留原有非特权账号、工作目录、私有配置和状态目录。系统级服务通过 `User=` 指定服务账号，用户级服务需保持用户管理器运行。迁移固定版本或独立副本时，先备份服务定义，只替换启动命令中的程序路径，重新加载对应的 systemd 管理器并重启该服务，再执行升级。

升级器统一更新已注册的 A2X 实例和发现服务，识别运行中的 Consumer 服务，通过各自的管理器重启，并校验 A2X 握手、运行程序、监听端口、副本数、配置摘要和 SQLite 文件标识。切换失败时恢复旧程序和服务绑定。已停用的服务保持停用，下次启动时使用共享版本。Console 独立发布。标准 `/usr/local` 部署从 1.0.2 及更早版本首次升级时，管理员需在 root 管理的目录中使用已校验的最新版 Linux 程序执行 `upgrade --bootstrap`。之后统一使用 `agenux upgrade`。

**Linux 系统升级代理**。提权前的版本检查支持 `HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY` 及对应的小写变量。root 重新检查版本和下载发行包时默认直连。管理员可在 `/etc/agenux/upgrade-proxy` 中单独写入一行 HTTP 或 HTTPS 代理地址，例如 `http://127.0.0.1:7890`，不带凭据、路径或查询参数。文件及各级父目录须归 root 所有，禁止其他用户写入，不能使用符号链接或扩展 ACL。网络仅允许代理访问时，请同时配置这两个阶段。

**系统实例默认自动升级 Agent 运行时**。部署新版 Agenux 服务和执行器后，服务启动约一分钟后首次检查，此后每六小时检查一次。仅在校验和兼容性探测通过后切换版本。正在运行的终端、已绑定的任务继续使用原版本。语义化版本跨主版本升级需离线迁移。

指定版本升级或回滚后会暂停自动升级。使用 `sudo agenux --instance NAME runtime auto on` 恢复，使用 `sudo agenux --instance NAME runtime upgrade` 立即检查升级。Pi 清单中的固定版本仍生效。DeepSeek Harness 跟随官方 `latest`，可能包含 RC。ZCode 从管理员维护的本地校验包更新。详见[安装条件和更新源](AGENT-ADAPTERS.md#managed-cli-releases)。

### 安装与使用

安装 Agenux 和 Bun 后，使用服务账号运行以下命令安装 Pi 运行时并打开 Pi。首次使用时通过 `/login` 和 `/model` 配置提供商及模型。

```sh
agenux runtime install
agenux agent
```

生产安装使用固定安装计划。实例注册后，管理员可执行 `sudo agenux service start` 启动服务并启用开机启动。普通用户通过已配置的 SSH 子系统远程连接，或在本机用同一身份创建和连接会话。

```sh
janus spawn agent USER@HOST -p PORT
agenux --instance NAME session new
agenux --instance NAME session list
agenux --instance NAME session attach ID --control
```

### 会话与任务

A2X 通过 SSH 传输 JSON-RPC。托管终端允许多个客户端查看，同一时间只有控制者可以输入。断开终端连接后，托管进程可继续运行，显式停止会话或进程退出时结束。项目和会话归档后从常规列表隐藏，历史与文件保留。

后台任务使用授权范围内的执行配置。使用 OpenCode 或 Claude Code 的本地预设前，先在执行主机安装相应程序并完成提供商认证。Docker 配置使用按摘要固定的镜像，默认关闭网络，仅挂载任务目录。

### 跨机器验收

在服务端的 `~/.agenux/release.log` 写入唯一发布标识。在工作站上用 `tests/local-ticket.mjs` 启动 stdio MCP 服务，仅共享 `read_ticket`。让远端 Agent 读出工作站票据和服务端发布标识并与原值核对，提示词中不提供答案。

A2X v1 在 SSH 上传输按行分隔的 JSON-RPC。客户端用版本 1 和显式工具列表调用 `initialize`，再用 `session.open` 或 `session.resume` 打开会话，通过 `task.send` 发送会话 ID 和文本。`task.delta` 返回增量输出，`clientTool.call` 回调共享工具的客户端。连接中断会停止当前同步 Pi 轮次，已完成的历史可恢复，部分输出不会重放。

原验收环境使用 Bun 1.4.3（Darwin arm64）。Bun 路径由受管运行时提供。认证完成后，`agent.info` 返回执行环境和能力，`agent.status` 返回活动轮次和终端数。A2A v0.3 的 `message/send` 接收文本和可选的 `contextId`，Pi 提供用量时响应包含主模型用量。旧 HTTP 监听器与 bearer token 已停用，仍在运行的旧服务会保留监听器直至迁移。传输回归测试使用 `tests/provider-fixture.mjs` 产生确定性响应并验证 Pi 工具调用。

### 交互终端与 MFA

Janus 转发终端字节和窗口大小，服务端 Pi 在 PTY 中绘制编辑器、补全菜单和 Markdown。显示效果取决于字体、颜色、Pi 版本和扩展。共享工具仍经 A2X 回调客户端。

需要密码和第二因素时，在 OpenSSH 中启用密码认证。即使复用 SSH master，每条新 A2X 连接仍独立验证 MFA。在私有终端登记并验证认证器。

```sh
sudo agenux mfa enroll
sudo agenux mfa status
```

`mfa enroll` 保留已有密钥，`mfa rotate` 在确认并验证新认证器后替换密钥。启动和重启均保留 MFA 设置。SSH shell 的访问由 OpenSSH 管理。

### 委派任务、A2A 与附件

Janus 长连接支持限定范围的授权、固定构建和测试配置、Pi 报告、重新连接运行中的任务及撤销授权。服务还支持本地 JSON-RPC/SSE 端点、可选签名 webhook、Docker 卷和 Codex 报告适配器。服务重启可能中断正在进行的交互轮次。

Pi 报告通过 A2A Part 的 `mediaType` 和 base64 `raw` 接收最多 4 个内联附件。编码后总量最多 349,528 字节，每个解码附件最多 256 KiB。PNG 需要视觉模型，单图最多 800 万像素。文本 PDF 需要在部署中固定 Poppler 的 `pdftotext` 和同目录的 `pdfinfo`，并指定 `pdfExecutable`。超过 16 页或提取文本超过 64 KiB 的文档会被拒绝。扫描件须先做 OCR。

### Go 启动器与 ACP 运行时

Go 启动器从安装位置的 `../libexec/agenux` 查找服务。默认 Pi 使用 Bun，原有实例、授权、会话和任务数据库保存在 `AGENUX_HOME`。每个运行时使用独立的 `AGENUX_HOME`。

本地运行时使用部署账号的权限和提供商配置。OpenCode 的本地清单示例：

```yaml
type: opencode
executable: opencode
args: [acp]
sandbox: local
```

Docker 模式要求 Linux、本地 Docker daemon 和可访问的任务目录。清单可指定密钥环境变量名称和网络模式（默认 none，可选 bridge）。容器使用只读根目录和临时 /tmp，移除 capabilities，执行进程无法访问用户的 SSH 或 Janus 套接字。ACP 会话不授予客户端文件系统、MCP 或终端能力，无人值守的权限请求会被拒绝。

Janus 注册的平台为 `a2x`，类型对应部署的运行时。后台任务使用对应的 `TYPE-report` 配置；机器可读失败类别位于 `Task.metadata["a2x.failure"]`。提供商要求登录时，需要在执行主机上完成。

### 项目归档与本地会话

项目及聊天可恢复归档。删除项目之前须先删除其会话。实例内按认证身份隔离项目与会话历史，模型及已安装技能在实例内共享。本机连接托管会话时使用获授权的普通用户，不需要 sudo，连接经过认证入口并遵循实例 MFA。`agenux agent` 用于配置提供商。支持的历史导入、外部服务附着范围和剩余实机检查由内部验收清单记录。

## 开源协议

[Apache License 2.0](LICENSE)
