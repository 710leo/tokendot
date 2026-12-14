<div align="center">

<img src="desktop/src-tauri/icons/128x128@2x.png" width="96" alt="">

# TokenDot

### 幫 coding agents 照張 X 光

[![版本](https://img.shields.io/github/v/release/710leo/tokendot?include_prereleases&label=release&color=141413)](https://github.com/710leo/tokendot/releases) [![測試](https://img.shields.io/github/actions/workflow/status/710leo/tokendot/test.yml?branch=main&label=test)](https://github.com/710leo/tokendot/actions/workflows/test.yml) [![授權條款](https://img.shields.io/badge/license-Apache--2.0-141413)](LICENSE) [![平台](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-141413)](#安裝)

**[能看到什麼](#能看到什麼)** · **[支援的 coding agent](#支援的-coding-agent)** · **[安裝](#安裝)** · **[和同類工具的區別](#和同類工具的區別)** · **[你的資料](#你的資料)**

[English](README.md) | [简体中文](README.zh-CN.md) | 繁體中文 | [日本語](README.ja.md) | [한국어](README.ko.md)

</div>

Claude Code、Codex、Antigravity、Kimi Code、OpenCode 和 DeepSeek Harness 把 Token 花在了哪裡、哪個模型變慢了、哪裡中斷和出錯，TokenDot 都記了下來，還會找出多花 Token 的用法。方案額度和重置提醒就在選單列或系統匣裡。如果你每天都在用這些 coding agent（尤其是訂閱方案），只看 Token 總數已經不夠，TokenDot 就是給你用的。

TokenDot 不介入 coding agent 的運作：只讀取 coding agent 已經寫在你電腦上的 Session 檔案，不加代理、不裝 hook、不包裝指令，也不需要 API 金鑰。它不用註冊帳號。

![30 秒示範：依模型的每日 Token、費用、各模型回合耗時、中斷和錯誤、一個 Session 的回合與工具呼叫、發現，以及系統匣面板](docs/images/demo-zh-hant.gif)

<sub>動畫和截圖使用的是內建範例資料。</sub>

▶ [觀看 1 分鐘介紹影片](https://tokendot.app/zh-hant/#film)（英文，有聲音）。

TokenDot 是桌面應用程式，支援 macOS、Windows 和 Linux：

| 系統 | 形式 | 安裝 |
| --- | --- | --- |
| macOS 12 以上 | 選單列顯示今天的 Token，另有系統匣面板和主視窗 | [磁碟映像檔](#macos) |
| Windows 10 以上 | 系統匣圖示、系統匣面板和主視窗 | [安裝程式](#windows) |
| Linux | 主視窗和系統匣選單 | [AppImage](#linux) |

## 能看到什麼

- **用量和費用**：Token 都花在哪裡。依 coding agent、模型、專案和來源（人工對話、自動化、子代理）拆開看，並依 API 價格估算費用。TokenDot 自己保留歷史紀錄，圖表能看到比 coding agent 本機 Session 檔案更早的資料。

- **速度**：哪個模型變慢了，從哪天開始。回合耗時、模型請求耗時、工具呼叫耗時和首 Token 時間，都能依時間看 P50 和 P90。

  ![效率分區：30 天內各模型的回合耗時 P50](docs/images/speed.png)

- **品質**：哪裡出了問題。中斷的回合、API 錯誤和工具失敗，每一項都能跳到發生的那個 Session。

- **方案額度**：5 小時額度和每週額度用了多少，附歷史曲線。支援 Codex、Claude Code、Antigravity 裡的 Gemini 和 Kimi Code，各自需要什麼見[支援的 coding agent](#支援的-coding-agent)。Codex 或 Gemini 的全域重置一旦預告或生效，系統匣面板就會提示，方便你決定剩下的額度要省著用還是放開用。

- **Session**：一個 Session 裡發生了什麼。回合、請求和工具呼叫排在同一條時間軸上。開啟 Session 時才從 coding agent 自己的檔案裡讀取提示和回覆，不會儲存。

- **發現**：用規則指出浪費 Token 或導致重工的習慣，例如只讀檔案的回合也用了最貴的模型。每條發現都列出相關的 Session，並在之後幾週追蹤一個指標，方便看改了之後有沒有效果。

  ![發現頁：閒置後重建提示快取，以及最高階模型用於唯讀回合](docs/images/findings.png)

- **洞察**（選用，預設關閉）：哪些做法在拖慢進度、可以怎麼改。每條建議都附上 Session 裡的依據，下一期報告會複查有沒有改善。產生報告時，最近 7 天 Session 的摘要會傳送給你選的 `claude` 或 `codex` 命令列工具的服務供應商，詳見[你的資料](#你的資料)。

## 系統匣面板

<img src="docs/images/tray.png" width="300" align="right" alt="系統匣面板：今天的 Token 和費用、依模型的 Token，以及 Codex 和 Claude Code 的額度">

點一下選單列或系統匣裡的 TokenDot，不必開啟主視窗就能看到今天的狀況：

- **今天的用量**：到目前為止的 Token 和估算費用，依模型拆開。
- **方案額度**：每個 coding agent 的 5 小時額度和每週額度各用了多少，還有多久重置。
- **全域重置**：Codex 或 Gemini 的全域重置一旦預告或生效，對應 coding agent 名稱旁邊就會出現提示，滑鼠移上去可以看詳情。

Claude Code 額度[需要設定一步](#claude-code-額度)，Kimi Code 額度預設關閉。Linux 沒有系統匣面板，點系統匣圖示會跳出選單。

<br clear="right">

## 支援的 coding agent

TokenDot 讀取下面這些資料夾。如果你改過某個 coding agent 的資料位置，請設定對應的環境變數。最後一欄是方案額度從哪裡來：

| Coding agent | 資料夾 | 環境變數 | 方案額度 |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/projects/` | `CLAUDE_CONFIG_DIR` | [需要設定一步](#claude-code-額度) |
| Codex | `~/.codex/sessions/` | `CODEX_HOME` | 來自它的 Session 檔案 |
| Antigravity | `~/.gemini/antigravity-cli/conversations/`（命令列）和 `~/.gemini/antigravity/conversations/`（應用程式） | `AGY_HOME` | Gemini 的額度，透過本機安裝的 `agy` 指令讀取 |
| Kimi Code | `~/.kimi-code/sessions/` | `KIMI_CODE_HOME` | 預設關閉。在 **設定 → Kimi Code 額度** 裡開啟後，TokenDot 用你的 Kimi Code 登入身分向 Kimi 查詢 |
| OpenCode | `~/.local/share/opencode/opencode.db` | `XDG_DATA_HOME`, `OPENCODE_DB` | — |
| DeepSeek Harness | `~/.dsh/sessions/` | `DSH_HOME` | — |

只有方案額度需要設定，其他資料都來自上面這些檔案。

OpenCode 從 2.0 版起支援。OpenCode 1.x 保存的 Session，要等 OpenCode 2 啟動一次、把它們遷移到新格式後才看得到。

第一次啟動時，TokenDot 會讀取磁碟上已有的 Session 檔案，通常只要幾秒。之後 coding agent 每寫入新的 Session，它都會跟著讀取。

TokenDot 只讀取這些檔案，不會修改，也不安裝 hook。想要支援別的 coding agent，可以到 [Discussions](https://github.com/710leo/tokendot/discussions) 提出。

## 安裝

[Releases](https://github.com/710leo/tokendot/releases) 頁面的每個版本都提供 macOS、Windows 和 Linux 的安裝檔，另附一個 `SHA256SUMS` 檔案，用來核對下載的檔案是否完整。

### macOS

需要 macOS 12 或更新版本，Apple 晶片和 Intel 晶片都支援。

1. 從 [Releases](https://github.com/710leo/tokendot/releases) 下載 `TokenDot-<version>-universal.dmg`。應用程式已簽署並通過 Apple 公證。
2. 開啟磁碟映像檔，把 TokenDot 拖進「應用程式」。
3. 開啟 TokenDot，選單列會出現今天的 Token 數。點一下開啟系統匣面板，按右鍵則有 **開啟 TokenDot** 和 **結束**。

### Windows

需要 Windows 10 或更新版本，x64 和 ARM64 都支援。

1. 從 [Releases](https://github.com/710leo/tokendot/releases) 下載 `TokenDot-<version>-windows-x64-setup.exe`，ARM64 電腦下載 `TokenDot-<version>-windows-arm64-setup.exe`。
2. 執行安裝程式。安裝程式沒有程式碼簽章，Microsoft Defender SmartScreen 可能會顯示「Windows 已保護您的電腦」，點 **其他資訊**，再點 **仍要執行** 即可。
3. 從「開始」功能表開啟 TokenDot。點一下系統匣圖示開啟系統匣面板，按右鍵則有 **開啟 TokenDot** 和 **結束**。

### Linux

Linux 版是 AppImage，有 x86_64 和 ARM64 兩個版本，在 Ubuntu 22.04 上建置，發行版不能比它更舊（需要 glibc 2.35 以上）。

1. 從 [Releases](https://github.com/710leo/tokendot/releases) 下載 `TokenDot-<version>-linux-x86_64.AppImage`，ARM64 下載 `TokenDot-<version>-linux-aarch64.AppImage`。
2. 用 `chmod +x` 加上執行權限後直接執行。啟動需要 `fusermount`，桌面系統通常已內建；如果顯示找不到，請安裝 `fuse3` 套件。

同一頁面上還有兩種架構的 `.deb` 和 `.rpm` 套件，安裝後會出現在應用程式選單裡，使用的是系統的 WebKitGTK：Debian、Ubuntu 及其衍生版用 `sudo apt install ./TokenDot-<version>-linux-amd64.deb` 安裝，在 Fedora 上用 `sudo dnf install ./TokenDot-<version>-linux-x86_64.rpm` 安裝。

Linux 沒有系統匣面板，點一下系統匣圖示會跳出選單，裡面有 **開啟 TokenDot** 和 **結束**。

## Claude Code 額度

Claude Code 不把方案額度寫進 Session 檔案，而是交給你的狀態列指令：狀態列每次重新整理時，指令會從標準輸入收到一段 JSON，裡面有 5 小時額度和每週額度的已用比例和重置時間。只有用訂閱帳號登入時才有這項資料，用 API 金鑰登入則沒有。

要讓 TokenDot 讀到它，需要讓狀態列把這段 JSON 存成檔案。最簡單的做法是交給 Claude Code：把下面這段話貼給它。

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

Claude Code 下次重新整理狀態列後，系統匣面板裡就會出現額度。如果想把檔案存到別的位置，請修改腳本裡的路徑，再到 **設定 → Claude Code 額度** 填入同一個路徑，那裡也會顯示 TokenDot 有沒有找到這個檔案。沒有這個檔案時，TokenDot 只能在請求因額度被拒絕時得知這個額度，並顯示為已用 100% 和它的重置時間。

## 和同類工具的區別

有兩個常用的開源工具涵蓋了其中一部分。TokenDot 目前支援六個 coding agent，每個都看得更細。

| | [ccusage](https://github.com/ryoppippi/ccusage) | [CodexBar](https://github.com/steipete/CodexBar) | TokenDot |
| --- | --- | --- | --- |
| 形式 | 命令列工具 | macOS 和 Linux 的選單列應用程式 | macOS、Windows 和 Linux 的桌面應用程式 |
| 涵蓋 | 約 20 種 coding agent | 約 100 個 AI 服務 | 6 個 coding agent |
| 能看什麼 | 依天、週、月或 Session 的 Token 和費用，支援 JSON 輸出 | 方案額度和重置時間 | Token、費用、速度、錯誤、方案額度、Session 和發現 |
| 資料來源 | 本機檔案 | 你已有的登入方式：OAuth、API 金鑰、瀏覽器 Cookie、命令列工具 | 本機 Session 檔案 |

以上比較依據的是 2026 年 12 月各專案的 README。

## 你的資料

TokenDot 的資料庫存的是數字：Token 數、費用、耗時和錯誤類型。為了方便尋找 Session，它還會儲存每個 Session 由 coding agent 產生的標題、工作目錄和 Session 檔案的路徑。它不會把提示和回覆複製進資料庫。開啟 Session 時，TokenDot 從 coding agent 自己的檔案裡讀取對話來顯示，並遮蔽看起來像金鑰的字串，讀完不保留。唯一的例外是開啟後的模型分析：Session 評審和報告可能引用你提示裡的短片段作為依據，每則最多 120 字元。評審 14 天後刪除，報告隨請求明細一起刪除（預設 13 個月後）；在 **設定 → 模型分析 → 刪除分析資料** 可以立即刪除。關閉模型分析不會刪除它們。

### 資料存在哪裡

| 系統 | 資料夾 |
| --- | --- |
| macOS | `~/Library/Application Support/TokenDot/` |
| Windows | `%LOCALAPPDATA%\TokenDot\` |
| Linux | `$XDG_DATA_HOME/tokendot/`，或 `~/.local/share/tokendot/` |

資料夾裡有 SQLite 資料庫 `tokendot.db`（以及它的 `-wal` 和 `-shm` 檔案），還有幾個小的快取檔案：更新過價格表時的 `prices.json`、重置提醒的快取，以及最近一次檢查更新的結果。**設定 → 資料** 裡有狀態頁的連結，可以看到資料庫的位置和從每個 coding agent 讀到了什麼。

明細資料（請求、回合、工具呼叫）預設保留 13 個月，每小時的彙總則永久保留，所以長期趨勢不會中斷。保留時間可以在 **設定 → 一般** 裡修改。

### 什麼時候連網

資料收集、圖表和發現都在你的電腦上完成。TokenDot 只在下面這些情況下連網：

| 內容 | 什麼時候 | 連到哪裡 |
| --- | --- | --- |
| Codex 全域重置提醒 | 開啟系統匣面板且有 Codex 額度時。預設開啟，可以在 **設定 → Codex 全域重置** 裡關閉。 | `codex-reset.com`，附上介面語言和時區 |
| Gemini 全域重置提醒 | 開啟系統匣面板且有 Gemini 額度時。預設開啟，可以在 **設定 → Gemini 全域重置** 裡關閉。 | `nextreset.org` |
| Gemini 額度 | 開啟系統匣面板或手動重新整理時 | 呼叫本機安裝的 `agy` 指令（`agy /usage`）查詢，由 `agy` 用它自己的登入身分連到 Google |
| Kimi Code 額度 | 預設關閉。開啟後，在開啟系統匣面板或手動重新整理時 | `api.kimi.com`，或 Kimi Code 設定檔裡的 HTTPS `base_url`（需要你先確認），使用你的 Kimi Code 登入身分 |
| 價格表 | 只在你點 **設定 → 價格表** 裡的 **更新內建價格** 時 | GitHub 上 LiteLLM 的價格檔案 |
| 檢查更新 | 開啟系統匣面板或主視窗時，每天最多一次。預設開啟，可以在 **設定 → 一般** 裡關閉。 | `api.tokendot.app`，檢查是否需要更新版本；連不上時改問 `api.github.com`。設定環境變數 `DO_NOT_TRACK=1` 時直接問 GitHub，不計數。 |
| 下載更新 | 你點 **更新** 時。在 **設定 → 一般** 裡開啟 **自動下載更新**（預設關閉）後，發現新版本時也會自動下載。 | `github.com`，下載新版本的安裝程式和更新清單，不傳送用量、Session 或帳號資訊。 |
| 模型分析 | 預設關閉。開啟後，只在你點 **產生報告** 時 | OpenAI 或 Anthropic，透過你選的 `codex` 或 `claude` 指令，使用它的登入身分 |

<details>
<summary>模型分析讀什麼、傳給誰</summary>

模型分析預設關閉，開啟後也只在你點 **產生報告** 時執行。它讀取最近 7 天裡由你發起、至少有 2 個人工回合的 Claude Code 和 Codex Session：預設全部，也可以抽樣 4 到 30 個。讀過且沒有變化的 Session 不會再傳送。每個 Session 傳送一份摘要，整份最多 8000 字元：專案名稱、開始時間和費用、你輸入的每則提示（每則最多 600 字元）、agent 用了哪類工具、各幾次、有沒有執行驗證，以及 agent 每段最後說的話（每段最多 300 字元）。看起來像金鑰的字串會先被遮蔽，但遮蔽無法保證認出所有敏感內容。摘要透過你在設定裡選的命令列工具（預設 `codex`，沒安裝 Codex 時用 `claude`）傳送給它的服務供應商 OpenAI 或 Anthropic，使用你現有的登入身分，並佔用你的方案額度。所以 Claude Code 的 Session 可能由 OpenAI 讀取，Codex 的 Session 也可能由 Anthropic 讀取。產生第一份報告前，設定頁會請你確認接收方：它列出下一份報告要讀取的全部 Session，其中任何一個 Session 的摘要都可以原封不動地查看。命令列工具變了（包括安裝 Codex 後預設改用 `codex`），或範圍從抽樣擴大到全部 Session，會再請你確認一次。

</details>

## 解除安裝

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
3. 刪除 `~/.local/share/tokendot/`（或 `$XDG_DATA_HOME/tokendot/`）；如果存在，也刪除 `~/.local/share/com.tokendot.desktop/` 和 `~/.cache/com.tokendot.desktop/`。

</details>

如果設定過 Claude Code 額度，也要還原那次修改：從狀態列腳本裡刪掉那兩行；如果當時新增了腳本來包裝原本的狀態列指令，就把 `statusLine` 改回原本的指令，再刪掉這個腳本。然後刪除它儲存的檔案。這一步也可以交給 Claude Code 做。

TokenDot 不新增登入項目、背景服務或 hook，coding agent 自己的檔案保持原樣。

## 開發

`make test` 執行 Go 和前端的單元測試，`cd web && pnpm dev` 用範例資料執行介面。

### 從原始碼建置

需要 Go 1.26 以上、Node.js 22.13 以上、pnpm 11、Rust 1.80 以上，以及 Tauri 在各系統上的相依套件（見 [Tauri 環境準備](https://v2.tauri.app/start/prerequisites/)）：macOS 上是 Xcode Command Line Tools，Windows 上是 Microsoft C++ Build Tools 和 WebView2，Linux 上是 WebKitGTK 等套件。pnpm 和 rustup 會自動切換到儲存庫裡鎖定的版本（`packageManager`、`rust-toolchain.toml`），第一次使用時下載。建置會用到 `make` 和 `bash`，在 Windows 上請在同時有這兩個指令的終端機裡執行，例如 MSYS2。

```sh
make desktop
```

產出在 `desktop/src-tauri/target/release/bundle/`：macOS 上是應用程式和磁碟映像檔，Windows 上是 `.msi` 和安裝用的 `.exe`，Linux 上是 `.deb`、`.rpm` 和 `.AppImage`。

## 回饋

問題和想法請發到 [Discussions](https://github.com/710leo/tokendot/discussions)，bug 請到 [Issues](https://github.com/710leo/tokendot/issues) 回報。如果覺得某個數字不對，**設定 → 資料** 裡的狀態頁可以看到從每個 coding agent 讀到了什麼，回報時附上會很有幫助。安全問題請依 [SECURITY.md](SECURITY.md) 裡的方式私下回報。

TokenDot 暫時不接受 Pull Request。發現 bug 或有想法，歡迎開 Issue 或到 Discussions 聊聊。

## 聲明

TokenDot 是獨立專案，與 Anthropic、OpenAI、Google、Moonshot AI、DeepSeek 和 OpenCode 的開發者沒有關聯，也未獲得它們的認可或贊助。Claude Code、Codex、Antigravity、Gemini、Kimi Code、OpenCode 和 DeepSeek Harness 是各自所有者的名稱或商標，這裡只用來說明 TokenDot 讀取哪些工具的資料。

費用是依 API 公開價格估算的，不等於你的方案或帳單實際收取的金額。DeepSeek 的模型在它平日尖峰時段以外按半價計算；中國法定節假日 DeepSeek 也按半價收費，TokenDot 按一般日期計算。全域重置提醒的資料來自 [codex-reset.com](https://codex-reset.com/) 和 [NextReset](https://nextreset.org/)，它們是獨立的社群網站，不是官方排程。

## 授權條款

TokenDot 以 [Apache License 2.0](LICENSE) 授權。內建價格表（`internal/pricing/builtin.json`）來自 [LiteLLM](https://github.com/BerriAI/litellm) 的模型價格檔案，該檔案採用 MIT 授權條款，詳見 [NOTICE](NOTICE)。安裝檔裡還包含第三方的 Go 模組、Rust crate 和 npm 套件，它們各自的授權條款都列在 [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES) 裡。Linux 的 AppImage 還包含來自 Ubuntu 的系統函式庫（GTK、WebKitGTK 等），它們各有自己的授權條款，大多是 LGPL；映像檔裡的 `usr/lib/TokenDot/SYSTEM_LIBRARIES` 列出了這些函式庫。
