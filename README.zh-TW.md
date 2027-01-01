<div align="center">

<img src="desktop/src-tauri/icons/128x128@2x.png" width="96" alt="">

# TokenDot

### 幫 coding agents 照張 X 光

[![版本](https://img.shields.io/github/v/release/710leo/tokendot?include_prereleases&label=release&color=141413)](https://github.com/710leo/tokendot/releases) [![測試](https://img.shields.io/github/actions/workflow/status/710leo/tokendot/test.yml?branch=main&label=test)](https://github.com/710leo/tokendot/actions/workflows/test.yml) [![授權條款](https://img.shields.io/badge/license-Apache--2.0-141413)](LICENSE) [![平台](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-141413)](#安裝)

**[能看到什麼](#能看到什麼)** · **[支援的 coding agent](#支援的-coding-agent)** · **[安裝](#安裝)** · **[和同類工具的區別](#和同類工具的區別)** · **[你的資料](#你的資料)**

[English](README.md) | [简体中文](README.zh-CN.md) | 繁體中文 | [日本語](README.ja.md) | [한국어](README.ko.md)

</div>

1% 週額度能用多少 Token、哪個模型比較耐用、這個週期是不是比上個週期少，TokenDot 依模型算給你看。Token 花在了哪裡、哪個模型變慢了、哪裡中斷和出錯，它也都記了下來。支援 Claude Code、Codex、Antigravity、Kimi Code、OpenCode 和 DeepSeek Harness，適合每天都在用它們的人，尤其是用訂閱方案的。

TokenDot 不介入 coding agent 的運作：只讀它們已經寫在你電腦上的 Session 檔案，不加代理、不裝 hook、不包裝指令，不需要 API 金鑰，也不用註冊帳號。

![統計頁的「1% 週額度能用多少」：每個模型每 1% 週額度的 Token 合計、不含快取讀取、輸出和費用，下面是依額度週期的走勢](site/assets/shots/zh-hant/limit-yield.webp)

<sub>截圖和動畫用的都是內建的範例資料。</sub>

▶ [觀看 1 分鐘介紹影片](https://tokendot.app/zh-hant/#film)（英文，有聲音）。

TokenDot 是桌面應用程式，支援 macOS、Windows 和 Linux：

| 系統 | 介面 | 安裝 |
| --- | --- | --- |
| macOS 12 以上 | 選單列顯示今天的 Token，另有系統匣面板和主視窗 | [磁碟映像檔](#macos) |
| Windows 10 以上 | 系統匣圖示、系統匣面板和主視窗 | [安裝程式](#windows) |
| Linux | 主視窗和系統匣選單 | [AppImage](#linux) |

## 能看到什麼

- **1% 週額度能用多少**：依模型算出 1% 週額度能用多少 Token、依 API 價格折算值多少錢，再依額度週期比較，就是最上面那張圖。Codex 的額度記在 Session 檔案裡，裝好就能看到以前的週期；Claude Code 要[先設定一步](#claude-code-額度)，從那時開始記。只算本機的用量，同一帳號還在其他裝置或網頁版使用的話，數字會偏低；經常混用模型時，可能湊不夠樣本。點右上角的 **分享** 可以把這張表做成圖片，先勾選要放進圖裡的模型，再儲存或複製。

- **方案額度**：5 小時額度和每週額度各用了多少，還有歷史曲線可看。支援 Codex、Claude Code、Antigravity 裡的 Gemini 和 Kimi Code，各自要不要設定見[支援的 coding agent](#支援的-coding-agent)。Codex 和 Gemini 有時會替所有使用者提前重置額度（介面裡叫「全域重置」），有預告或已經重置時，系統匣面板會提示，方便你決定剩下的額度要省著用還是放開用。

- **用量和費用**：Token 都花在哪裡。可以依 coding agent、模型、專案和來源（人工對話、自動化、子代理）拆開看，費用依 API 價格估算。TokenDot 自己保留一份歷史紀錄，coding agent 的舊 Session 檔案被清掉以後，圖表裡的資料還在。

- **發現**：內建的規則會找出浪費 Token 或容易重工的用法，例如只讀檔案的回合也在用最貴的模型。每條發現都會列出相關的 Session，之後幾週持續追蹤一個指標，改了之後有沒有效果，看走勢就知道。

  ![發現頁：閒置一段時間後重建提示快取，以及唯讀回合用了最高階的模型](docs/images/findings.png)

- **Session**：一個 Session 裡發生了什麼。回合、請求和工具呼叫排在同一條時間軸上。提示和回覆只在你開啟 Session 時才從 coding agent 自己的檔案裡讀取，TokenDot 不會儲存。

- **洞察**（選用，預設關閉）：哪些做法在拖慢進度、可以怎麼改。每條建議都附上 Session 裡的依據，下一期報告會回頭檢查有沒有改善。報告由你選的 `claude` 或 `codex` 命令列工具來寫，產生時最近 7 天 Session 的摘要會傳送給這個工具的服務供應商，詳見[你的資料](#你的資料)。

- **速度**：哪個模型變慢了，是從哪天開始的。回合耗時、模型請求耗時、工具呼叫耗時和首 Token 時間，都能看 P50 和 P90 的走勢。

  ![效率分區：30 天內各模型的回合耗時 P50](docs/images/speed.png)

- **品質**：哪裡出了問題。被中斷的回合、API 錯誤和工具失敗都有統計，每一項都能點進出問題的那個 Session。

![30 秒示範：每天各模型的 Token、費用、各模型的回合耗時、中斷和錯誤、一個 Session 裡的回合和工具呼叫、發現，以及系統匣面板](docs/images/demo-zh-hant.gif)

## 系統匣面板

<img src="docs/images/tray.png" width="300" align="right" alt="系統匣面板：今天的 Token 和費用、依模型的 Token，以及 Codex 和 Claude Code 的額度">

點一下選單列或系統匣裡的 TokenDot，不必開啟主視窗就能看到今天的狀況：

- **今天的用量**：到目前為止的 Token 和估算費用，依模型拆開。
- **方案額度**：每個 coding agent 的 5 小時額度和每週額度各用了多少，還有多久重置。
- **全域重置**：Codex 或 Gemini 替所有使用者重置額度，有預告或已經重置時，對應 coding agent 的名稱旁邊會出現提示，滑鼠移上去可以看詳情。

Claude Code 額度[需要設定一步](#claude-code-額度)，Kimi Code 額度預設關閉。Linux 沒有系統匣面板，點系統匣圖示會跳出選單。

<br clear="right">

## 支援的 coding agent

TokenDot 讀取下面這些資料夾。如果你改過某個 coding agent 的資料位置，設定對應的環境變數就行。最後一欄是方案額度的來源：

| Coding agent | 資料夾 | 環境變數 | 方案額度 |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/projects/` | `CLAUDE_CONFIG_DIR` | [需要設定一步](#claude-code-額度) |
| Codex | `~/.codex/sessions/` | `CODEX_HOME` | 直接從 Session 檔案裡讀 |
| Antigravity | `~/.gemini/antigravity-cli/conversations/`（命令列）和 `~/.gemini/antigravity/conversations/`（應用程式） | `AGY_HOME` | Gemini 的額度，透過本機安裝的 `agy` 指令查詢 |
| Kimi Code | `~/.kimi-code/sessions/` | `KIMI_CODE_HOME` | 預設關閉。在 **設定 → Kimi Code 額度** 裡開啟後，TokenDot 會用你 Kimi Code 的登入身分向 Kimi 查詢 |
| OpenCode | `~/.local/share/opencode/opencode.db` | `XDG_DATA_HOME`, `OPENCODE_DB` | — |
| DeepSeek Harness | `~/.dsh/sessions/` | `DSH_HOME` | — |

只有方案額度需要設定，其他資料都來自上面這些檔案。

OpenCode 從 2.0 版開始支援。1.x 留下的 Session，要等 OpenCode 2 啟動過一次、把它們遷移到新格式之後才看得到。

第一次啟動時，TokenDot 會把磁碟上已有的 Session 檔案讀一遍，通常只要幾秒。之後 coding agent 一寫入新的 Session，它就跟著讀。

TokenDot 只讀這些檔案，不修改，也不裝 hook。想讓它支援別的 coding agent，可以到 [Discussions](https://github.com/710leo/tokendot/discussions) 提出。

## 安裝

[Releases](https://github.com/710leo/tokendot/releases) 頁面的每個版本都有 macOS、Windows 和 Linux 的安裝檔，還附了一個 `SHA256SUMS` 檔案，用來核對下載的檔案是否完整。

### macOS

需要 macOS 12 或更新版本，Apple 晶片和 Intel 晶片都支援。

1. 從 [Releases](https://github.com/710leo/tokendot/releases) 下載 `TokenDot-<version>-universal.dmg`。應用程式已簽署並通過 Apple 公證。
2. 開啟磁碟映像檔，把 TokenDot 拖進「應用程式」。
3. 開啟 TokenDot，選單列會出現今天的 Token 數。點一下開啟系統匣面板，按右鍵則有 **開啟 TokenDot** 和 **結束**。

也可以用 [Homebrew](https://brew.sh) 安裝，取代第 1、2 步：

```sh
brew install --cask 710leo/tap/tokendot
```

### Windows

需要 Windows 10 或更新版本，x64 和 ARM64 都支援。

1. 從 [Releases](https://github.com/710leo/tokendot/releases) 下載 `TokenDot-<version>-windows-x64-setup.exe`，ARM64 電腦下載 `TokenDot-<version>-windows-arm64-setup.exe`。
2. 執行安裝程式。安裝程式沒有程式碼簽章，Microsoft Defender SmartScreen 可能會顯示「Windows 已保護您的電腦」，點 **其他資訊**，再點 **仍要執行** 即可。
3. 從「開始」功能表開啟 TokenDot。點一下系統匣圖示開啟系統匣面板，按右鍵則有 **開啟 TokenDot** 和 **結束**。

### Linux

Linux 版是 AppImage，分 x86_64 和 ARM64 兩種。它是在 Ubuntu 22.04 上建置的，所以你的發行版不能比這更舊（glibc 要 2.35 以上）。

1. 從 [Releases](https://github.com/710leo/tokendot/releases) 下載 `TokenDot-<version>-linux-x86_64.AppImage`，ARM64 下載 `TokenDot-<version>-linux-aarch64.AppImage`。
2. 用 `chmod +x` 加上執行權限後直接執行。啟動需要 `fusermount`，桌面系統通常已內建；如果顯示找不到，請安裝 `fuse3` 套件。

同一頁面上還有兩種架構的 `.deb` 和 `.rpm` 套件，安裝後 TokenDot 會出現在應用程式選單裡，使用的是系統裡的 WebKitGTK。Debian、Ubuntu 及其衍生版用 `sudo apt install ./TokenDot-<version>-linux-amd64.deb` 安裝，Fedora 用 `sudo dnf install ./TokenDot-<version>-linux-x86_64.rpm`。

Linux 沒有系統匣面板，點一下系統匣圖示會跳出選單，裡面有 **開啟 TokenDot** 和 **結束**。

## 命令列工具和 Skill（開發版）

第一次開啟桌面版時，TokenDot 會自動備妥 `tokendot` 命令。讓應用程式保持執行，在終端機執行 `tokendot usage --days 7 --json` 即可查看最近 7 天的用量。若找不到命令，請到 **設定 → 命令列工具和 Skill** 查看完整路徑和 PATH 提示。

在「發現」或 Session 裡按 **複製給 agent**，再把問題貼給 Claude Code、Codex 或其他 coding agent。提示詞會附上 TokenDot 資料目錄下的 `skills/tokendot/SKILL.md` 路徑。TokenDot 不會改動 agent 的設定。也可以執行 `tokendot guide` 閱讀說明。agent 查到的內容，包括 Session 標題和提示詞，會隨對話傳給服務商。

## Claude Code 額度

Claude Code 不把方案額度寫進 Session 檔案，只把它傳給你的狀態列指令：狀態列每次重新整理時，這個指令會從標準輸入收到一段 JSON，裡面有 5 小時額度和每週額度各用了多少、什麼時候重置。只有用訂閱帳號登入時才有這項資料，用 API 金鑰登入則沒有。

要讓 TokenDot 讀到這些資料，得讓狀態列把這段 JSON 存成檔案。最省事的做法是讓 Claude Code 自己來改：把下面這段話貼給它。

```text
幫我修改 Claude Code 的狀態列，讓它同時把輸入存下來給 TokenDot 讀取。
1. 在 ~/.claude/settings.json 裡找到 statusLine 設定（如果設定了 CLAUDE_CONFIG_DIR 環境變數，就在 $CLAUDE_CONFIG_DIR/settings.json 裡找）。
2. 如果還沒有狀態列，新增 ~/.claude/statusline.sh：把標準輸入存到 /tmp/claude-statusline-last.json，再輸出 "Claude Code"。幫它加上執行權限，並設定 "statusLine": {"type": "command", "command": "~/.claude/statusline.sh"}。
3. 如果狀態列執行的是 shell 腳本，在腳本開頭加上下面兩行；腳本裡已經用 input=$(cat) 讀過標準輸入的，只加第二行。腳本後面讀取標準輸入的地方要改成用 $input，因為標準輸入只能讀一次。
   input=$(cat)
   printf '%s' "$input" > /tmp/claude-statusline-last.json
4. 如果執行的是別的東西（一行指令、npx 套件、其他語言的腳本），新增一個 shell 腳本（~/.claude/statusline.sh，這個檔案已存在就換個名字）：用同樣的方式儲存標準輸入，再把 $input 透過管線交給原本的指令。然後把 statusLine 指向這個新腳本。
狀態列顯示的內容保持不變，其他設定不要動。改完後用一小段 JSON 透過管線執行一次狀態列指令，確認它照常執行、/tmp/claude-statusline-last.json 已經產生，再告訴我改了什麼。
```

<details>
<summary>手動設定</summary>

在狀態列腳本的開頭加上這兩行：

```sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
```

如果腳本裡已經用 `input=$(cat)` 讀過標準輸入，只加第二行。腳本後面原本讀取標準輸入的地方要改成用 `$input`，因為標準輸入只能讀一次。

如果還沒有狀態列腳本，新增 `~/.claude/statusline.sh`：

```sh
#!/bin/sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
echo "Claude Code"    # 狀態列上想顯示什麼就寫什麼
```

用 `chmod +x ~/.claude/statusline.sh` 加上執行權限，再把下面的內容加進 `~/.claude/settings.json`：

```json
{
  "statusLine": { "type": "command", "command": "~/.claude/statusline.sh" }
}
```

</details>

Claude Code 下次重新整理狀態列之後，系統匣面板裡就能看到額度了。想把檔案存到別的位置，就修改腳本裡的路徑，再到 **設定 → Claude Code 額度** 填入同一個路徑，那裡還會顯示 TokenDot 有沒有找到這個檔案。沒有這個檔案的話，TokenDot 只有在請求因為超出額度被拒絕時才知道是哪個額度，這時會顯示它已用 100%，並附上重置時間。

## 和同類工具的區別

這幾個常用的開源工具和 TokenDot 有一部分功能重疊。TokenDot 目前支援六種 coding agent，著重在額度能用多少、哪裡變慢、哪裡出錯。

| | [ccusage](https://github.com/ccusage/ccusage) | [CodexBar](https://github.com/steipete/CodexBar) | [Token Monitor](https://github.com/Javis603/token-monitor) | TokenDot |
| --- | --- | --- | --- | --- |
| 形式 | 命令列工具 | macOS 和 Linux 的選單列應用程式 | macOS、Windows 和 Linux 的桌面應用程式 | macOS、Windows 和 Linux 的桌面應用程式 |
| 能看什麼 | 依天、週、月或 Session 的 Token 和費用，支援 JSON 輸出 | 方案額度、重置時間、餘額和費用 | Token、費用、方案額度和 Session，支援多裝置同步 | 1% 週額度能用多少、Token 和費用、耗時走勢、中斷和出錯、方案額度、Session 和發現 |
| 資料來源 | 本機檔案 | 你已有的登入方式：OAuth、API 金鑰、瀏覽器 Cookie、命令列工具 | 本機檔案；額度用各服務的登入或 API 金鑰 | 本機 Session 檔案；Gemini 額度透過 `agy`，Kimi Code 額度用已有的登入（預設關閉） |

以上比較依據的是 2026 年 12 月各專案的 README。

## 你的資料

TokenDot 的資料庫裡存的是數字：Token 數、費用、耗時和錯誤類型。為了方便找 Session，還會存每個 Session 的標題（由 coding agent 產生）、工作目錄和 Session 檔案的路徑。提示和回覆不會進資料庫：你開啟 Session 時，TokenDot 才從 coding agent 自己的檔案裡讀出對話來顯示，看起來像金鑰的字串會被遮蔽，內容不保留。唯一的例外是模型分析，而且要你開啟後才有：它的 Session 評審和報告可能引用你提示裡的短片段作為依據，每段最多 120 個字元。評審 14 天後刪除，報告和請求明細一起刪除（預設 13 個月後）；想馬上刪掉，可以到 **設定 → 模型分析 → 刪除分析資料**。只是關閉模型分析並不會刪除它們。

### 資料存在哪裡

| 系統 | 資料夾 |
| --- | --- |
| macOS | `~/Library/Application Support/TokenDot/` |
| Windows | `%LOCALAPPDATA%\TokenDot\` |
| Linux | `$XDG_DATA_HOME/tokendot/`，或 `~/.local/share/tokendot/` |

資料夾裡有 SQLite 資料庫 `tokendot.db`（連同它的 `-wal` 和 `-shm` 檔案），還有幾個小快取檔案：`prices.json`（更新過價格表才有）、重置提醒的快取，以及最近一次檢查更新的結果。**設定 → 資料** 裡有狀態頁的連結，在那裡可以看到資料庫的位置，以及從每個 coding agent 讀到了什麼。

[依專案和模型匯出 Claude Code 的 token 數量](docs/usage-export.md)（英文），不包含工作階段標題或路徑。

明細資料（請求、回合、工具呼叫）預設保留 13 個月，每小時彙總的資料則永久保留，所以長期趨勢不會中斷。保留多久可以在 **設定 → 一般** 裡改。

### 什麼時候連網

資料收集、圖表和發現都在你的電腦上完成。TokenDot 只在下面這些情況下連網：

| 內容 | 什麼時候 | 連到哪裡 |
| --- | --- | --- |
| Codex 全域重置提醒 | 開啟系統匣面板、並且有 Codex 額度時。預設開啟，可以在 **設定 → Codex 全域重置** 裡關閉。 | `codex-reset.com`，請求裡附上介面語言和時區 |
| Gemini 全域重置提醒 | 開啟系統匣面板、並且有 Gemini 額度時。預設開啟，可以在 **設定 → Gemini 全域重置** 裡關閉。 | `nextreset.org` |
| Gemini 額度 | 開啟系統匣面板或手動重新整理時 | TokenDot 執行本機安裝的 `agy` 指令（`agy /usage`）來查，`agy` 用它自己的登入身分連到 Google |
| Kimi Code 額度 | 預設關閉。啟用後，在你開啟系統匣面板或手動重新整理時 | `api.kimi.com`，或 Kimi Code 設定檔裡的 HTTPS `base_url`（需要你先確認），用的是你 Kimi Code 的登入身分 |
| 價格表 | 只在你點 **設定 → 價格表** 裡的 **更新內建價格** 時 | GitHub 上 LiteLLM 的價格檔案 |
| 檢查更新 | 開啟系統匣面板或主視窗時，每天最多一次。預設開啟，可以在 **設定 → 一般** 裡關閉。 | `api.tokendot.app`，看有沒有新版本；連不上時改問 `api.github.com`。設定了環境變數 `DO_NOT_TRACK=1` 時直接問 GitHub，不計數。 |
| 更新說明 | 按 **查看更新** 時，已有摘要就不必再連線。 | `github.com`，讀取該版本的更新清單。查看說明不會觸發安裝程式下載。 |
| 下載更新 | 你點 **立即更新** 時。如果在 **設定 → 一般** 裡開啟了 **自動下載更新**（預設關閉），發現新版本時也會自動下載。 | `github.com`，下載新版本的安裝程式和更新清單，不傳送用量、Session 或帳號資訊。 |
| 模型分析 | 預設關閉。開啟後，只在你點 **產生報告** 時 | OpenAI 或 Anthropic，透過你選的 `codex` 或 `claude` 指令傳送，用的是這個指令的登入身分 |

<details>
<summary>模型分析讀什麼、傳給誰</summary>

模型分析預設關閉，開啟後也只在你點 **產生報告** 時才執行。它讀的是最近 7 天裡由你發起、至少有 2 個人工回合的 Claude Code 和 Codex Session，預設全部都讀，也可以只抽 4 到 30 個。讀過而且之後沒有變化的 Session 不會重複傳送。

每個 Session 傳出去的是一份摘要，整份最多 8000 個字元，裡面有：專案名稱、開始時間和費用，你輸入的每則提示（每則最多 600 個字元），agent 用了哪幾類工具、各用了幾次、有沒有執行驗證，以及 agent 在每個回合最後說的話（最多 300 個字元）。看起來像金鑰的字串會先遮蔽，但這無法保證認出所有敏感內容。

摘要透過你在設定裡選的命令列工具（預設 `codex`，沒安裝 Codex 時用 `claude`）傳送給它的服務供應商，也就是 OpenAI 或 Anthropic，用的是你現有的登入身分，會佔用你的方案額度。所以 Claude Code 的 Session 可能由 OpenAI 來讀，Codex 的 Session 也可能由 Anthropic 來讀。產生第一份報告之前，設定頁會請你確認接收方：它會列出下一份報告要讀的所有 Session，每個 Session 的摘要都可以原封不動地查看。之後如果命令列工具變了（包括安裝 Codex 後預設改用 `codex`），或者範圍從抽樣擴大到全部 Session，會再請你確認一次。

</details>

## 解除安裝

開發版使用者請先在 **設定 → 命令列工具和 Skill** 按 **移除命令**（若有此按鈕），再依照下列步驟解除安裝。用 Homebrew 安裝的也一樣。Skill 會隨應用程式資料一起刪除。

<details>
<summary>macOS</summary>

1. 結束 TokenDot：在選單列圖示上按右鍵，選擇 **結束**。
2. 刪除 `/Applications/TokenDot.app`。
3. 刪除資料和應用程式設定：

   ```sh
   rm -rf ~/Library/Application\ Support/TokenDot
   rm -rf ~/Library/WebKit/com.tokendot.desktop ~/Library/Caches/com.tokendot.desktop
   rm -f ~/Library/Preferences/com.tokendot.desktop.plist
   ```

用 Homebrew 安裝的話，執行 `brew uninstall --zap --cask tokendot` 就能完成這三步。

</details>

<details>
<summary>Windows</summary>

1. 結束 TokenDot：在系統匣圖示上按右鍵，選擇 **結束**。
2. 在 **設定 → 應用程式** 裡解除安裝 TokenDot。
3. 刪除 `%LOCALAPPDATA%\TokenDot\` 和 `%LOCALAPPDATA%\com.tokendot.desktop\`。

</details>

<details>
<summary>Linux</summary>

1. 從系統匣選單結束 TokenDot。
2. 移除你安裝的套件，或刪除 AppImage。
3. 刪除 `~/.local/share/tokendot/`（或 `$XDG_DATA_HOME/tokendot/`）。`~/.local/share/com.tokendot.desktop/` 和 `~/.cache/com.tokendot.desktop/` 如果存在，也一併刪除。

</details>

如果設定過 Claude Code 額度，還要把那次修改還原：從狀態列腳本裡刪掉加上的那兩行；如果當時是新增了一個腳本來包裝原本的狀態列指令，就把 `statusLine` 改回原本的指令，再刪掉這個腳本。最後刪除腳本存下來的那個檔案。這一步也可以交給 Claude Code 做。

TokenDot 不新增登入項目、背景服務或 hook，也沒有改動過 coding agent 自己的檔案。

## 開發

`make test` 跑 Go 和前端的單元測試，`cd web && pnpm dev` 用範例資料把介面跑起來。

### 從原始碼建置

需要 Go 1.26 以上、Node.js 22.13 以上、pnpm 11、Rust 1.80 以上，以及 Tauri 在各系統上的相依套件（見 [Tauri 環境準備](https://v2.tauri.app/start/prerequisites/)）：macOS 上是 Xcode Command Line Tools，Windows 上是 Microsoft C++ Build Tools 和 WebView2，Linux 上是 WebKitGTK 等套件。pnpm 和 rustup 會自動切換到儲存庫裡鎖定的版本（`packageManager`、`rust-toolchain.toml`），第一次使用時會下載。建置會用到 `make` 和 `bash`，在 Windows 上請找一個這兩個指令都有的終端機來執行，例如 MSYS2。

```sh
make desktop
```

建置結果在 `desktop/src-tauri/target/release/bundle/`：macOS 上是應用程式和磁碟映像檔，Windows 上是 `.msi` 和安裝用的 `.exe`，Linux 上是 `.deb`、`.rpm` 和 `.AppImage`。

## 回饋

問題和想法請發到 [Discussions](https://github.com/710leo/tokendot/discussions)，bug 請到 [Issues](https://github.com/710leo/tokendot/issues) 回報。如果覺得哪個數字不對，可以看看 **設定 → 資料** 裡的狀態頁，上面有從每個 coding agent 讀到了什麼，回報時附上會很有幫助。安全問題請依 [SECURITY.md](SECURITY.md) 裡的方式私下回報。

歡迎提交修復 bug 和改進文件的 Pull Request。如果是新功能、介面改動或支援新的 coding agent，請先開 Issue 或到 Discussions 聊清楚方向再動手。

## 聲明

TokenDot 是獨立專案，與 Anthropic、OpenAI、Google、Moonshot AI、DeepSeek 和 OpenCode 的開發者沒有關聯，也未獲得它們的認可或贊助。Claude Code、Codex、Antigravity、Gemini、Kimi Code、OpenCode 和 DeepSeek Harness 是各自所有者的名稱或商標，這裡只用來說明 TokenDot 讀取哪些工具的資料。

費用是依 API 公開價格估算的，不等於你的方案或帳單實際收取的金額。DeepSeek 的模型在它平日尖峰時段以外按半價計算；中國法定節假日 DeepSeek 也按半價收費，TokenDot 按一般日期計算。全域重置提醒的資料來自 [codex-reset.com](https://codex-reset.com/) 和 [NextReset](https://nextreset.org/)，它們是獨立的社群網站，不是官方排程。

## 授權條款

TokenDot 採用 [Apache License 2.0](LICENSE) 授權。內建價格表（`internal/pricing/builtin.json`）來自 [LiteLLM](https://github.com/BerriAI/litellm) 的模型價格檔案，該檔案採用 MIT 授權條款，詳見 [NOTICE](NOTICE)。安裝檔裡還包含第三方的 Go 模組、Rust crate 和 npm 套件，各自的授權條款列在 [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES) 裡。Linux 的 AppImage 另外包含來自 Ubuntu 的系統函式庫（GTK、WebKitGTK 等），它們有各自的授權條款，大多是 LGPL，清單在映像檔裡的 `usr/lib/TokenDot/SYSTEM_LIBRARIES`。
