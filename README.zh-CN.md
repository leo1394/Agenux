# Agenux

[English](README.md) · [简体中文](README.zh-CN.md)

Agenux 是 [Agent-to-Execution（A2X）协议](https://github.com/leo1394/A2X) 的 Go 实现。它让你通过 SSH 连接到运行 Agent 的主机，从 Janus 或本地 CLI 创建会话、恢复历史和管理任务。

- **安全连接与实例发现。** 通过 SSH 登录，按实例要求完成 MFA。客户端发现当前用户可访问的实例：只有一个时自动选择，有多个时由调用方选择。指定实例后不会回退到其他实例，重连时校验原绑定。
- **用户身份隔离。** Agenux 根据可信连接识别用户，按身份限制项目、会话、终端和任务的 API 访问。该隔离可与共享的操作系统账号或模型凭据并存。
- **跨设备观测、接管与恢复。** 多台设备可同时查看同一托管终端，获授权的设备可申请输入控制权。断线后可重新附着到仍在运行的进程；进程退出后，可从已保存的会话历史继续工作。
- **多模型与适配器。** 在 Pi 等运行时中选择提供商和模型。客户端按适配器声明的能力分别启用原生终端、结构化消息、本地工具和委派任务。
- **在远端使用本地工具。** 你可以通过 Janus 为当前连接共享指定工具。远端 Agent 请求调用时，客户端逐次核对工具名和会话。
- **委派与持久任务。** 使用可过期、可撤销的授权委派任务。已接受的持久任务可在客户端断线后继续；调用方可用幂等键重试，并在授权范围内查看状态、事件、产物和用量。

[安装](#install) · [快速上手](#quickstart) · [命令参考](#命令参考)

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

Agenux 是 [Agent-to-Execution（A2X）协议](https://github.com/leo1394/A2X) 的服务端实现，运行在 Agent 所在的主机上。

[Janus Confidential CLI](https://github.com/leo1394/homebrew-janus) 用于管理 SSH 连接和远程 AI Agent。它通过 SSH 使用 A2X 协议，在 Agenux 主机上创建或恢复会话。

### 端到端设计

A2X 在已认证的 SSH 通道上逐行传输 JSON-RPC 2.0。客户端先调用 `initialize`，按需完成 MFA，再用 `agent.info` 确认实例身份。握手中的 `principal-v1` 声明标识按用户隔离的 API 访问约定；客户端结合 `capabilities` 和 `methods` 判断可用操作。

Janus 本机连接服务接收来自 CLI 和 Super Agent 的请求，识别用户身份或委派。

![Agenux 与 Janus Confidential CLI 架构](assets/architecture-zh-CN.png)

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

除 `instances` 外，统一使用 `agenux [--instance NAME] COMMAND`。

省略 `--instance` 时操作 `default` 实例。

| 命令 | 作用 |
| --- | --- |
| `agenux instances [--json]` | 列出已注册实例，包括已停止的实例 |
| `agenux runtime install [-r FILE]` | 按清单安装 Agent 依赖并注册 skills，默认安装最新版 Pi |
| `agenux runtime status` | 查看托管 Pi 或 OpenCode 的当前版本、上一版本及正在使用的版本 |
| `agenux runtime upgrade [--check] [--version X.Y.Z] [-r FILE]` | 为指定实例暂存并验证 Pi 或 OpenCode 稳定版；`--check` 仅验证 |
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
| `agenux version` / `agenux --version` | 显示 CLI 版本、发布日期及项目地址 |
| `agenux upgrade` | 通过所属 Homebrew Formula 或 Linux 独立安装器升级 CLI |
| `agenux help` | 显示 CLI 帮助 |

托管运行时命令需要管理员权限，例如 `sudo agenux --instance NAME runtime upgrade --version 1.9.0`。命令自动识别实例的 Agent。OpenCode 可指定版本或使用最新稳定版，`-r FILE` 适用于 Pi。重连仍在运行的终端会继续使用原版本。新进程使用激活版本，已派发任务重试时沿用首次执行的版本。执行器保留旧版本，供回滚使用。跨运行时主版本升级需要离线迁移。首次使用此功能前，请先部署包含此功能的 Agenux 服务和执行器。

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

Pi 报告通过 A2A Part 的 `mediaType` 和 base64 `raw` 接收附件。PNG 需要支持视觉的提供商。文本 PDF 需要在服务启动时能从 PATH 找到 Poppler 的 `pdftotext`，此时 Agent Card 会声明 PDF 能力。每份 PDF 最多提取前 16 页和 64 KiB 文本，扫描件须预先 OCR。单条消息的编码附件合计最多 349,528 字节，每个解码附件最多 256 KiB，每张 PNG 最多 1,600 万像素。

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
