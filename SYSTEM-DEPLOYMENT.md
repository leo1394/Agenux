# Linux 系统部署与验收

适用于支持 `install.sh --system` 和 `agenux instance create` 的发行包。v1.0.3 可升级到支持这些命令的版本。已有设备请直接使用 `agenux upgrade`，保留自己的账号、注册、网关、数据库和服务管理器。

## 1. 首次安装

在采用 systemd 的 Ubuntu amd64 或 arm64 主机上，以有 sudo 权限的普通账号操作。选用所需的依赖。

```sh
sudo apt-get install ca-certificates curl python3 iproute2 util-linux passwd
# 需要 A2X 时
sudo apt-get install openssh-server acl
# 需要 HTTPS 时
sudo apt-get install bubblewrap

# 从目标发行版取对应的 install.sh，核对后运行
sudo bash install.sh --system
```

系统安装器校验发行包，在 `/usr/local/lib/agenux` 中安装版本目录，创建共享入口 `/usr/local/bin/agenux`，并执行 `agenux init`。可重复运行 `agenux init` 补齐缺失的网关模板。若用户目录下另有同名程序，以下操作请使用绝对路径 `/usr/local/bin/agenux`。

## 2. 选择接入方式

同一个实例只执行一次创建命令。实例名用小写字母开头，最多 32 个字符，可包含数字和连字符。

| 目标 | 创建实例 | 后续操作 |
| --- | --- | --- |
| A2X | `sudo agenux instance create default --agent pi` | 完成 MFA 和 Agent 登录 |
| A2X 和 HTTPS | `sudo agenux instance create codex-main --agent codex` | 完成 MFA 和 Agent 登录，再按第 3 步启用 HTTPS |
| 仅 HTTPS | `sudo agenux instance create codex-main --agent codex --https-only` | 直接进入第 3 步。只发布运行时，无 SSH 子系统、登录授权和 MFA |

Codex 默认由运行时安装器下载。Pi 需要受信任的 Bun，默认路径为 `/usr/local/bin/bun`，Pi 包以非特权账号安装。离线部署可传 `--executable /绝对路径` 指定已经安装的 Codex 或 Bun。Pi 还可传 `--pi-entry /opt/pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js`。程序和上级目录必须归 root 所有，禁止其他用户写入，使用真实路径。

A2X 要求已配置 OpenSSH 服务和 `sshd_config.d` 的 Include。默认绑定调用 sudo 的账号，也可用 `--user LOGIN` 指定已加入 `sudo` 或 `agenux-access` 的普通登录账号。在私有交互终端绑定验证器并输入动态码。实例使用独立的控制和执行账号。登录厂商账号时由绑定的管理员执行以下命令。

```sh
sudo agenux --instance codex-main agent
```

默认实例的 SSH 子系统是 `agenux`，命名实例为 `agenux-实例名`。发现入口是 `agenux-discover`。重复创建已有实例或遇到同名 unit 时，CLI 会停止并保留原配置。

## 3. 启用 HTTPS

先准备独立部署的 Agenux Console、Redis 和 TLS 反向代理。使用 `sudoedit /etc/agenux/gateway.json` 填写模板。文件归 root 所有，权限 0600。以下示例中的空 Secret 必须替换为 Console 中该 Audience 对应的 ResourceSecrets 值，至少 32 个字符。

```json
{
  "Origin": "https://ai.example.com",
  "Listen": "127.0.0.1:19462",
  "Audience": "agenux",
  "IntrospectionSocket": "/run/agenux-console/introspect.sock",
  "Secret": ""
}
```

Issuer 默认为 Origin。使用远端 Console 时，将 `IntrospectionSocket` 替换为以 `/oauth/introspect` 结尾的私有 HTTPS 地址字段 `IntrospectionURL`。本地套接字需要 Consumer 有连接权限，使用专用低权限组时可传 `--socket-group 组名`。保留 Console 私有接口的访问限制。

Codex 还需在 `/etc/agenux/auth.json` 准备独立的有效厂商凭据文件，归 root 所有，权限 0600。可用 `--auth-file` 指定其他受保护的绝对路径。请勿把密钥放入命令行、仓库或日志。

```sh
sudo agenux https enable --instance codex-main --replicas 2 --max-concurrent 2 --tags coding,tools
```

Pi 需要显式传入 `--model 模型ID`，仅支持能在独立应用沙箱内使用的模型。Pi 不读取 Codex 的 `auth.json` 或 A2X 的个人登录状态。

默认一个副本，每副本两个并发槽位。Console 内应用的 AgentTags 需要与服务标签有交集。为多组 Consumer 分配不同的回环端口和配置文件，分别用 `--gateway /etc/agenux/文件名.json` 传入。由现有 TLS 代理将应用请求转发到相应的回环地址，并支持流式响应。

每次启用会创建独立的非登录账号、`agenux-consumer@实例名.service` 和 `/var/lib/agenux-host/https.实例名/`。服务使用该目录中的私有配置副本及 SQLite 状态。后续轮换凭据时要更新服务实际使用的副本，保持服务账号所有权和 0600 权限，然后重启对应 unit。修改输入模板不会覆盖已部署的副本。

## 4. 验收与维护

```sh
sudo agenux instances
sudo agenux --instance codex-main service status
agenux doctor
```

创建和启用命令均自动启动服务、配置开机启动并验收。需要统一启动已注册的实例和 CLI 创建的 Consumer 时才执行 `sudo agenux service start --all`。独立管理的旧 Consumer 沿用原来的 systemd 管理器。

- A2X 会检查登录身份、MFA、SSH 配置、实例发现和本机协议握手。
- HTTPS 会检查运行时绑定、Consumer 账号、Console 内省、沙箱启动、worker 副本、数据库和本地路由。若出现 Worker sandbox failed，请检查主机是否允许服务账号使用 bubblewrap 创建用户命名空间，包括 AppArmor 策略。CLI 不会放宽主机安全策略。
- 实例列表中的 `subsystem` 表示启用了 A2X，`https` 表示仅发布运行时。用 `doctor` 查看每个独立的 Consumer。上线前仍需从客户端验证公网 TLS、用户授权和真实模型响应。
- 常规部署失败时，CLI 撤回本次新增的账号、注册和服务。已成功的实例不会因随后启用 HTTPS 失败而删除。排查可用 `journalctl -u agenux-codex-main.service` 和 `journalctl -u agenux-consumer@codex-main.service`。

升级前排空会话、流量和任务，运行 `agenux upgrade`，之后再运行 `agenux doctor`。程序升级使用共享入口，并校验运行中的 Consumer 配置、进程和数据库标识。厂商 Agent 的版本管理仍由 `agenux --instance NAME runtime` 命令负责。
