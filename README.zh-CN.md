# Agenux

[English](README.md) · [简体中文](README.zh-CN.md)

Agenux 是 [Agent-to-Execution（A2X）协议](https://github.com/leo1394/A2X) 的 Go 实现。它让你通过 SSH 连接到运行 Agent 的主机，从 Janus 或本地 CLI 创建会话、恢复历史和管理任务。应用可以通过 HTTPS 和 OAuth 接入隔离会话，发送文本或多媒体，借助 Agenux Host SDK 将已有业务功能按需开放给远端 Agent。

- **安全连接与实例发现。** 通过 SSH 登录，按实例要求完成 MFA。客户端发现当前用户可访问的实例：只有一个时自动选择，有多个时由调用方选择。指定实例后不会回退到其他实例，重连时校验原绑定。
- **用户身份隔离。** Agenux 根据可信连接识别用户，按身份限制项目、会话、终端和任务的 API 访问。该隔离可与共享的操作系统账号或模型凭据并存。
- **跨设备观测、接管与恢复。** 多台设备可同时查看同一托管终端，获授权的设备可申请输入控制权。断线后可重新附着到仍在运行的进程；支持历史恢复的适配器可在进程退出后继续工作。
- **多模型与适配器。** 在 Pi 等运行时中选择提供商和模型。客户端按适配器声明的能力分别启用原生终端、结构化消息、本地工具和委派任务。
- **按需共享工具（Shared MCP）。** Janus 为当前 A2X 连接共享工具。应用可从一个按钮开始，例如“解释上传失败”，只为本轮 HTTPS 消息共享一个只读查询工具。宿主逐次审批调用并回传结果。
- **委派与持久任务。** 使用可过期、可撤销的授权委派任务。已接受的持久任务可在客户端断线后继续；调用方可用幂等键重试，并在授权范围内查看状态、事件、产物和用量。

[安装](#install) · [快速上手](#quickstart) · [架构](#架构) · [命令参考](#命令参考)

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

安装 Go 1.23 或更新版本及 make（macOS 可通过 Xcode Command Line Tools 获取 make）。下载项目源码并进入包含 Makefile 的目录，运行以下命令。Linux 主机如需托管系统服务，还需要 systemd 和 OpenSSH。

```sh
make install PREFIX="$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
agenux --help
```

这会把程序安装到 `~/.local/bin`。最后一条命令应显示用法和子命令。把 PATH 设置加入 shell 配置，即可在新终端中使用。

<a id="quickstart"></a>

## 快速上手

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
agenux --instance NAME session attach ID
```

使用 `agenux session new --exclusive` 或 `janus connect DEVICE --exclusive` 创建独占会话。其他已授权连接可以观测运行中的终端、读取历史；只有创建连接可以输入、获取控制权或停止会话。创建连接断开后，运行中的终端仍受保护，直到进程退出。Super Agent 可在 `initialize` 响应中确认 `terminalMultiplex.exclusiveSession`，再通过同一条 A2X 连接调用 `session.open` 并传入 `{"exclusive":true}`。

## 架构

Agenux 在 Agent 所在的主机上实现 [Agent-to-Execution（A2X）协议](https://github.com/leo1394/A2X)。需要操作原生终端或委派任务时，使用 **OpenSSH + A2X**。应用内对话与工具调用使用 **HTTPS + OAuth**，用户无需服务器账号。

![应用通过 Host SDK 共享工具并审批调用。HTTPS 网关将会话和工具请求送到 Agenux Core，将授权请求送到 Agenux Console。](assets/architecture-zh-CN.svg)

[查看 Mermaid 源图](assets/architecture-zh-CN.mmd)

**统一授权层**在各入口完成身份验证后，按访问主体、目标实例、资源归属、操作和有效期决定是否放行。个人 SSH 会话可按配置使用登录账号。委派任务必须持有有效授权，只能使用授权指定的执行配置。OAuth 用户只能访问获准的会话与附件。Console 按应用限定内置工具权限和扩展允许清单。共享工具还需本机许可。

**共用 Agent Runtime** 按实例名选择程序。HTTPS 应用必须通过服务端配置指定 `Runtime.Instance`。设为 `codex-main` 后，Janus CLI 和应用使用同一份 Codex CLI。升级或回滚一次即可，新终端和下一轮应用请求使用同一激活版本。已运行的进程和已锁定版本的委派任务继续使用原版本。各入口分别管理凭据、权限和会话历史。详见[运行时配置](AGENT-ADAPTERS.md#shared-agent-runtime)。

**持久化存储** 保存会话记录、任务上下文、执行事件、产物和私有附件。个人会话按用户隔离，委派任务上下文按授权隔离，应用会话按租户、应用和用户身份隔离。私有附件仅限所属会话访问。`tasks.submit` 保存每次提交的任务输入和调度信息。通过 A2A 消息延续同一需求时，在同一 `grantId` 下复用 `contextId`，Agenux 会按长度限制带入最近最多八个任务的历史。原生终端进程退出后能否恢复对话，取决于对应 CLI 的恢复能力。

### Agenux Core 的八项职责

| 模块 | 职责 |
| --- | --- |
| **Transport**（传输层） | **OpenSSH / A2X** 负责实例发现、连接管理和重连。**HTTPS / OAuth / DPoP** 接收访问令牌与设备密钥持有证明，提供消息、附件和 SSE 事件流 |
| **身份与生命周期管理** | 映射身份，按需验证 MFA，统一校验访问权限。管理实例绑定、会话生命周期、终端独占控制、委派任务及消息去重与配额 |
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

### 应用接入与 OAuth

应用只需配置一个 HTTPS 服务地址。HTTPS 网关（反向代理）按路径将请求转给两个独立服务。

| 路径 | 服务与职责 |
| --- | --- |
| `/oauth/*` | **Agenux Console** 处理匿名授权或登录，签发、刷新和撤销 OAuth 令牌，记录审计事件并执行封禁策略 |
| `/v1/capabilities` | 返回当前调用者可用的输入格式、权限与限额 |
| `/v1/sessions` 及其子路径 | Agenux 资源服务验证令牌、DPoP 设备密钥持有证明和权限范围，管理会话、消息、私有附件、工具调用与 SSE 事件流 |

Agenux 在本地校验 DPoP 签名及请求绑定，每份证明通过一次私有调用交给 Agenux Console 校验令牌、设备公钥绑定并判定是否重放。只有 Console 连接 Redis。SSE 长连接通过令牌内省复核授权，不重复消费证明。

升级时先更新 Console。从 Agenux 资源服务配置移除 `RedisSocket`、`RedisUser` 和 `RedisPassword`，保留私有连接设置。所有旧版 HTTPS 资源进程停止接收请求并处理完已有请求后，至少等待 66 秒再向新版转发流量，避免切换存储期间重复接受同一份证明。

应用 ID 标识接入应用，用户身份来自授权令牌。服务端按令牌签发方、租户、应用、用户及目标资源隔离会话，每轮只加载当前会话的上下文。该入口不开放 SSH 终端、服务端个人工作区或委派任务。

**从一个业务动作接入。** 在上传页添加“解释失败”按钮。应用关闭内置 MCP，通过扩展清单仅共享 `upload_summary`，Console 为该应用允许同名工具。用户确认后，工具读取当前任务的错误摘要。Agent 给出建议，应用将结果显示在原页面。重试上传需要另外开放并授权写操作。

**能力边界。** 当前 HTTPS 工具调用由托管 Codex 的受限网关支持。应用先检查 `/v1/capabilities` 的 `client_tools`，再随本轮消息发送工具目录。SSE 只通知有待领取的调用，原绑定设备领取、审批并回传结果。内置工具组和扩展清单可独立使用。启用内置组后，文件修改作用于选定工作区，Shell 在临时副本中运行。

**多媒体输入按需启用。** 应用默认使用文本对话。应用配置、令牌权限与运行时均支持附件时，先将文件上传到当前会话，再在消息中引用附件 ID。每轮只向模型发送本次明确引用的附件，Pi、OpenCode 和 Codex CLI 均可配置为接收文本文件、JSON、PNG、JPEG、PDF 和 WAV。其余 CLI 接收文本和 JSON，图片可显式启用 OCR，PDF 和 WAV 可先提取文本或转写。通过 `input_modes` 可区分原生输入、文本提取、OCR 和语音转写。回复仍为文本。详见[支持的格式和限额](AGENT-ADAPTERS.md#application-attachments)。

<details>
<summary>早期 OpenSSH / A2X 架构图</summary>

![早期 Agenux 与 Janus Confidential CLI 架构](assets/architecture-zh-CN.png)

</details>

<!--
```mermaid
flowchart TD
    CLI["Janus Confidential CLI"] --&gt; Local["Janus Confidential 本机连接服务"]
    Super["Super Agent"] --&gt; Local
    Local --&gt; Bind["识别用户身份或委派"]
    Local --&gt; Conn["持有 SSH 主连接及通过 MFA 的 A2X 会话"]
    Bind --&gt; Agenux["Agenux(A2X)服务"]
    Conn --&gt; Agenux
    Agenux --&gt; Auth["身份验证（MFA）与授权"]
    Agenux --&gt; Task["A2A 任务服务"]
    Agenux --&gt; Terminal["原生终端服务"]
    Task --&gt; Pi["Pi"]
    Task --&gt; OpenCode["OpenCode"]
    Task --&gt; Codex["Codex CLI"]
    Task --&gt; Claude["Claude Code"]
    Task -.-> Adapter["后续适配器"]
```
-->

## 命令参考

除 `instances` 和 `consumer serve` 外，统一使用 `agenux [--instance NAME] COMMAND`。

省略 `--instance` 时操作 `default` 实例。

| 命令 | 作用 |
| --- | --- |
| `agenux instances [--json]` | 列出已注册实例，包括已停止的实例 |
| `agenux runtime install [-r FILE]` | 按清单安装 Agent 依赖并注册 skills，默认安装最新版 Pi |
| `agenux runtime install --agent TYPE --dest PATH [--version VERSION]` | 将非 Pi 运行时安装到新的绝对路径。注册系统实例时指定该程序 |
| `agenux runtime status` | 查看自动升级开关、当前版本、上一版本及使用中的版本 |
| `agenux runtime auto on\|off` | 启用或暂停当前系统实例的自动升级 |
| `agenux runtime upgrade [--check] [--version VERSION] [-r FILE]` | 立即检查并升级，`--check` 仅验证，`-r` 仅适用于 Pi |
| `agenux runtime rollback` | 后续启动使用上一个运行时版本 |
| `agenux agent [-- ARGS...]` | 打开当前实例的原生 Agent，配置提供商或登录 |
| `agenux service start [--type subsystem\|stdio] [--agent TYPE] [--mfa]` | 启动已注册服务并启用开机启动；带参数注册或更新仅适用于旧版 |
| `agenux service stop` | 临时停止，保留开机启动设置 |
| `agenux service stop --forever` | 停止并关闭开机启动 |
| `agenux service restart` | 按已保存配置重启，保留 MFA 设置和密钥 |
| `agenux service status` | 查看运行状态、Agent 类型、传输方式、开机启动及 MFA 设置 |
| `agenux service logs [--follow]` | 查看日志，`--follow` 持续跟踪 |
| `agenux service uninstall` | 旧版：移除服务及其 SSH 注册，保留数据 |
| `agenux mfa enroll` | 注册并验证 MFA，保留已有密钥 |
| `agenux mfa status` | 查看 MFA 注册和启用状态，隐藏密钥 |
| `agenux mfa rotate` | 确认并验证后更换 MFA 密钥 |
| `agenux consumer serve --config FILE` | 启动消费应用 HTTPS 对话服务。登录、发令牌、刷新和撤销由独立 OAuth 授权服务负责。 |
| `agenux version` / `agenux --version` | 显示 CLI 版本、发布日期及项目地址 |
| `agenux upgrade` | 通过所属 Homebrew Formula 或 Linux 独立安装器升级 CLI |
| `agenux help` | 显示 CLI 帮助 |

**系统实例默认自动升级**。部署新版 Agenux 服务和执行器后，服务启动约一分钟后首次检查，此后每六小时检查一次。仅在校验和兼容性探测通过后切换版本。正在运行的终端、已绑定的任务继续使用原版本。语义化版本跨主版本升级需离线迁移。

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

原验收环境使用 Bun 1.4.3（Darwin arm64）。旧部署可用 `service start --bun PATH` 保存 Bun 路径。认证完成后，`agent.info` 返回执行环境和能力，`agent.status` 返回活动轮次和终端数。A2A v0.3 的 `message/send` 接收文本和可选的 `contextId`，Pi 提供用量时响应包含主模型用量。旧 HTTP 监听器与 bearer token 已停用，仍在运行的旧服务会保留监听器直至迁移。传输回归测试使用 `tests/provider-fixture.mjs` 产生确定性响应并验证 Pi 工具调用。

### 交互终端与 MFA

Janus 转发终端字节和窗口大小，服务端 Pi 在 PTY 中绘制编辑器、补全菜单和 Markdown。显示效果取决于字体、颜色、Pi 版本和扩展。共享工具仍经 A2X 回调客户端。

需要密码和第二因素时，在 OpenSSH 中启用密码认证。即使复用 SSH master，每条新 A2X 连接仍独立执行已启用的 MFA。在私有终端运行以下旧版服务配置命令，登记时先绑定密钥并输入验证码。

```sh
sudo agenux mfa enroll
sudo agenux service start --subsystem --mfa
sudo agenux service restart
```

`mfa enroll` 保留已有密钥，`mfa rotate` 在确认并验证新认证器后替换密钥。状态目录权限为 0700，密钥为 0400。旧版启动配置可更改并保存 MFA 设置；已注册服务的日常启动和重启沿用保存的设置。SSH shell 的访问由 OpenSSH 管理。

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

</details>

## 开源协议

[Apache License 2.0](LICENSE)
