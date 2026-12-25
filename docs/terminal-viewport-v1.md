# Agenux × Janus · Agent 终端视口 v1

Agenux 1.0.13 新增终端视口协议。客户端和服务端协商启用，Agenux 1.0.12 及更早版本沿用原有回放方式。

## 连接后如何使用

两端支持时，`janus connect DEVICE_ID` 选择 Agent 会话后自动进入本机备用屏。上滚、Page Up 和 Page Down 浏览，End 回到实时画面。浏览时固定阅读位置，暂停发送普通输入和粘贴。默认 `--mouse auto` 在本地处理滚轮。按 Ctrl-] 再按 m 可切换到 local 选择文本、agent 鼠标透传，再回到 auto。不同终端对触控板和宿主滚动条的处理需要实机验证。普通 SSH、非交互输出以及 Agenux 本地 attach 保持原路径。

每个客户端独立浏览。远端控制权由现有角色和 epoch 决定。观察者不改变 PTY 尺寸，接管须显式请求。翻至最早的终端行时，Janus 按能力加载 `session.history`，在独立区域显示原生消息。Pi、OpenCode 沿用已有适配器。Codex CLI 的 `thread/read` 当前只核验绑定，使用 `includeTurns=false`，本版仅支持运行期间保留的终端行。后续须在现有隔离执行器内验证线程 ID、工作目录、消息大小与分页，不能直接扫描用户的历史文件。

### 断开连接与退出 Agent

在支持多路复用的 Janus 会话里，按 `Ctrl+]`，松开后按小写 `q`，即可断开当前连接。实时画面和历史浏览都支持这个操作，无需等待 Agent 完成启动。托管会话中的 Agent 可以继续运行。

要退出 Pi 本身，先按 `End` 回到实时画面并确认有控制权。Pi 1.9.0 在输入框为空时按 `Ctrl+D` 退出。单按 `Ctrl+C` 会清空输入，间隔小于 500 毫秒连按两次才会退出。历史浏览期间这些按键不会发给 Pi。

## 两端分工与状态

- Agenux 的 [Managed](../internal/execution/managed.go) 在读取 PTY 前为每次运行初始化 [VT 状态](../internal/terminal/viewport.go)，无人连接时继续解析。主屏滚出的物理行进入历史。全屏应用在备用屏的重绘不会被追加成重复对话。resize 重新布局当前网格，已经归档的物理行保持原始宽度和编号。
- [核心服务](../internal/core/terminals.go) 使用现有 A2X 连接、授权主体、所选会话、绑定任务、attachment 和 runId 校验读取。独占会话观察者仅有原有只读权限。撤权沿用连接监控和 detach，解绑后旧身份不能继续读取。断线保留仍在运行的 PTY，退出即释放视口。退出与末帧请求竞争时，以 exit 为准。服务重启、运行结束后只能重读适配器保存的原生历史。
- Janus 客户端通过 `internal/a2x/viewport.go`、`pkg/cli/agent_viewport.go` 等模块在本地生成显示控制序列，校验数字 SGR，按字素裁切，维护独立滚动位置和退出恢复。默认缓存至多 20,000 行或 8 MiB，距顶 50 行预取。
- 借鉴 [Rex 的终端引擎](https://www.superlogical.com/rex) 与[按终端限制历史的做法](https://www.superlogical.com/rex/docs/reference/cli)。A2X 协议和存储为独立实现。当前未启用历史压缩、全文搜索、图像和远端剪贴板。运行正文只保留在内存中，测试样例只含合成数据。

## A2X 约定

1. `initialize` 宣告 `terminalMultiplex.viewportVersion=1`。认证后检查 `agent.info` 中的 `capabilities.terminalMultiplex.viewportVersion` 和两个新增方法。先订阅通知再发 `terminal.open`，传 `mode`、尺寸和 `viewportVersion=1`，不带非零回放游标。只在返回同版本时启用。订阅与运行状态变更串行化，首屏走单独请求，覆盖 open 响应之前的变更。
2. 新模式以 `terminal.changed` 替代 `terminal.data`。每个队列最多积压一个实时失效提示，保留最高 seq。客户端最多一个快照请求在途，Janus 限速 30 Hz，空闲 3 秒校准。收到更高 seq 再拉取，重复或乱序的提示可丢弃。ready、control、resize、input、detach、exit 沿用原契约。
3. `terminal.snapshot` 在一次加锁内捕获画面和 seq。全量含所有零基行，差量按索引替换整行，空字符串清行。每行从默认样式开始。响应同时携带尺寸、光标位置与可见性、活动屏、括号粘贴、应用光标模式和历史范围。按运行共享最近一次快照缓存。只有客户端的 `afterSeq` 命中缓存并且几何与活动屏一致才返回差量。旧基线回全量，未来游标报错。客户端检查 runId 和 baseSeq，失配丢弃并重新拉全量。无需把 VT 字节拼到快照后重放。
4. `terminal.scrollback` 以运行内从 1 开始的行号分页。保留区间为 `[firstLine,nextLine)`，空历史初始两者均为 1。before 为排他上界，省略则从尾部开始，返回从旧到新，下一页用本页首行编号。hasMore 指仍有更早的保留行。truncated 表示发生过丢弃，truncatedReason 记录最近的原因，取值为 `cleared`、`row-limit`、`byte-limit` 或 `process-limit`。原生消息游标独立，禁止跨运行拼接。
5. 所有读取都带 sessionId、attachmentId、runId。下例省略 JSON-RPC 外层，按顺序给出变化提示、差量请求与滚动请求。完整双向样例由下文测试生成。

```json
{"sessionId":"s","attachmentId":"a","runId":"r","seq":58}
{"sessionId":"s","attachmentId":"a","runId":"r","afterSeq":53}
{"sessionId":"s","attachmentId":"a","runId":"r","before":201,"limit":100}
```

### 预算与回退

| 项目 | v1 行为 |
|---|---|
| 原始回放 | 保留旧客户端默认 512 KiB 环形回放。新模式不发送原始回放 |
| 历史缓存 | 每次运行 100,000 行或 64 MiB，进程合计 128 MiB。按 UTF-8 字节加每行 32 字节估算，独立于 VT 网格、解析器、队列、快照和原始回放。总量紧张时先淘汰本运行旧行，无空间时可跳过新行 |
| A2X | 每帧 1 MiB。历史默认 100、上限 200 行，行数组编码预算 512 KiB。屏幕上限 400×160，超长样式先退为文本，极端字素可替换以保证单帧 |
| 输入 | 仅当前视口控制端允许有限的设备状态、光标位置与主设备属性应答。每次处理最多 1 KiB，不透传任意模拟器输入 |
| 兼容 | 旧客户端、旧服务、初始超限窗口、TERM=dumb 回到原始流。视口运行中由客户端约束窗口尺寸。超过限制的 legacy resize 在有视口连接时拒绝 |
| 回退 | 客户端设置 `JANUS_DISABLE_VIEWPORT=1` 后重新连接。服务端在 Agenux 服务进程环境设置 `AGENUX_DISABLE_VIEWPORT=1` 后启动会停止宣告和创建视口。生产变更另行安排 |

## 引擎选择与测量

在 Apple M3、macOS arm64、Go 1.26.5 上对照了 CVT v1.1.0（Apache-2.0）和 libghostty Go 绑定 `cb560b30038f`（MIT，原生源码 `eab9d18bcf61cf4899616fdc6ece62db7914f26d`，Zig 0.17.0）。对照版本不同于交接文档中 Rex 包内的 `5bbe1d0d0990`。两个引擎都通过了逐字节中文、Emoji、软换行、ANSI、备用屏重绘、主屏恢复与 resize 用例。

| 本机合成样本 | 测量值 |
|---|---|
| 引擎写入，80×24，每批 100 行带色中文与英文 | CVT 56.37 MB/s，libghostty 292.99 MB/s |
| Agenux 含解析、历史和原始回放的同批写入 | 80×24 约 25.86 MB/s，160×24 约 35.01 MB/s |
| 120×36，已写入 2,000 行，服务端生成未缓存全屏 | 约 70 µs/次 |
| 同上，读取 100 行 | 约 13 µs/次 |
| 8 个 120×36 运行各写入 20,000 行，独立测试进程 | 峰值 RSS 66,453,504 字节 |

这些是开发机单次取样。首屏和分页时间不含网络、传输层封装及客户端绘制。Go 分配统计无法覆盖原生堆。两个引擎的历史表示与容量策略不同，吞吐量只用于选型。libghostty 写入明显更快，但当前绑定需要 CGO、Zig 和原生库，Linux 发布要求 `CGO_ENABLED=0`。v1 采用纯 Go CVT，利用 Scrollback sink 与单元格读取生成增量，源码构建最低 Go 版本由 1.23 提高到 1.26。后续如替换引擎，须补齐原生内存回收、跨架构库和 Homebrew bottle 验证。

### 可重复验证

在 Agenux 仓库根目录运行。跨仓用例要求相邻的可信 Janus 工作树，通过 Go overlay 编译临时客户端，使用临时 Unix socket、测试账户和 `/bin/cat` PTY，无需真实设备、凭据或网络会话。

```sh
export AGENUX_JANUS_SOURCE="$PWD/../homebrew-janus"
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go mod verify
go mod tidy -diff
go test -run '^$' -bench Viewport -benchtime=300ms -benchmem ./internal/terminal
tmp=$(mktemp -d)
go test -c -o "$tmp/term.test" ./internal/terminal
/usr/bin/time -l "$tmp/term.test" -test.run ViewportParallelRuns
AGENUX_VIEWPORT_FIXTURE="$tmp/sample.json" go test -count=1 -run ViewportSnapshotAndHistory ./internal/terminal
(cd "$AGENUX_JANUS_SOURCE" && JANUS_VIEWPORT_FIXTURE="$tmp/sample.json" go test -race -count=1 -run Viewport ./internal/a2x ./pkg/cli)
```

可选引擎对照需先在独立目录准备上表固定提交的 Ghostty 源码并将 Zig 0.17.0 放入 PATH。`GHOSTTY_SRC` 指向该源码根目录。临时 modfile 避免向产品加入原生依赖。

```sh
(cd "$GHOSTTY_SRC" && zig build -Demit-lib-vt -Demit-xcframework=false -Doptimize=ReleaseFast -j4)
export PKG_CONFIG_PATH="$GHOSTTY_SRC/zig-out/lib/pkgconfig"
tmp=$(mktemp -d)
cp go.mod "$tmp/probe.mod"
cp go.sum "$tmp/probe.sum"
go mod edit -modfile="$tmp/probe.mod" -require=go.mitchellh.com/libghostty@v0.0.0-20261210190507-cb560b30038f
go mod download -modfile="$tmp/probe.mod" go.mitchellh.com/libghostty
CGO_ENABLED=1 go test -modfile="$tmp/probe.mod" -v -count=1 -bench Engines -benchmem -benchtime=400ms internal/terminal/testdata/engines_test.go
```

### 自动化验证范围

- 服务端已通过全量、race、vet、依赖校验。四个程序在 darwin/arm64、darwin/amd64、linux/amd64、linux/arm64 均通过无 CGO 编译。开发构建已在 darwin/arm64 与 linux/amd64 上运行。
- [状态机测试](../internal/terminal/viewport_test.go) 覆盖断线后持续写入 760,000 字节、回读首行、旧回放缺口、逐字节与连续运行对照、过期基线、切屏、清历史、尺寸上限和预算回收。慢连接测试合并 1,000 次更新，保留最新提示。
- [A2X 联测](../internal/core/viewport_test.go) 覆盖独占观察、伪造绑定、失效游标、解绑和关闭开关。两个真实 Janus A2X 客户端使用同一合成运行，验证不同本地尺寸、跨页顺序与显式控制权切换。Janus 侧另有合成终端、旧版回退、断开与 SIGTERM 恢复测试。

## Builder 实机验收记录 · 2026-12-25

Builder 使用 Linux x86_64 开发构建。通过 Janus 的 SSH 设备适配器进入独立用户目录，运行同一工作树编译的 Agenux Core 与 Janus 终端代码。临时 Unix socket、测试身份、隔离 HOME 和合成消息只用于本轮验收。没有切换正式 A2X 服务、读取生产会话或验证正式设备选择与 MFA 流程。

| 场景 | 结果 |
|---|---|
| Rex 1.0.1 | 断开期间生成 10,000 行，旧回放出现缺口。重新连接同一运行，Page Up 可回到第 1 行。新增输出后仍在第 1 行，End 恢复实时画面。退出后本机标记可见，termios 与进入前一致 |
| Pi 1.9.0 | 实际 CLI 运行在隔离环境。测试日志包含 125 条合成消息，通过原生日志读取器分页至第 1 条 |
| OpenCode 1.19.6 | 实际 CLI 能进入和离开历史模式。历史接口使用隔离的 HTTP 测试响应与真实适配器，125 条合成消息分页至第 1 条。真实项目的历史后端仍待验证 |
| Codex CLI 0.177.4 | 登录前界面可进入滚动模式并恢复终端。未登录或测试已有线程 |
| 异常与权限 | Builder 上 17 项服务端与 8 项客户端专项回归通过，含撤权、只读、接管、滚轮突发和降级 |

本轮修复了两处 Janus 问题。协商视口后跳过原始回放的缺口提示，保留旧版缺口检测。对宿主模式查询的迟到回复进行识别，避免混入首条输入。测试注入 10、450、1500 毫秒延迟和分片，首条命令与终端恢复均通过。进入首屏前的按键不计入翻页验收，确认出现历史状态条后再按 End。

下面的清单保留全部发布前检查项。Terminal、iTerm2、Ghostty 的实机交互、实际触控板手势和正式设备连接仍待人工核验。终端模拟器内部滚动条由宿主管理，需单独记录其行为。

## 最终实机验收清单

在隔离测试环境使用两端匹配的开发构建。每轮记录终端、Agent、系统和通过项，不记录会话正文。统一留到自动化通过后进行。

1. 在 Terminal、iTerm2、Ghostty、Rex 的本机 Shell 各打印唯一标记，再用 `janus connect DEVICE_ID` 选择历史会话。用滚轮、触控板、Page Up 上翻，确保视口内没有本机标记，验证选择、粘贴和 End。
2. 让测试 Agent 产生带编号、超过 512 KiB 的输出，断开后继续输出。重连同一运行，检查未淘汰的早期行、翻页边界、新输出不抢位置，回到底部再输入。Pi 和 OpenCode 另检查全屏重绘、原生对话分界和翻页。Codex CLI 检查保留的 PTY 历史。
3. 两端同时查看，分别滚动、缩放、显式切换控制权，验证独占观察与撤权。断网、正常退出及可捕获信号后检查原标记、光标、输入和粘贴。验证普通 SSH 不受影响。
4. 发布前单独验证旧版组合、两端开关回退、受限带宽、长时间高并发内存及 Homebrew bottle 安装和回滚。
