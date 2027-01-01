<div align="center">

<img src="desktop/src-tauri/icons/128x128@2x.png" width="96" alt="">

# TokenDot

### 给 coding agents 拍张 X 光

[![版本](https://img.shields.io/github/v/release/710leo/tokendot?include_prereleases&label=release&color=141413)](https://github.com/710leo/tokendot/releases) [![测试](https://img.shields.io/github/actions/workflow/status/710leo/tokendot/test.yml?branch=main&label=test)](https://github.com/710leo/tokendot/actions/workflows/test.yml) [![许可证](https://img.shields.io/badge/license-Apache--2.0-141413)](LICENSE) [![平台](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-141413)](#安装)

**[能看到什么](#能看到什么)** · **[支持的 coding agent](#支持的-coding-agent)** · **[安装](#安装)** · **[和同类工具的区别](#和同类工具的区别)** · **[你的数据](#你的数据)**

[English](README.md) | 简体中文 | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md)

</div>

1% 周额度能用多少 Token、哪个模型更抗用、这个周期是不是比上个周期少，TokenDot 按模型算给你看。Token 花在了哪里、哪个模型变慢了、哪里中断和报错，它也都记了下来。支持 Claude Code、Codex、Antigravity、Kimi Code、OpenCode 和 DeepSeek Harness，适合每天都在用它们的人，尤其是用订阅套餐的。

TokenDot 对 coding agent 无侵入：只读它们已经写在你电脑上的会话文件，不加代理、不装 hook、不包装命令，不需要 API Key，也不用注册账号。

![统计页的“1% 周额度能用多少”：每个模型每 1% 周额度的 Token 合计、不含缓存读、输出和费用，下面是按额度周期的走势](site/assets/shots/zh/limit-yield.webp)

<sub>截图和动图用的都是内置的样例数据。</sub>

▶ [观看 1 分钟介绍视频](https://tokendot.app/zh/#film)（有声音）。

TokenDot 是桌面应用，支持 macOS、Windows 和 Linux：

| 系统 | 界面 | 安装 |
| --- | --- | --- |
| macOS 12 及以上 | 菜单栏显示今天的 Token，另有托盘面板和主窗口 | [安装包](#macos) |
| Windows 10 及以上 | 系统托盘图标、托盘面板和主窗口 | [安装程序](#windows) |
| Linux | 主窗口和托盘菜单 | [AppImage](#linux) |

## 能看到什么

- **1% 周额度能用多少**：按模型算出 1% 周额度能用多少 Token、按 API 价格折算值多少钱，再按额度周期对比，就是最上面那张图。Codex 的额度记在会话文件里，装好就能看到以前的周期；Claude Code 要[先设置一步](#claude-code-额度)，从那时开始记。只算本机的用量，同一账号还在别的设备或网页版用的话，数字会偏低；经常混用模型时，可能凑不够样本。点右上角的 **分享** 可以把这张表做成图片，先勾选要放进图里的模型，再保存或复制。

- **套餐额度**：5 小时额度和周额度各用了多少，还有历史曲线可看。支持 Codex、Claude Code、Antigravity 里的 Gemini 和 Kimi Code，各自要不要设置见[支持的 coding agent](#支持的-coding-agent)。Codex 和 Gemini 有时会给所有用户提前重置额度（界面里叫“全局重置”），有预告或已经重置时，托盘面板会提示，方便你决定剩下的额度是省着用还是放开用。

- **用量和费用**：Token 都花在了哪里。可以按 coding agent、模型、项目和来源（人工对话、自动化、子代理）拆开看，费用按 API 价格估算。TokenDot 自己存一份历史，coding agent 的旧会话文件被清理以后，图表里的数据还在。

- **发现**：内置的规则会找出费 Token 或容易返工的用法，比如只读文件的回合也在用最贵的模型。每条发现都会列出相关的会话，之后几周持续跟踪一个指标，改了以后有没有效果，看走势就知道。

  ![发现页：空闲一段时间后重建提示缓存，以及只读回合用了最高档的模型](docs/images/findings.png)

- **会话**：一个会话里发生了什么。回合、请求和工具调用排在一条时间线上。提示和回复只在你打开会话时才从 coding agent 自己的文件里读，TokenDot 不保存。

- **洞察**（可选，默认关闭）：哪些做法在拖慢进度，可以怎么改。每条建议都附会话里的依据，下一期报告会回头检查有没有改善。报告由你选的 `claude` 或 `codex` 命令行来写，生成时最近 7 天会话的摘要会发给这个命令行的服务商，详见[你的数据](#你的数据)。

- **速度**：哪个模型变慢了，是从哪天开始的。回合耗时、模型请求耗时、工具调用耗时和首 Token 时间，都能看 P50 和 P90 的走势。

  ![速度分区：30 天内各模型的回合耗时 P50](docs/images/speed.png)

- **质量**：哪里出了问题。被打断的回合、API 错误和工具失败都有统计，每一项都能点进出问题的那个会话。

![30 秒演示：每天各模型的 Token、费用、各模型的回合耗时、中断和错误、一个会话里的回合和工具调用、发现，以及托盘面板](docs/images/demo-zh.gif)

## 托盘面板

<img src="docs/images/tray.png" width="300" align="right" alt="托盘面板：今天的 Token 和费用、按模型的 Token，以及 Codex 和 Claude Code 的额度">

点一下菜单栏或系统托盘里的 TokenDot，不用打开主窗口就能看到今天的情况：

- **今天的用量**：到现在为止的 Token 和估算费用，按模型拆开。
- **套餐额度**：每个 coding agent 的 5 小时额度和周额度各用了多少，还有多久重置。
- **全局重置**：Codex 或 Gemini 给所有用户重置额度，有预告或已经重置时，对应 coding agent 的名字旁边会出现提示，鼠标移上去可以看详情。

Claude Code 额度[需要设置一步](#claude-code-额度)，Kimi Code 额度默认关闭。Linux 没有托盘面板，点托盘图标会弹出菜单。

<br clear="right">

## 支持的 coding agent

TokenDot 读取下面这些目录。如果你改过某个 coding agent 的数据位置，设置对应的环境变量就行。最后一列是套餐额度的来源：

| Coding agent | 目录 | 环境变量 | 套餐额度 |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/projects/` | `CLAUDE_CONFIG_DIR` | [需要设置一步](#claude-code-额度) |
| Codex | `~/.codex/sessions/` | `CODEX_HOME` | 直接从会话文件里读 |
| Antigravity | `~/.gemini/antigravity-cli/conversations/`（命令行）和 `~/.gemini/antigravity/conversations/`（应用） | `AGY_HOME` | Gemini 的额度，通过本机安装的 `agy` 命令查询 |
| Kimi Code | `~/.kimi-code/sessions/` | `KIMI_CODE_HOME` | 默认关闭。在 **设置 → Kimi Code 额度** 里打开后，TokenDot 会用你 Kimi Code 的登录账号向 Kimi 查询 |
| OpenCode | `~/.local/share/opencode/opencode.db` | `XDG_DATA_HOME`, `OPENCODE_DB` | — |
| DeepSeek Harness | `~/.dsh/sessions/` | `DSH_HOME` | — |

只有套餐额度需要设置，其他数据都来自上面这些文件。

OpenCode 从 2.0 版开始支持。1.x 留下的会话，要等 OpenCode 2 启动过一次、把它们迁到新格式之后才能看到。

第一次启动时，TokenDot 会把磁盘上已有的会话文件读一遍，一般只要几秒。之后 coding agent 一写入新的会话，它就跟着读。

TokenDot 只读这些文件，不修改，也不装 hook。想让它支持别的 coding agent，可以到 [Discussions](https://github.com/710leo/tokendot/discussions) 提。

## 安装

[Releases](https://github.com/710leo/tokendot/releases) 页面的每个版本都有 macOS、Windows 和 Linux 的安装包，还附了一个 `SHA256SUMS` 文件，用来核对下载的文件是否完整。

### macOS

需要 macOS 12 或更高版本，Apple 芯片和 Intel 芯片都支持。

1. 从 [Releases](https://github.com/710leo/tokendot/releases) 下载 `TokenDot-<version>-universal.dmg`。应用已签名并通过 Apple 公证。
2. 打开安装包，把 TokenDot 拖进“应用程序”。
3. 打开 TokenDot，菜单栏会出现今天的 Token 数。左键点它打开托盘面板，右键点它可以选 **打开 TokenDot** 或 **退出**。

也可以用 [Homebrew](https://brew.sh) 安装，代替第 1、2 步：

```sh
brew install --cask 710leo/tap/tokendot
```

### Windows

需要 Windows 10 或更高版本，x64 和 ARM64 都支持。

1. 从 [Releases](https://github.com/710leo/tokendot/releases) 下载 `TokenDot-<version>-windows-x64-setup.exe`，ARM64 电脑下载 `TokenDot-<version>-windows-arm64-setup.exe`。
2. 运行安装程序。安装程序没有代码签名，Microsoft Defender SmartScreen 可能会提示“Windows 已保护你的电脑”，这时点 **更多信息**，再点 **仍要运行** 就可以。
3. 从开始菜单打开 TokenDot。左键点托盘图标打开托盘面板，右键点它可以选 **打开 TokenDot** 或 **退出**。

### Linux

Linux 版是 AppImage，分 x86_64 和 ARM64 两种。它是在 Ubuntu 22.04 上构建的，所以你的发行版不能比这更旧（glibc 要 2.35 及以上）。

1. 从 [Releases](https://github.com/710leo/tokendot/releases) 下载 `TokenDot-<version>-linux-x86_64.AppImage`，ARM64 下载 `TokenDot-<version>-linux-aarch64.AppImage`。
2. 用 `chmod +x` 加上可执行权限后直接运行。启动时要用到 `fusermount`，桌面系统一般都自带；如果提示找不到，装上 `fuse3` 包就行。

同一页面上还有两种架构的 `.deb` 和 `.rpm` 包，装好后 TokenDot 会出现在应用菜单里，用的是系统里的 WebKitGTK。Debian、Ubuntu 及其衍生版用 `sudo apt install ./TokenDot-<version>-linux-amd64.deb` 安装，Fedora 用 `sudo dnf install ./TokenDot-<version>-linux-x86_64.rpm`。

Linux 没有托盘面板，点击托盘图标会弹出菜单，里面有 **打开 TokenDot** 和 **退出**。

## 命令行和 Skill（开发版）

首次打开桌面版时，TokenDot 会自动准备好 `tokendot` 命令。保持应用运行，在终端执行 `tokendot usage --days 7 --json` 就能查看近 7 天的用量。终端找不到命令时，到 **设置 → 命令行和 Skill** 查看完整路径和 PATH 提示。

在发现或会话里点 **复制给 agent**，把问题粘贴给 Claude Code、Codex 或其他 coding agent。提示词里带有 TokenDot 数据目录下的 `skills/tokendot/SKILL.md` 路径。TokenDot 不会改动 agent 的配置。也可以运行 `tokendot guide` 阅读说明。agent 查到的内容，包括会话标题和提示词，会随对话发给它的服务商。

## Claude Code 额度

Claude Code 不把套餐额度写进会话文件，只把它传给你的状态栏命令：状态栏每次刷新时，这条命令会从标准输入收到一段 JSON，里面有 5 小时额度和周额度各用了多少、什么时候重置。只有用订阅账号登录才有这项数据，用 API Key 登录没有。

要让 TokenDot 读到这些数据，得让状态栏把这段 JSON 存成文件。最省事的办法是让 Claude Code 自己来改：把下面这段话发给它。

```text
帮我修改 Claude Code 的状态栏，让它同时把输入保存下来给 TokenDot 读取。
1. 在 ~/.claude/settings.json 里找到 statusLine 设置（如果设置了 CLAUDE_CONFIG_DIR 环境变量，就在 $CLAUDE_CONFIG_DIR/settings.json 里找）。
2. 如果还没有状态栏，新建 ~/.claude/statusline.sh：把标准输入保存到 /tmp/claude-statusline-last.json，再输出 "Claude Code"。给它加上执行权限，并设置 "statusLine": {"type": "command", "command": "~/.claude/statusline.sh"}。
3. 如果状态栏运行的是 shell 脚本，在脚本开头加上下面两行；脚本里已经用 input=$(cat) 读过标准输入的，只加第二行。脚本后面读取标准输入的地方要改成用 $input，因为标准输入只能读一次。
   input=$(cat)
   printf '%s' "$input" > /tmp/claude-statusline-last.json
4. 如果运行的是别的东西（一条命令、npx 包、其他语言的脚本），新建一个 shell 脚本（~/.claude/statusline.sh，这个文件已存在就换个名字）：用同样的方式保存标准输入，再把 $input 通过管道交给原来的命令。然后把 statusLine 指向这个新脚本。
状态栏显示的内容保持不变，其他设置不要动。改完后用一小段 JSON 通过管道运行一次状态栏命令，确认它照常运行、/tmp/claude-statusline-last.json 已经生成，再告诉我改了什么。
```

<details>
<summary>手动设置</summary>

在状态栏脚本的开头加上这两行：

```sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
```

如果脚本里已经用 `input=$(cat)` 读过标准输入，只加第二行。脚本后面原来读取标准输入的地方要改成用 `$input`，因为标准输入只能读一次。

如果还没有状态栏脚本，新建 `~/.claude/statusline.sh`：

```sh
#!/bin/sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
echo "Claude Code"    # 状态栏上想显示什么就写什么
```

用 `chmod +x ~/.claude/statusline.sh` 加上执行权限，再把下面的内容加进 `~/.claude/settings.json`：

```json
{
  "statusLine": { "type": "command", "command": "~/.claude/statusline.sh" }
}
```

</details>

Claude Code 下次刷新状态栏之后，托盘面板里就能看到额度了。想把文件存到别的位置，就改脚本里的路径，再到 **设置 → Claude Code 额度** 里填上同一个路径，那里还会显示 TokenDot 有没有找到这个文件。没有这个文件的话，TokenDot 只有在请求因为超出额度被拒绝时才知道是哪个额度，这时会显示它已用 100%，并带上重置时间。

## 和同类工具的区别

这几个常用的开源工具和 TokenDot 有一部分功能重合。TokenDot 目前支持六种 coding agent，侧重额度能用多少、哪里变慢、哪里出错。

| | [ccusage](https://github.com/ccusage/ccusage) | [CodexBar](https://github.com/steipete/CodexBar) | [Token Monitor](https://github.com/Javis603/token-monitor) | TokenDot |
| --- | --- | --- | --- | --- |
| 形态 | 命令行工具 | macOS 和 Linux 的菜单栏应用 | macOS、Windows 和 Linux 的桌面应用 | macOS、Windows 和 Linux 的桌面应用 |
| 能看什么 | 按天、周、月或会话的 Token 和费用，支持 JSON 输出 | 套餐额度、重置时间、余额和费用 | Token、费用、套餐额度和会话，支持多设备同步 | 1% 周额度能用多少、Token 和费用、耗时走势、中断和报错、套餐额度、会话和发现 |
| 数据来源 | 本地文件 | 你已有的登录：OAuth、API Key、浏览器 Cookie、命令行工具 | 本地文件；额度用各服务的登录或 API Key | 本地会话文件；Gemini 额度通过 `agy`，Kimi Code 额度用已有的登录（默认关闭） |

以上对比依据的是 2026 年 12 月各项目的 README。

## 你的数据

TokenDot 的数据库里存的是数字：Token 数、费用、耗时和错误类型。为了方便找会话，还会存每个会话的标题（由 coding agent 生成）、工作目录和会话文件的路径。提示和回复不进数据库：你打开会话时，TokenDot 才从 coding agent 自己的文件里读出对话来显示，看起来像密钥的字符串会被遮住，内容不保留。唯一的例外是模型分析，而且要你开启后才有：它的会话评审和报告可能引用你提示里的短片段作为依据，每段最多 120 个字符。评审 14 天后删除，报告和请求明细一起删除（默认 13 个月后）；想马上删掉，可以到 **设置 → 模型分析 → 删除分析数据**。只是关闭模型分析并不会删除它们。

### 数据存在哪里

| 系统 | 目录 |
| --- | --- |
| macOS | `~/Library/Application Support/TokenDot/` |
| Windows | `%LOCALAPPDATA%\TokenDot\` |
| Linux | `$XDG_DATA_HOME/tokendot/`，或 `~/.local/share/tokendot/` |

目录里有 SQLite 数据库 `tokendot.db`（连同它的 `-wal` 和 `-shm` 文件），还有几个小缓存文件：`prices.json`（更新过价格表才有）、重置提醒的缓存，以及最近一次检查更新的结果。**设置 → 数据** 里有状态页的链接，在那里能看到数据库的位置，以及从每个 coding agent 读到了什么。

[按项目和模型导出 Claude Code 的 token 数量](docs/usage-export.md)（英文），不包含会话标题或路径。

明细数据（请求、回合、工具调用）默认保留 13 个月，按小时汇总的数据一直保留，所以长期趋势不会断。保留多久可以在 **设置 → 通用** 里改。

### 什么时候联网

采集、图表和发现都在你的电脑上完成。TokenDot 只在下面这些情况下联网：

| 内容 | 什么时候 | 连到哪里 |
| --- | --- | --- |
| Codex 全局重置提醒 | 打开托盘面板、并且有 Codex 额度时。默认开启，可以在 **设置 → Codex 全局重置** 里关闭。 | `codex-reset.com`，请求里带上界面语言和时区 |
| Gemini 全局重置提醒 | 打开托盘面板、并且有 Gemini 额度时。默认开启，可以在 **设置 → Gemini 全局重置** 里关闭。 | `nextreset.org` |
| Gemini 额度 | 打开托盘面板或手动刷新时 | TokenDot 运行本机安装的 `agy` 命令（`agy /usage`）来查，`agy` 用它自己的登录账号连到 Google |
| Kimi Code 额度 | 默认关闭。开启后，在你打开托盘面板或手动刷新时 | `api.kimi.com`，或 Kimi Code 配置里的 HTTPS `base_url`（需要你先确认），用的是你 Kimi Code 的登录账号 |
| 价格表 | 只在你点击 **设置 → 价格表** 里的 **更新内置价格** 时 | GitHub 上 LiteLLM 的价格文件 |
| 检查更新 | 打开托盘面板或主窗口时，每天最多一次。默认开启，可以在 **设置 → 通用** 里关闭。 | `api.tokendot.app`，看有没有新版本；连不上时改问 `api.github.com`。设置了环境变量 `DO_NOT_TRACK=1` 时直接问 GitHub，不计数。 |
| 更新说明 | 点 **查看更新** 时，已有摘要则无需请求。 | `github.com`，读取对应版本的更新清单。查看说明不会触发安装包下载。 |
| 下载更新 | 你点 **立即更新** 时。如果在 **设置 → 通用** 里打开了 **自动下载更新**（默认关闭），发现新版本时也会自动下载。 | `github.com`，下载新版本的安装包和更新清单，不发送用量、会话或账号信息。 |
| 模型分析 | 默认关闭。开启后，只在你点 **生成报告** 时 | OpenAI 或 Anthropic，通过你选的 `codex` 或 `claude` 命令发送，用的是这个命令的登录账号 |

<details>
<summary>模型分析读什么、发给谁</summary>

模型分析默认关闭，开启后也只在你点 **生成报告** 时才运行。它读的是最近 7 天里由你发起、至少有 2 个人工回合的 Claude Code 和 Codex 会话，默认全部都读，也可以只抽 4 到 30 个。读过而且之后没有变化的会话不会重复发送。

每个会话发出去的是一份摘要，整份最多 8000 个字符，里面有：项目名、开始时间和费用，你输入的每条提示（每条最多 600 个字符），agent 用了哪几类工具、各用了几次、有没有运行验证，以及 agent 在每个回合最后说的话（最多 300 个字符）。看起来像密钥的字符串会先遮住，但这不能保证认出所有敏感内容。

摘要通过你在设置里选的命令行（默认 `codex`，没装 Codex 时用 `claude`）发给它的服务商，也就是 OpenAI 或 Anthropic，用的是你现有的登录账号，会占用你的套餐额度。所以 Claude Code 的会话可能由 OpenAI 来读，Codex 的会话也可能由 Anthropic 来读。生成第一份报告之前，设置页会请你确认接收方：它会列出下一份报告要读的所有会话，每个会话的摘要都可以原样查看。之后如果命令行变了（包括装上 Codex 后默认改用 `codex`），或者范围从抽样扩大到全部会话，会再请你确认一次。

</details>

## 卸载

开发版用户请先在 **设置 → 命令行和 Skill** 里点 **移除命令**（如果有这个按钮），再按下面的步骤卸载。用 Homebrew 安装的也一样。Skill 会随应用数据一起删除。

<details>
<summary>macOS</summary>

1. 退出 TokenDot：右键点击菜单栏图标，选择 **退出**。
2. 删除 `/Applications/TokenDot.app`。
3. 删除数据和应用设置：

   ```sh
   rm -rf ~/Library/Application\ Support/TokenDot
   rm -rf ~/Library/WebKit/com.tokendot.desktop ~/Library/Caches/com.tokendot.desktop
   rm -f ~/Library/Preferences/com.tokendot.desktop.plist
   ```

用 Homebrew 安装的，执行 `brew uninstall --zap --cask tokendot` 就能完成这三步。

</details>

<details>
<summary>Windows</summary>

1. 退出 TokenDot：右键点击托盘图标，选择 **退出**。
2. 在 **设置 → 应用** 里卸载 TokenDot。
3. 删除 `%LOCALAPPDATA%\TokenDot\` 和 `%LOCALAPPDATA%\com.tokendot.desktop\`。

</details>

<details>
<summary>Linux</summary>

1. 从托盘菜单退出 TokenDot。
2. 卸载你安装的包，或者删除 AppImage。
3. 删除 `~/.local/share/tokendot/`（或 `$XDG_DATA_HOME/tokendot/`）。`~/.local/share/com.tokendot.desktop/` 和 `~/.cache/com.tokendot.desktop/` 如果存在，也一并删除。

</details>

如果设置过 Claude Code 额度，还要把那次改动撤掉：从状态栏脚本里删掉加上的那两行；如果当时是新建了一个脚本来包装原来的状态栏命令，就把 `statusLine` 改回原来的命令，再删掉这个脚本。最后删除脚本存下来的那个文件。这一步也可以交给 Claude Code 做。

TokenDot 不添加登录项、后台服务或 hook，也没有改动过 coding agent 自己的文件。

## 开发

`make test` 跑 Go 和前端的单元测试，`cd web && pnpm dev` 用样例数据把界面跑起来。

### 从源码构建

需要 Go 1.26 及以上、Node.js 22.13 及以上、pnpm 11、Rust 1.80 及以上，以及 Tauri 在各系统上的依赖（见 [Tauri 环境准备](https://v2.tauri.app/start/prerequisites/)）：macOS 上是 Xcode Command Line Tools，Windows 上是 Microsoft C++ Build Tools 和 WebView2，Linux 上是 WebKitGTK 等包。pnpm 和 rustup 会自动切到仓库里固定的版本（`packageManager`、`rust-toolchain.toml`），第一次用时会下载。构建要用到 `make` 和 `bash`，在 Windows 上请找一个这两个命令都有的终端来运行，比如 MSYS2。

```sh
make desktop
```

构建结果在 `desktop/src-tauri/target/release/bundle/`：macOS 上是应用和磁盘镜像，Windows 上是 `.msi` 和安装用的 `.exe`，Linux 上是 `.deb`、`.rpm` 和 `.AppImage`。

## 反馈

问题和想法请发到 [Discussions](https://github.com/710leo/tokendot/discussions)，bug 请提 [Issues](https://github.com/710leo/tokendot/issues)。如果觉得哪个数字不对，可以看看 **设置 → 数据** 里的状态页，上面有从每个 coding agent 读到了什么，反馈时附上会很有帮助。安全问题请按 [SECURITY.md](SECURITY.md) 里的方式私下报告。

欢迎提交修复 bug 和改进文档的 Pull Request。如果是新功能、界面改动或支持新的 coding agent，请先提 Issue 或到 Discussions 里聊清楚方向再动手。

## 声明

TokenDot 是独立项目，与 Anthropic、OpenAI、Google、Moonshot AI、DeepSeek 和 OpenCode 的开发者没有关联，也未获得它们的认可或赞助。Claude Code、Codex、Antigravity、Gemini、Kimi Code、OpenCode 和 DeepSeek Harness 是各自所有者的名称或商标，这里只用来说明 TokenDot 读取哪些工具的数据。

费用是按 API 公开价格估算的，不等于你的套餐或账单实际收取的金额。DeepSeek 的模型在它工作日高峰时段以外按半价计；中国法定节假日 DeepSeek 也按半价收，TokenDot 按普通日期算。全局重置提醒的数据来自 [codex-reset.com](https://codex-reset.com/) 和 [NextReset](https://nextreset.org/)，它们是独立的社区网站，不是官方排期。

## 许可证

TokenDot 采用 [Apache License 2.0](LICENSE) 许可证。内置价格表（`internal/pricing/builtin.json`）来自 [LiteLLM](https://github.com/BerriAI/litellm) 的模型价格文件，该文件采用 MIT 许可证，详见 [NOTICE](NOTICE)。安装包里还包含第三方的 Go 模块、Rust crate 和 npm 包，各自的许可证列在 [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES) 里。Linux 的 AppImage 另外带有来自 Ubuntu 的系统库（GTK、WebKitGTK 等），它们有各自的许可证，大多是 LGPL，清单在镜像里的 `usr/lib/TokenDot/SYSTEM_LIBRARIES`。
