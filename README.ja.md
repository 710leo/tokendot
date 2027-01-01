<div align="center">

<img src="desktop/src-tauri/icons/128x128@2x.png" width="96" alt="">

# TokenDot

### コーディングエージェントをレントゲンで見る

[![リリース](https://img.shields.io/github/v/release/710leo/tokendot?include_prereleases&label=release&color=141413)](https://github.com/710leo/tokendot/releases) [![テスト](https://img.shields.io/github/actions/workflow/status/710leo/tokendot/test.yml?branch=main&label=test)](https://github.com/710leo/tokendot/actions/workflows/test.yml) [![ライセンス](https://img.shields.io/badge/license-Apache--2.0-141413)](LICENSE) [![プラットフォーム](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-141413)](#インストール)

**[表示できること](#表示できること)** · **[対応エージェント](#対応エージェント)** · **[インストール](#インストール)** · **[他のツールとの違い](#他のツールとの違い)** · **[データの扱い](#データの扱い)**

[English](README.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md) | 日本語 | [한국어](README.ko.md)

</div>

週間制限の 1% でどれだけのトークンを使えるか、どのモデルが長く使えるか、今の周期が前の周期より少なくなっていないかを、TokenDot がモデルごとに示します。トークンがどこに使われているか、どのモデルが遅くなったか、どこで中断やエラーが起きたかもわかります。Claude Code、Codex、Antigravity、Kimi Code、OpenCode、DeepSeek Harness に対応しています。これらのエージェントを毎日、特にサブスクリプションプランで使っている方に向いています。

TokenDot が読むのは、これらのエージェントがすでに手元のマシンに書き出しているセッションファイルだけです。エージェントとの間に何かを挟む必要はなく、プロキシもフックもラッパーコマンドも API キーも要りません。アカウント登録も不要です。

![統計ページの「週間制限 1% で使える量」：週間制限 1% あたりのトークン合計、キャッシュ読み取りを除くトークン、出力、コストをモデル別に示す表と、使用制限の周期ごとの推移](site/assets/shots/ja/limit-yield.webp)

<sub>スクリーンショットとアニメーションには、組み込みのサンプルデータを使っています。</sub>

▶ [1 分間の紹介動画を見る](https://tokendot.app/ja/#film)（英語、音声あり）

TokenDot は macOS、Windows、Linux 向けのデスクトップアプリです。

| OS | 内容 | インストール |
| --- | --- | --- |
| macOS 12 以降 | 今日のトークンを表示するメニューバー項目、トレイパネル、メインウィンドウ | [ディスクイメージ](#macos) |
| Windows 10 以降 | システムトレイのアイコン、トレイパネル、メインウィンドウ | [インストーラー](#windows) |
| Linux | メインウィンドウとトレイメニュー | [AppImage](#linux) |

## 表示できること

- **週間制限 1% で使える量。** 週間制限の 1% でどれだけのトークンを使えたか、API 価格でいくら分になるかをモデルごとに計算し、使用制限の周期どうしで比べます。冒頭の画像がこの画面です。Codex は使用制限をセッションファイルに記録しているので、インストールしてすぐに過去の周期も見られます。Claude Code は[設定が 1 つ](#claude-code-のプランの使用制限)必要で、記録はその時点から始まります。数えるのはこのマシンでの使用量だけなので、同じアカウントをほかのマシンや Web 版でも使っていると、数値は実際より小さくなります。モデルを頻繁に切り替えていると、サンプルが足りないことがあります。右上の **共有** で表を画像にでき、載せるモデルを選んでから保存またはコピーします。

- **プランの使用制限。** 5 時間制限と週間制限にどれだけ近づいているかを、履歴付きで表示します。対象は Codex、Claude Code、Antigravity 経由の Gemini、Kimi Code で、それぞれに必要な設定は[対応エージェント](#対応エージェント)にまとめています。Codex や Gemini の使用制限の一斉リセットが告知されたときや実施されたときには知らせるので、残りを温存するか使い切るかを判断できます。

- **使用量とコスト。** トークンがどこに使われているかを、エージェント、モデル、プロジェクト、起動元（対話での利用、自動化、サブエージェント）別に表示し、API 価格での推定コストも出します。TokenDot は独自に履歴を保持するため、グラフでは、エージェントのセッションファイルに残っている期間より前までさかのぼれます。

- **指摘。** トークンを無駄にしたり手戻りを生んだりする習慣を、ルールで指摘します。たとえば、ファイルを読むだけのターンに最も高価なモデルを使っている場合です。指摘ごとに該当するセッションを挙げ、1 つの数値を数週間追跡するので、やり方を変えた効果があったかどうかがわかります。

  ![指摘ページ：間が空いた後に再構築されたプロンプトキャッシュと、読み取り専用のターンに使われた最上位モデル](docs/images/findings.png)

- **セッション。** セッションの中で何が起きたか。ターン、リクエスト、ツール呼び出しを 1 本のタイムラインに並べます。プロンプトと返答は、開いたときにエージェント自身のファイルから読み込み、保存しません。

- **インサイト**（任意、既定でオフ）。何が作業を遅くしていて、代わりに何を試せばよいか。提案にはそれぞれ根拠となるセッションが付き、次のレポートで効果があったかを確認します。レポートを作成すると、直近 7 日間のセッションの要約が、選んだコマンドライン（`claude` か `codex`）のプロバイダーに送られます。詳しくは[データの扱い](#データの扱い)をご覧ください。

- **速度。** どのモデルが、いつから遅くなったか。ターン時間、モデルリクエストの時間、ツール呼び出しの時間、初回トークンまでの時間を、P50 と P90 の推移で表示します。

  ![速度セクション：30 日間のモデル別ターン時間 P50](docs/images/speed.png)

- **品質。** どこで問題が起きたか。中断されたターン、API エラー、ツールの失敗を、それぞれ発生したセッションへのリンク付きで表示します。

![30 秒のツアー：モデル別の日ごとのトークン、コスト、モデル別のターン時間、中断されたターンとエラー、1 つのセッションのターンとツール呼び出し、指摘、トレイパネル](docs/images/demo-ja.gif)

## トレイパネル

<img src="docs/images/tray.png" width="300" align="right" alt="トレイパネル：今日のトークンとコスト、モデル別のトークン、Codex と Claude Code のプランの使用制限">

メニューバーまたはシステムトレイの TokenDot をクリックすると、メインウィンドウを開かずに今日の状況を確認できます。

- **今日の使用量。** ここまでのトークンと推定コストを、モデル別に表示します。
- **プランの使用制限。** エージェントごとに、5 時間制限と週間制限をどれだけ使ったかと、リセットまでの時間を表示します。
- **一斉リセット。** Codex や Gemini の使用制限の一斉リセットが告知されたときや実施されたときに、そのエージェント名の横にお知らせが出ます。カーソルを合わせると詳細が表示されます。

Claude Code の使用制限には[設定が 1 つ必要](#claude-code-のプランの使用制限)で、Kimi Code の使用制限は既定ではオフです。Linux にはトレイパネルがなく、トレイアイコンをクリックするとメニューが開きます。

<br clear="right">

## 対応エージェント

TokenDot は次のフォルダーを読みます。エージェントのデータの場所を変えている場合は、対応する環境変数を設定してください。最後の列は、プランの使用制限をどこから取得するかです。

| エージェント | フォルダー | 環境変数 | プランの使用制限 |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/projects/` | `CLAUDE_CONFIG_DIR` | [設定が 1 つ必要](#claude-code-のプランの使用制限) |
| Codex | `~/.codex/sessions/` | `CODEX_HOME` | セッションファイルから取得 |
| Antigravity | `~/.gemini/antigravity-cli/conversations/`（CLI）と `~/.gemini/antigravity/conversations/`（アプリ） | `AGY_HOME` | Gemini の使用制限を、インストール済みの `agy` コマンドを通じて取得 |
| Kimi Code | `~/.kimi-code/sessions/` | `KIMI_CODE_HOME` | 既定ではオフ。**設定 → Kimi Code の使用制限** でオンにすると、Kimi Code のログイン情報を使って Kimi に問い合わせます |
| OpenCode | `~/.local/share/opencode/opencode.db` | `XDG_DATA_HOME`, `OPENCODE_DB` | — |
| DeepSeek Harness | `~/.dsh/sessions/` | `DSH_HOME` | — |

設定が必要なのはプランの使用制限だけで、それ以外のデータはすべて上のファイルから取得します。

OpenCode はバージョン 2.0 以降に対応しています。OpenCode 1.x が保存したセッションは、OpenCode 2 を一度起動して新しい形式に移行すると表示されます。

初回起動時、TokenDot はディスク上にすでにあるセッションファイルを読み込みます。通常は数秒で終わります。その後は、エージェントが書き込む新しいセッションを追いかけて読み込みます。

TokenDot はこれらのファイルを読むだけです。変更はせず、フックもインストールしません。ほかのエージェントにも対応してほしい場合は、[Discussions](https://github.com/710leo/tokendot/discussions) でお知らせください。

## インストール

[Releases](https://github.com/710leo/tokendot/releases) ページの各リリースには、macOS、Windows、Linux 向けのインストーラーと、それらを検証するための `SHA256SUMS` ファイルがあります。

### macOS

macOS 12 以降が必要です。Apple シリコンと Intel のどちらにも対応しています。

1. [Releases](https://github.com/710leo/tokendot/releases) から `TokenDot-<version>-universal.dmg` をダウンロードします。アプリは署名済みで、Apple の公証も受けています。
2. ディスクイメージを開き、TokenDot を「アプリケーション」にドラッグします。
3. TokenDot を開きます。メニューバーに今日のトークン数が表示されます。クリックするとトレイパネルが開き、右クリックすると **TokenDot を開く** と **終了** が表示されます。

手順 1 と 2 の代わりに [Homebrew](https://brew.sh) でもインストールできます。

```sh
brew install --cask 710leo/tap/tokendot
```

### Windows

Windows 10 以降が必要です。x64 と ARM64 のどちらにも対応しています。

1. [Releases](https://github.com/710leo/tokendot/releases) から `TokenDot-<version>-windows-x64-setup.exe` をダウンロードします。ARM64 の PC では `TokenDot-<version>-windows-arm64-setup.exe` を選びます。
2. インストーラーを実行します。インストーラーはコード署名されていないため、Microsoft Defender SmartScreen が「Windows によって PC が保護されました」と表示することがあります。その場合は **詳細情報** をクリックし、続けて **実行** をクリックしてください。
3. スタートメニューから TokenDot を開きます。トレイアイコンをクリックするとトレイパネルが開き、右クリックすると **TokenDot を開く** と **終了** が表示されます。

### Linux

Linux 版は AppImage で、x86_64 用と ARM64 用があります。Ubuntu 22.04 でビルドしているため、それと同じかより新しいディストリビューション（glibc 2.35 以降）が必要です。

1. [Releases](https://github.com/710leo/tokendot/releases) から `TokenDot-<version>-linux-x86_64.AppImage` をダウンロードします。ARM64 では `TokenDot-<version>-linux-aarch64.AppImage` を選びます。
2. `chmod +x` で実行権限を付けて実行します。起動には `fusermount` が必要です。デスクトップ環境にはたいてい入っていますが、見つからないと表示された場合は `fuse3` パッケージをインストールしてください。

同じページには、両方のアーキテクチャ向けの `.deb` と `.rpm` パッケージもあります。インストールするとアプリケーションメニューに追加され、システムの WebKitGTK を使います。Debian、Ubuntu とその派生ディストリビューションでは `sudo apt install ./TokenDot-<version>-linux-amd64.deb`、Fedora では `sudo dnf install ./TokenDot-<version>-linux-x86_64.rpm` でインストールします。

Linux にはトレイパネルがありません。トレイアイコンをクリックすると、**TokenDot を開く** と **終了** のメニューが開きます。

## コマンドラインと Skill（開発版）

デスクトップアプリを初めて開くと、TokenDot が `tokendot` コマンドを自動で用意します。アプリを起動したままターミナルで `tokendot usage --days 7 --json` を実行すると、直近 7 日間の使用量を確認できます。コマンドが見つからない場合は **設定 → コマンドラインと Skill** でフルパスと PATH の設定方法を確認してください。

指摘やセッションで **エージェント用にコピー** をクリックし、質問を Claude Code、Codex などのエージェントに貼り付けます。プロンプトには TokenDot のデータディレクトリにある `skills/tokendot/SKILL.md` のパスが含まれます。エージェントの設定は変更されません。`tokendot guide` でも手順を確認できます。セッションのタイトルやプロンプトを含め、エージェントが読み取った内容は会話とともに提供元に送信されます。

## Claude Code のプランの使用制限

Claude Code は、プランの使用制限をセッションファイルに書き込みません。代わりに、ステータスラインのコマンドに渡します。ステータスラインが更新されるたびに、コマンドは標準入力で JSON を受け取ります。そこには、5 時間制限と週間制限をどれだけ使ったかと、いつリセットされるかが含まれています。この情報が渡されるのはサブスクリプションでログインしている場合だけで、API キーでログインしている場合は渡されません。

TokenDot がこれを読めるようにするには、ステータスラインでこの JSON をファイルに保存する必要があります。いちばん簡単なのは Claude Code に任せる方法です。次の内容を Claude Code に貼り付けてください。

```text
Claude Code のステータスラインを設定して、入力を TokenDot 用にも保存するようにしてください。
1. ~/.claude/settings.json（CLAUDE_CONFIG_DIR 環境変数が設定されている場合は $CLAUDE_CONFIG_DIR/settings.json）で statusLine の設定を探してください。
2. ステータスラインがまだない場合は、標準入力を /tmp/claude-statusline-last.json に保存して "Claude Code" と出力する ~/.claude/statusline.sh を作成し、実行権限を付けて、"statusLine": {"type": "command", "command": "~/.claude/statusline.sh"} を設定してください。
3. ステータスラインがシェルスクリプトを実行している場合は、そのスクリプトの先頭に次の 2 行を追加してください。スクリプトがすでに input=$(cat) で標準入力を読んでいる場合は、1 行目は省きます。標準入力は 1 回しか読めないため、スクリプト内でその後に標準入力を読んでいる箇所は、代わりに $input を使うように変えてください。
   input=$(cat)
   printf '%s' "$input" > /tmp/claude-statusline-last.json
4. それ以外のもの（インラインのコマンド、npx パッケージ、別の言語のスクリプト）を実行している場合は、新しいシェルスクリプト（そのファイルがまだなければ ~/.claude/statusline.sh）を作成し、同じ方法で標準入力を保存してから、$input を元のコマンドにパイプで渡してください。statusLine はその新しいスクリプトを指すようにします。
ステータスラインの表示内容はそのままにし、他の設定は変えないでください。最後に、小さな JSON をステータスラインのコマンドにパイプで渡して、問題なく動くことと /tmp/claude-statusline-last.json が書き出されたことを確認し、何を変えたかを教えてください。
```

<details>
<summary>手動で設定する</summary>

ステータスラインのスクリプトの先頭に、次の 2 行を追加します。

```sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
```

スクリプトがすでに `input=$(cat)` で標準入力を読んでいる場合は、2 行目だけを追加します。標準入力は 1 回しか読めないため、スクリプト内でその後に標準入力を読んでいた箇所は、代わりに `$input` を使うようにしてください。

ステータスラインのスクリプトがまだない場合は、`~/.claude/statusline.sh` を作成します。

```sh
#!/bin/sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
echo "Claude Code"    # ステータスラインに表示したい内容
```

`chmod +x ~/.claude/statusline.sh` で実行権限を付け、`~/.claude/settings.json` に次の内容を追加します。

```json
{
  "statusLine": { "type": "command", "command": "~/.claude/statusline.sh" }
}
```

</details>

次に Claude Code がステータスラインを更新すると、トレイパネルに使用制限が表示されます。ファイルを別の場所に保存したい場合は、スクリプト内のパスを変更し、同じパスを **設定 → Claude Code の使用制限** に入力してください。そこでは、TokenDot がファイルを見つけられたかどうかも確認できます。ファイルがない場合、TokenDot が使用制限を知るのは、その使用制限に達してリクエストが拒否されたときだけです。そのときは、使用率 100% としてリセット時刻とともに表示されます。

## 他のツールとの違い

よく使われているこれらのオープンソースのツールは、TokenDot と機能が一部重なります。TokenDot が現在対応しているのは 6 つのコーディングエージェントで、使用制限でどれだけ使えるか、何が遅いか、どこで問題が起きたかに重点を置いています。

| | [ccusage](https://github.com/ccusage/ccusage) | [CodexBar](https://github.com/steipete/CodexBar) | [Token Monitor](https://github.com/Javis603/token-monitor) | TokenDot |
| --- | --- | --- | --- | --- |
| 形態 | コマンドラインツール | macOS と Linux 向けのメニューバーアプリ | macOS、Windows、Linux 向けのデスクトップアプリ | macOS、Windows、Linux 向けのデスクトップアプリ |
| 表示内容 | 日、週、月、セッションごとのトークンとコスト、JSON 出力 | プランの使用制限、リセット時刻、残高、支出 | トークン、コスト、プランの使用制限、セッション。複数デバイスで同期 | 週間制限 1% で使える量、トークンとコスト、速度の推移、中断とエラー、プランの使用制限、セッション、指摘 |
| データの取得元 | ローカルファイル | 既存のログイン：OAuth、API キー、ブラウザーの Cookie、コマンドラインツール | ローカルファイル。使用制限は各サービスのログインか API キー | ローカルのセッションファイル。Gemini の使用制限は `agy` 経由、Kimi Code の使用制限は既存のログイン（既定でオフ） |

この比較は、2026 年 12 月時点の各プロジェクトの README に基づいています。

## データの扱い

TokenDot のデータベースに保存するのは、トークン数、コスト、所要時間、エラーの種類といった数値です。セッションを探せるように、エージェントが付けた各セッションのタイトル、作業ディレクトリ、セッションファイルのパスも保存します。プロンプトや返答をデータベースにコピーすることはありません。セッションを開くと、TokenDot はエージェント自身のファイルから会話を読み込み、秘密情報らしき文字列をマスクしたうえで表示します。読み込んだ内容は保存しません。唯一の例外は、モデル分析をオンにした場合です。セッションの評価とレポートには、根拠としてプロンプトの短い抜粋（各 120 文字まで）が含まれることがあります。評価は 14 日後に、レポートはリクエストの詳細データと一緒に（既定では 13 か月後に）削除され、**設定 → モデル分析 → 分析データを削除** ですぐに削除することもできます。モデル分析をオフにしても、これらは削除されません。

### データの保存場所

| OS | フォルダー |
| --- | --- |
| macOS | `~/Library/Application Support/TokenDot/` |
| Windows | `%LOCALAPPDATA%\TokenDot\` |
| Linux | `$XDG_DATA_HOME/tokendot/`、または `~/.local/share/tokendot/` |

このフォルダーには、SQLite データベースの `tokendot.db`（とその `-wal` ファイル、`-shm` ファイル）と、小さなキャッシュファイルがあります。キャッシュファイルは、価格表を更新した場合の `prices.json`、リセットのお知らせのキャッシュ、最後のアップデート確認の結果です。**設定 → データ** からリンクしているステータスページでは、データベースの場所と、各エージェントから読み取った内容を確認できます。

セッション名やパスを含めずに、[Claude Code のトークン数をプロジェクト別・モデル別にエクスポートする方法](docs/usage-export.md)（英語）。

詳細データ（リクエスト、ターン、ツール呼び出し）は既定で 13 か月保持し、1 時間ごとの集計は無期限に保持するため、長期の推移は途切れません。保持期間は **設定 → 一般** で変更できます。

### インターネットに接続するとき

収集、グラフ、指摘は、すべて手元のマシン上で処理します。TokenDot がインターネットに接続するのは次の場合だけです。

| 内容 | タイミング | 接続先 |
| --- | --- | --- |
| Codex 一斉リセットのお知らせ | トレイパネルを開いたときに、Codex の使用制限がある場合。既定でオンで、**設定 → Codex 一斉リセット** でオフにできます。 | `codex-reset.com`（UI の言語とタイムゾーンを送信） |
| Gemini 一斉リセットのお知らせ | トレイパネルを開いたときに、Gemini の使用制限がある場合。既定でオンで、**設定 → Gemini 一斉リセット** でオフにできます。 | `nextreset.org` |
| Gemini の使用制限 | トレイパネルを開いたとき、または使用制限を再取得したとき | インストール済みの `agy` コマンド（`agy /usage`）を呼び出して照会。`agy` が自身のログイン情報で Google に問い合わせます |
| Kimi Code の使用制限 | 既定でオフ。オンにすると、トレイパネルを開いたとき、または使用制限を再取得したとき。 | `api.kimi.com`、または確認済みの場合は Kimi Code の設定にある HTTPS の `base_url`（Kimi Code のログイン情報を使用） |
| 価格表 | **設定 → 価格** で **組み込み価格を更新** をクリックしたときだけ | GitHub 上の LiteLLM の価格ファイル |
| アップデートの確認 | トレイパネルかメインウィンドウを開いたとき（1 日 1 回まで）。既定でオンで、**設定 → 一般** でオフにできます。 | `api.tokendot.app`（新しいバージョンがあるかを確認。つながらないときは `api.github.com`）。環境変数 `DO_NOT_TRACK=1` を設定すると GitHub に直接問い合わせ、カウントされません。 |
| 更新情報 | **更新内容を確認** を押したとき。取得済みの場合は通信しません。 | `github.com` から該当バージョンのマニフェストを取得します。内容の確認だけではインストーラーはダウンロードされません。 |
| アップデートのダウンロード | **今すぐ更新** をクリックしたとき。**設定 → 一般** で **アップデートを自動でダウンロード**（既定でオフ）をオンにすると、新しいバージョンが見つかった時点でも自動でダウンロードします。 | `github.com`（新しいバージョンのインストーラーと更新マニフェストをダウンロード。使用量、セッション、アカウントの情報は送信しません） |
| モデル分析 | 既定でオフ。オンにすると、**レポートを作成** をクリックしたときだけ。 | OpenAI か Anthropic（選んだ `codex` か `claude` のコマンド経由で、そのコマンドのログイン情報を使用） |

<details>
<summary>モデル分析が読む内容と送信先</summary>

モデル分析は既定でオフで、オンにしても実行するのは **レポートを作成** をクリックしたときだけです。読むのは、直近 7 日間に自分で始め、自分のターンが 2 つ以上ある Claude Code と Codex のセッションです。既定ではすべてを読みますが、4～30 件のサンプルに絞ることもできます。一度読んでその後変更のないセッションは、再び送信しません。

セッションごとに最大 8,000 文字の要約を送ります。内容は、プロジェクト名、開始時刻とコスト、入力した各プロンプト（各 600 文字まで）、エージェントがどの種類のツールを何回使ったか、検証を実行したかどうか、各ターンでエージェントが最後に述べた内容（各 300 文字まで）です。秘密情報らしき文字列は先にマスクしますが、マスクですべてを見つけられるとは限りません。

要約は、設定で選んだコマンドライン（既定は `codex`、Codex がインストールされていなければ `claude`）を通じて、そのプロバイダーである OpenAI か Anthropic に既存のログイン情報で送られ、プランの使用量に加算されます。そのため、Claude Code のセッションを OpenAI が、Codex のセッションを Anthropic が読むこともあります。最初のレポートの前に、設定で送信先の確認を求めます。設定には次のレポートで読むすべてのセッションが一覧表示され、どのセッションの要約も、送信される内容そのままで確認できます。コマンドラインが変わったとき（Codex をインストールして既定が `codex` に切り替わった場合を含む）や、範囲がサンプルからすべてのセッションに広がったときは、もう一度確認を求めます。

</details>

## アンインストール

開発版は、Homebrew でインストールした場合も含め、**設定 → コマンドラインと Skill** に **コマンドを削除** が表示されていれば、先にクリックしてください。Skill は以下の手順でアプリのデータと一緒に削除されます。

<details>
<summary>macOS</summary>

1. TokenDot を終了します。メニューバーの項目を右クリックし、**終了** を選びます。
2. `/Applications/TokenDot.app` を削除します。
3. データとアプリの設定を削除します。

   ```sh
   rm -rf ~/Library/Application\ Support/TokenDot
   rm -rf ~/Library/WebKit/com.tokendot.desktop ~/Library/Caches/com.tokendot.desktop
   rm -f ~/Library/Preferences/com.tokendot.desktop.plist
   ```

Homebrew でインストールした場合は、`brew uninstall --zap --cask tokendot` で 3 つの手順をまとめて行えます。

</details>

<details>
<summary>Windows</summary>

1. TokenDot を終了します。トレイアイコンを右クリックし、**終了** を選びます。
2. **設定 → アプリ** で TokenDot をアンインストールします。
3. `%LOCALAPPDATA%\TokenDot\` と `%LOCALAPPDATA%\com.tokendot.desktop\` を削除します。

</details>

<details>
<summary>Linux</summary>

1. トレイメニューから TokenDot を終了します。
2. インストールしたパッケージを削除するか、AppImage を削除します。
3. `~/.local/share/tokendot/`（または `$XDG_DATA_HOME/tokendot/`）を削除し、`~/.local/share/com.tokendot.desktop/` と `~/.cache/com.tokendot.desktop/` があればそれも削除します。

</details>

Claude Code のプランの使用制限を設定していた場合は、その変更も元に戻してください。ステータスラインのスクリプトから、追加した 2 行を削除します。元のステータスラインのコマンドをラップする新しいスクリプトを作成していた場合は、`statusLine` を元のコマンドに戻し、そのスクリプトを削除します。最後に、スクリプトが保存したファイルを削除します。この作業も Claude Code に任せられます。

TokenDot はログイン項目、バックグラウンドサービス、フックを追加しません。エージェント自身のファイルも元のままです。

## 開発

`make test` で Go と Web のユニットテストを実行し、`cd web && pnpm dev` でサンプルデータを使ってインターフェースを起動できます。

### ソースからビルド

Go 1.26 以降、Node.js 22.13 以降、pnpm 11、Rust 1.80 以降に加えて、お使いの OS で Tauri が必要とするもの（[Tauri の前提条件](https://v2.tauri.app/start/prerequisites/)）が必要です。macOS では Xcode Command Line Tools、Windows では Microsoft C++ Build Tools と WebView2、Linux では WebKitGTK と関連パッケージです。pnpm と rustup は、リポジトリで固定しているバージョン（`packageManager`、`rust-toolchain.toml`）に自動で切り替わり、初回使用時にダウンロードします。ビルドには `make` と `bash` を使います。Windows では、MSYS2 など両方が使えるシェルから実行してください。

```sh
make desktop
```

成果物は `desktop/src-tauri/target/release/bundle/` に出力されます。macOS ではアプリとディスクイメージ、Windows では `.msi` とセットアップ用の `.exe`、Linux では `.deb`、`.rpm`、`.AppImage` パッケージです。

## フィードバック

質問やアイデアは [Discussions](https://github.com/710leo/tokendot/discussions) へ、バグは [Issues](https://github.com/710leo/tokendot/issues) へお寄せください。数値がおかしいと思ったら、**設定 → データ** のステータスページで各エージェントから読み取った内容を確認できます。報告の際に添えていただけると助かります。セキュリティの問題は、[SECURITY.md](SECURITY.md) に書かれた方法で非公開で報告してください。

バグ修正やドキュメント改善のプルリクエストは歓迎します。新機能、UI の変更、別のエージェントへの対応については、コードを書き始める前に Issues や Discussions で方向性をご相談ください。

## 免責事項

TokenDot は独立したプロジェクトです。Anthropic、OpenAI、Google、Moonshot AI、DeepSeek、OpenCode の開発元とは提携しておらず、これらの企業による承認や支援も受けていません。Claude Code、Codex、Antigravity、Gemini、Kimi Code、OpenCode、DeepSeek Harness は各所有者の名称または商標であり、ここでは TokenDot がどのツールのデータを読むかを示すためだけに使っています。

コストは API の公開価格に基づく推定値であり、プランや請求書で実際に請求される金額ではありません。DeepSeek のモデルは、平日のピーク時間帯以外は DeepSeek の半額で計算します。DeepSeek は中国の祝日も半額ですが、TokenDot は通常の日として計算します。一斉リセットのお知らせは、独立したコミュニティサイトである [codex-reset.com](https://codex-reset.com/) と [NextReset](https://nextreset.org/) のデータに基づいており、公式のスケジュールではありません。

## ライセンス

TokenDot は [Apache License 2.0](LICENSE) のもとで公開しています。組み込みの価格表（`internal/pricing/builtin.json`）は、MIT ライセンスの [LiteLLM](https://github.com/BerriAI/litellm) のモデル価格ファイルに基づいています。詳しくは [NOTICE](NOTICE) をご覧ください。インストーラーには、サードパーティの Go モジュール、Rust クレート、npm パッケージも含まれており、それぞれのライセンスとともに [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES) に記載しています。Linux の AppImage には、Ubuntu のシステムライブラリ（GTK、WebKitGTK など）もそれぞれのライセンス（主に LGPL）で含まれており、イメージ内の `usr/lib/TokenDot/SYSTEM_LIBRARIES` に一覧があります。
