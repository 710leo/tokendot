<div align="center">

<img src="desktop/src-tauri/icons/128x128@2x.png" width="96" alt="">

# TokenDot

### 코딩 에이전트를 엑스레이로 들여다보세요

[![릴리스](https://img.shields.io/github/v/release/710leo/tokendot?include_prereleases&label=release&color=141413)](https://github.com/710leo/tokendot/releases) [![테스트](https://img.shields.io/github/actions/workflow/status/710leo/tokendot/test.yml?branch=main&label=test)](https://github.com/710leo/tokendot/actions/workflows/test.yml) [![라이선스](https://img.shields.io/badge/license-Apache--2.0-141413)](LICENSE) [![플랫폼](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux-141413)](#설치)

**[보여 주는 것](#보여-주는-것)** · **[지원하는 에이전트](#지원하는-에이전트)** · **[설치](#설치)** · **[비슷한 도구와의 차이](#비슷한-도구와의-차이)** · **[내 데이터](#내-데이터)**

[English](README.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | 한국어

</div>

주간 한도 1%로 토큰을 얼마나 쓸 수 있는지, 어떤 모델이 더 오래 가는지, 이번 주기가 지난 주기보다 줄었는지 TokenDot이 모델별로 보여 줍니다. 토큰이 어디에 쓰이는지, 어느 모델이 느려졌는지, 어디서 중단과 오류가 생겼는지도 볼 수 있습니다. Claude Code, Codex, Antigravity, Kimi Code, OpenCode, DeepSeek Harness를 지원합니다. 이 에이전트들을 매일, 특히 구독 요금제로 쓰는 분께 맞습니다.

TokenDot은 에이전트가 이미 내 컴퓨터에 기록하고 있는 세션 파일만 읽습니다. 그래서 에이전트와 나 사이에 따로 끼워 넣을 것이 없습니다. 프록시도, 훅도, 래퍼 명령도, API 키도 필요 없고, 계정을 만들 필요도 없습니다.

![통계 페이지의 "주간 한도 1%로 쓸 수 있는 양": 주간 한도 1%당 토큰 합계, 캐시 읽기를 뺀 토큰, 출력, 비용을 모델별로 보여 주는 표와 한도 주기별 추이](site/assets/shots/ko/limit-yield.webp)

<sub>스크린샷과 애니메이션은 기본 제공 샘플 데이터를 사용합니다.</sub>

▶ [1분 소개 영상 보기](https://tokendot.app/ko/#film)(영어, 소리 있음)

TokenDot은 macOS, Windows, Linux용 데스크톱 앱입니다.

| 시스템 | 제공 형태 | 설치 |
| --- | --- | --- |
| macOS 12 이상 | 오늘의 토큰을 보여 주는 메뉴 막대 항목, 트레이 패널, 메인 창 | [디스크 이미지](#macos) |
| Windows 10 이상 | 시스템 트레이 아이콘, 트레이 패널, 메인 창 | [설치 프로그램](#windows) |
| Linux | 메인 창과 트레이 메뉴 | [AppImage](#linux) |

## 보여 주는 것

- **주간 한도 1%로 쓸 수 있는 양.** 주간 한도 1%로 토큰을 얼마나 썼는지, API 가격으로 얼마어치인지 모델별로 계산하고 한도 주기끼리 비교합니다. 맨 위의 이미지가 이 화면입니다. Codex는 한도를 세션 파일에 기록하므로 설치하면 바로 지난 주기도 볼 수 있습니다. Claude Code는 [설정 한 단계](#claude-code-요금제-한도)가 필요하며, 그때부터 기록됩니다. 이 기기의 사용량만 세므로, 같은 계정을 다른 기기나 웹에서도 쓰면 수치가 실제보다 작게 나옵니다. 모델을 자주 바꿔 쓰면 표본이 부족할 수 있습니다. 오른쪽 위의 **공유**를 누르면 표를 이미지로 만들 수 있으며, 넣을 모델을 고른 뒤 저장하거나 복사합니다.

- **요금제 한도.** 5시간 한도와 주간 한도까지 얼마나 남았는지 기록과 함께 보여 줍니다. Codex, Claude Code, Antigravity를 통한 Gemini, Kimi Code를 지원하며, 에이전트별로 필요한 설정은 [지원하는 에이전트](#지원하는-에이전트)에 정리했습니다. Codex나 Gemini 한도의 일괄 초기화가 예고되거나 적용되면 알려 주므로, 남은 한도를 아낄지 쓸지 정할 수 있습니다.

- **사용량과 비용.** 토큰이 어디에 쓰이는지 에이전트, 모델, 프로젝트, 출처(직접 사용, 자동화, 서브에이전트)별로 보여 주고, API 가격 기준으로 비용을 추정합니다. TokenDot은 기록을 따로 보관하므로, 차트에서는 에이전트의 세션 파일에 남아 있는 기간보다 더 이전까지 볼 수 있습니다.

- **발견 사항.** 파일만 읽는 턴에 가장 비싼 모델을 쓰는 것처럼, 토큰을 낭비하거나 재작업을 부르는 습관을 규칙으로 찾아냅니다. 발견 사항마다 해당 세션을 보여 주고 지표 하나를 몇 주 동안 추적하므로, 방식을 바꾼 효과가 있었는지 확인할 수 있습니다.

  ![발견 사항 페이지: 유휴 후 재구축된 프롬프트 캐시, 읽기 전용 턴에 쓰인 최상위 모델](docs/images/findings.png)

- **세션.** 세션 안에서 무슨 일이 있었는지 보여 줍니다. 턴, 요청, 도구 호출이 하나의 타임라인에 놓입니다. 프롬프트와 응답은 세션을 열 때 에이전트의 파일에서 읽으며, 저장하지 않습니다.

- **인사이트**(선택, 기본값은 꺼짐). 무엇이 작업을 늦추는지, 대신 무엇을 해 볼지 알려 줍니다. 제안마다 근거가 된 세션을 함께 보여 주고, 다음 리포트에서 효과가 있었는지 확인합니다. 리포트를 생성하면 최근 7일 세션의 요약이 직접 고른 `claude` 또는 `codex` CLI의 공급사로 전송됩니다. [내 데이터](#내-데이터)를 참고하세요.

- **속도.** 어느 모델이 언제부터 느려졌는지 보여 줍니다. 턴 시간, 모델 요청 시간, 도구 호출 시간, 첫 토큰까지 걸린 시간을 기간에 따른 P50과 P90으로 볼 수 있습니다.

  ![속도 섹션: 30일간 모델별 턴 시간 P50](docs/images/speed.png)

- **품질.** 어디서 문제가 생겼는지 보여 줍니다. 중단된 턴, API 오류, 도구 실패를 보여 주며, 항목마다 발생한 세션으로 바로 이동할 수 있습니다.

![30초 둘러보기: 모델별 일일 토큰, 비용, 모델별 턴 시간, 중단된 턴과 오류, 한 세션의 턴과 도구 호출, 발견 사항, 트레이 패널](docs/images/demo-ko.gif)

## 트레이 패널

<img src="docs/images/tray.png" width="300" align="right" alt="트레이 패널: 오늘의 토큰과 비용, 모델별 토큰, Codex와 Claude Code 요금제 한도">

메뉴 막대나 시스템 트레이의 TokenDot을 클릭하면 메인 창을 열지 않고도 오늘의 상황을 볼 수 있습니다.

- **오늘의 사용량.** 지금까지의 토큰과 추정 비용을 모델별로 나눠 보여 줍니다.
- **요금제 한도.** 에이전트마다 5시간 한도와 주간 한도를 얼마나 썼는지, 초기화까지 얼마나 남았는지 보여 줍니다.
- **한도 일괄 초기화.** Codex나 Gemini 한도의 일괄 초기화가 예고되거나 적용되면 해당 에이전트 이름 옆에 알림이 나타납니다. 마우스를 올리면 자세한 내용이 보입니다.

Claude Code 한도는 [설정 한 단계가 필요](#claude-code-요금제-한도)하고, Kimi Code 한도는 기본값이 꺼짐입니다. Linux에는 트레이 패널이 없으며, 트레이 아이콘을 누르면 메뉴가 열립니다.

<br clear="right">

## 지원하는 에이전트

TokenDot은 다음 폴더를 읽습니다. 에이전트의 데이터를 다른 곳으로 옮겼다면 해당 환경 변수를 설정하세요. 마지막 열은 요금제 한도를 어디서 가져오는지입니다.

| 에이전트 | 폴더 | 환경 변수 | 요금제 한도 |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/projects/` | `CLAUDE_CONFIG_DIR` | [설정 한 단계 필요](#claude-code-요금제-한도) |
| Codex | `~/.codex/sessions/` | `CODEX_HOME` | 세션 파일에서 가져옴 |
| Antigravity | `~/.gemini/antigravity-cli/conversations/`(CLI)와 `~/.gemini/antigravity/conversations/`(앱) | `AGY_HOME` | Gemini 한도를 설치된 `agy` 명령으로 읽음 |
| Kimi Code | `~/.kimi-code/sessions/` | `KIMI_CODE_HOME` | 기본값은 꺼짐. **설정 → Kimi Code 한도**에서 켜면 내 Kimi Code 로그인 정보로 Kimi에 조회 |
| OpenCode | `~/.local/share/opencode/opencode.db` | `XDG_DATA_HOME`, `OPENCODE_DB` | — |
| DeepSeek Harness | `~/.dsh/sessions/` | `DSH_HOME` | — |

설정이 필요한 것은 요금제 한도뿐이며, 나머지 데이터는 모두 위 파일에서 가져옵니다.

OpenCode는 2.0 버전부터 지원합니다. OpenCode 1.x가 저장한 세션은 OpenCode 2를 한 번 실행해 새 형식으로 옮긴 뒤에 보입니다.

처음 실행하면 TokenDot은 디스크에 이미 있는 세션 파일을 읽으며, 보통 몇 초 걸립니다. 그 뒤에는 에이전트가 새 세션을 기록하는 대로 따라 읽습니다.

TokenDot은 이 파일들을 읽기만 합니다. 파일을 바꾸지 않으며 훅도 설치하지 않습니다. 다른 에이전트도 지원되면 좋겠다면 [Discussions](https://github.com/710leo/tokendot/discussions)에 남겨 주세요.

## 설치

[Releases](https://github.com/710leo/tokendot/releases) 페이지의 각 릴리스에는 macOS, Windows, Linux용 설치 파일과, 내려받은 파일을 검증할 수 있는 `SHA256SUMS` 파일이 있습니다.

### macOS

macOS 12 이상이 필요하며, Apple silicon과 Intel을 모두 지원합니다.

1. [Releases](https://github.com/710leo/tokendot/releases)에서 `TokenDot-<version>-universal.dmg` 파일을 내려받습니다. 앱은 서명과 공증을 거쳤습니다.
2. 디스크 이미지를 열고 TokenDot을 응용 프로그램 폴더로 드래그합니다.
3. TokenDot을 엽니다. 메뉴 막대에 오늘의 토큰 수가 나타납니다. 클릭하면 트레이 패널이 열리고, 오른쪽 클릭하면 **TokenDot 열기**와 **종료**가 나옵니다.

1, 2단계 대신 [Homebrew](https://brew.sh)로 설치할 수도 있습니다.

```sh
brew install --cask 710leo/tap/tokendot
```

### Windows

Windows 10 이상이 필요하며, x64와 ARM64를 모두 지원합니다.

1. [Releases](https://github.com/710leo/tokendot/releases)에서 `TokenDot-<version>-windows-x64-setup.exe` 파일을 내려받습니다. ARM64 PC에서는 `TokenDot-<version>-windows-arm64-setup.exe` 파일을 받으세요.
2. 설치 프로그램을 실행합니다. 설치 프로그램에는 코드 서명이 없어서 Microsoft Defender SmartScreen이 "Windows의 PC 보호"라고 표시할 수 있습니다. **추가 정보**를 클릭한 다음 **실행**을 클릭하세요.
3. 시작 메뉴에서 TokenDot을 엽니다. 트레이 아이콘을 클릭하면 트레이 패널이 열리고, 오른쪽 클릭하면 **TokenDot 열기**와 **종료**가 나옵니다.

### Linux

Linux용은 AppImage이며, x86_64용과 ARM64용이 있습니다. Ubuntu 22.04에서 빌드하므로 그와 같거나 더 최신인 배포판(glibc 2.35 이상)이 필요합니다.

1. [Releases](https://github.com/710leo/tokendot/releases)에서 `TokenDot-<version>-linux-x86_64.AppImage` 파일을 내려받습니다. ARM64에서는 `TokenDot-<version>-linux-aarch64.AppImage` 파일을 받으세요.
2. `chmod +x`로 실행 가능하게 만든 뒤 실행합니다. 실행하려면 `fusermount`가 있어야 합니다. 데스크톱 시스템에는 대개 들어 있으며, 찾을 수 없다고 나오면 `fuse3` 패키지를 설치하세요.

같은 페이지에 두 아키텍처용 `.deb`와 `.rpm` 패키지도 있습니다. 설치하면 애플리케이션 메뉴에 추가되고 시스템의 WebKitGTK를 사용합니다. Debian, Ubuntu 및 파생 배포판에서는 `sudo apt install ./TokenDot-<version>-linux-amd64.deb`, Fedora에서는 `sudo dnf install ./TokenDot-<version>-linux-x86_64.rpm` 명령으로 설치합니다.

Linux에는 트레이 패널이 없습니다. 트레이 아이콘을 누르면 **TokenDot 열기**와 **종료**가 있는 메뉴가 열립니다.

## CLI와 Skill(개발 버전)

데스크톱 앱을 처음 열면 TokenDot이 `tokendot` 명령을 자동으로 준비합니다. 앱을 실행한 상태에서 터미널에 `tokendot usage --days 7 --json`을 입력하면 지난 7일간의 사용량을 볼 수 있습니다. 명령을 찾을 수 없으면 **설정 → CLI와 Skill**에서 전체 경로와 PATH 설정 방법을 확인하세요.

발견 사항이나 세션에서 **에이전트용으로 복사**를 누르고 Claude Code, Codex 등 코딩 에이전트에 질문을 붙여 넣으세요. 프롬프트에 TokenDot 데이터 폴더 안의 `skills/tokendot/SKILL.md` 경로가 포함됩니다. 에이전트 설정은 변경되지 않습니다. `tokendot guide`로도 사용법을 볼 수 있습니다. 세션 제목과 프롬프트 등 에이전트가 읽은 내용은 대화와 함께 에이전트 제공사에 전송됩니다.

## Claude Code 요금제 한도

Claude Code는 요금제 한도를 세션 파일에 기록하지 않고, 대신 상태 표시줄 명령에 넘깁니다. 상태 표시줄이 갱신될 때마다 명령은 표준 입력으로 JSON 페이로드를 받는데, 여기에 5시간 한도와 주간 한도의 사용량과 초기화 시각이 들어 있습니다. 이 값은 구독 계정으로 로그인했을 때만 전달되고, API 키로 로그인하면 전달되지 않습니다.

TokenDot이 이 값을 읽으려면 상태 표시줄이 그 페이로드를 파일로 저장해야 합니다. 가장 쉬운 방법은 Claude Code에게 맡기는 것입니다. 아래 내용을 Claude Code에 붙여 넣으세요.

```text
TokenDot이 읽을 수 있도록 Claude Code 상태 표시줄이 입력도 저장하게 설정해 주세요.
1. ~/.claude/settings.json(CLAUDE_CONFIG_DIR 환경 변수가 설정되어 있으면 $CLAUDE_CONFIG_DIR/settings.json)에서 statusLine 설정을 찾으세요.
2. 상태 표시줄이 없으면, 표준 입력을 /tmp/claude-statusline-last.json에 저장하고 "Claude Code"를 출력하는 ~/.claude/statusline.sh를 만들어 실행 권한을 주고, "statusLine": {"type": "command", "command": "~/.claude/statusline.sh"}로 설정하세요.
3. 상태 표시줄이 셸 스크립트를 실행한다면 그 스크립트 맨 위에 아래 두 줄을 추가하세요. 스크립트가 이미 input=$(cat)으로 표준 입력을 읽고 있다면 첫 줄은 빼세요. 표준 입력은 한 번만 읽을 수 있으므로, 스크립트에서 그 뒤에 표준 입력을 읽는 부분은 $input을 쓰도록 바꿔야 합니다.
   input=$(cat)
   printf '%s' "$input" > /tmp/claude-statusline-last.json
4. 그 밖의 것(인라인 명령, npx 패키지, 다른 언어로 된 스크립트)을 실행한다면 새 셸 스크립트를 만드세요. 이름은 ~/.claude/statusline.sh로 하되, 그 파일이 이미 있으면 다른 이름을 쓰세요. 이 스크립트는 같은 방식으로 표준 입력을 저장한 다음 $input을 원래 명령에 파이프로 넘깁니다. statusLine이 새 스크립트를 가리키게 하세요.
상태 표시줄에 표시되는 내용은 그대로 유지하고, 다른 설정은 바꾸지 마세요. 그런 다음 작은 JSON 객체를 상태 표시줄 명령에 파이프로 넘겨 여전히 실행되는지, /tmp/claude-statusline-last.json이 만들어졌는지 확인하고, 무엇을 바꿨는지 알려 주세요.
```

<details>
<summary>직접 설정하기</summary>

상태 표시줄 스크립트 맨 위에 다음 두 줄을 추가하세요.

```sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
```

스크립트가 이미 `input=$(cat)`으로 표준 입력을 읽고 있다면 두 번째 줄만 추가하세요. 표준 입력은 한 번만 읽을 수 있으므로, 스크립트에서 그 뒤에 표준 입력을 읽던 부분은 `$input`을 쓰도록 바꿔야 합니다.

상태 표시줄 스크립트가 아직 없다면 `~/.claude/statusline.sh` 파일을 만드세요.

```sh
#!/bin/sh
input=$(cat)
printf '%s' "$input" > /tmp/claude-statusline-last.json
echo "Claude Code"    # 상태 표시줄에 보여 줄 내용
```

`chmod +x ~/.claude/statusline.sh`로 실행 권한을 준 다음, `~/.claude/settings.json` 파일에 다음 내용을 추가하세요.

```json
{
  "statusLine": { "type": "command", "command": "~/.claude/statusline.sh" }
}
```

</details>

Claude Code가 다음에 상태 표시줄을 갱신하면 트레이 패널에 한도가 나타납니다. 파일을 다른 곳에 저장하려면 스크립트의 경로를 바꾸고 **설정 → Claude Code 한도**에 같은 경로를 입력하세요. 이곳에서 TokenDot이 파일을 찾았는지도 볼 수 있습니다. 파일이 없으면 TokenDot은 요청이 한도에 걸려 거부되었을 때만 그 한도를 알 수 있으며, 이때 한도는 초기화 시각과 함께 100% 사용으로 표시됩니다.

## 비슷한 도구와의 차이

널리 쓰이는 이 오픈 소스 도구들은 TokenDot과 기능이 일부 겹칩니다. TokenDot은 현재 코딩 에이전트 여섯 개를 지원하며, 한도로 얼마나 쓸 수 있는지, 무엇이 느린지, 어디서 문제가 생겼는지에 집중합니다.

| | [ccusage](https://github.com/ccusage/ccusage) | [CodexBar](https://github.com/steipete/CodexBar) | [Token Monitor](https://github.com/Javis603/token-monitor) | TokenDot |
| --- | --- | --- | --- | --- |
| 형태 | CLI 도구 | macOS와 Linux용 메뉴 막대 앱 | macOS, Windows, Linux용 데스크톱 앱 | macOS, Windows, Linux용 데스크톱 앱 |
| 보여 주는 것 | 일, 주, 월, 세션별 토큰과 비용, JSON 출력 지원 | 요금제 한도, 초기화 시각, 잔액, 지출 | 토큰, 비용, 요금제 한도, 세션, 여러 기기 간 동기화 | 주간 한도 1%로 쓸 수 있는 양, 토큰과 비용, 속도 추이, 중단과 오류, 요금제 한도, 세션, 발견 사항 |
| 데이터 출처 | 로컬 파일 | 이미 갖고 있는 로그인: OAuth, API 키, 브라우저 쿠키, CLI 도구 | 로컬 파일, 한도는 각 서비스의 로그인이나 API 키 | 로컬 세션 파일, Gemini 한도는 `agy`, Kimi Code 한도는 기존 로그인(기본값은 꺼짐) |

이 비교는 2026년 12월 기준 각 프로젝트의 README를 바탕으로 합니다.

## 내 데이터

TokenDot의 데이터베이스에는 숫자가 저장됩니다. 토큰 수, 비용, 소요 시간, 오류 유형입니다. 세션을 찾을 수 있도록 에이전트가 붙인 세션 제목, 작업 디렉터리, 세션 파일 경로도 보관합니다. 프롬프트나 응답은 데이터베이스에 복사하지 않습니다. 세션을 열면 TokenDot은 에이전트의 파일에서 대화를 읽어 와, 비밀 정보로 보이는 문자열을 가린 뒤 보여 줍니다. 읽은 내용은 보관하지 않습니다. 유일한 예외는 모델 분석을 켰을 때입니다. 세션 평가와 리포트에는 근거로 프롬프트의 짧은 발췌가 들어갈 수 있으며, 각각 최대 120자입니다. 평가는 14일 뒤에, 리포트는 요청 세부 기록과 함께(기본 13개월 뒤에) 삭제되며, **설정 → 모델 분석 → 분석 데이터 삭제**에서 바로 삭제할 수 있습니다. 모델 분석을 꺼도 이 데이터는 삭제되지 않습니다.

### 데이터 저장 위치

| 시스템 | 폴더 |
| --- | --- |
| macOS | `~/Library/Application Support/TokenDot/` |
| Windows | `%LOCALAPPDATA%\TokenDot\` |
| Linux | `$XDG_DATA_HOME/tokendot/` 또는 `~/.local/share/tokendot/` |

이 폴더에는 SQLite 데이터베이스인 `tokendot.db`(및 `-wal`, `-shm` 파일)와 작은 캐시 파일 몇 개가 있습니다. 가격표를 업데이트했다면 생기는 `prices.json`, 초기화 알림 캐시, 마지막 업데이트 확인 결과입니다. **설정 → 데이터**에서 상태 페이지로 가면 데이터베이스 위치와 각 에이전트에서 읽은 내용을 볼 수 있습니다.

세션 제목이나 경로 없이 [프로젝트와 모델별로 Claude Code 토큰 수 내보내기](docs/usage-export.md)(영어).

세부 기록(요청, 턴, 도구 호출)은 기본적으로 13개월간 보관하고, 시간별 합계는 계속 보관하므로 장기 추이가 끊기지 않습니다. 보관 기간은 **설정 → 일반**에서 바꿀 수 있습니다.

### 인터넷에 연결하는 경우

수집, 차트, 발견 사항은 모두 내 컴퓨터에서 처리됩니다. TokenDot은 다음 경우에만 인터넷에 연결합니다.

| 항목 | 시점 | 연결 대상 |
| --- | --- | --- |
| Codex 한도 일괄 초기화 알림 | Codex 한도가 있는 상태에서 트레이 패널을 열 때. 기본값은 켜짐이며, **설정 → Codex 한도 일괄 초기화**에서 끌 수 있습니다. | `codex-reset.com`, UI 언어와 시간대 포함 |
| Gemini 한도 일괄 초기화 알림 | Gemini 한도가 있는 상태에서 트레이 패널을 열 때. 기본값은 켜짐이며, **설정 → Gemini 한도 일괄 초기화**에서 끌 수 있습니다. | `nextreset.org` |
| Gemini 한도 | 트레이 패널을 열거나 새로고침할 때 | 설치된 `agy` 명령(`agy /usage`)을 호출해 조회. `agy`가 자체 로그인 정보로 Google에 요청 |
| Kimi Code 한도 | 기본값은 꺼짐. 켜면 트레이 패널을 열거나 새로고침할 때 | `api.kimi.com` 또는 내가 확인한 Kimi Code 설정의 HTTPS `base_url`, Kimi Code 로그인 정보 사용 |
| 가격표 | **설정 → 가격**에서 **기본 제공 가격 업데이트**를 클릭할 때만 | GitHub에 있는 LiteLLM의 가격 파일 |
| 업데이트 확인 | 트레이 패널이나 메인 창을 열 때, 하루 최대 한 번. 기본값은 켜짐이며, **설정 → 일반**에서 끌 수 있습니다. | `api.tokendot.app`, 새 버전이 있는지 확인. 연결되지 않으면 `api.github.com`에 문의합니다. 환경 변수 `DO_NOT_TRACK=1`을 설정하면 GitHub에 바로 문의하며 집계되지 않습니다. |
| 변경 사항 | **업데이트 보기**를 누를 때. 이미 내용을 가져온 경우 다시 요청하지 않습니다. | `github.com`에서 해당 버전의 업데이트 매니페스트를 읽습니다. 변경 사항을 확인하는 것만으로는 설치 파일을 다운로드하지 않습니다. |
| 업데이트 다운로드 | **지금 업데이트**를 클릭할 때. **설정 → 일반**에서 **업데이트 자동 다운로드**(기본값은 꺼짐)를 켜면 새 버전을 찾았을 때도 자동으로 다운로드합니다. | `github.com`, 새 버전의 설치 파일과 업데이트 매니페스트 다운로드. 사용량, 세션, 계정 정보는 보내지 않습니다. |
| 모델 분석 | 기본값은 꺼짐. 켜면 **리포트 생성**을 클릭할 때만 | OpenAI 또는 Anthropic, 직접 고른 `codex` 또는 `claude` 명령을 거치며 그 명령의 로그인 정보 사용 |

<details>
<summary>모델 분석이 읽는 내용과 받는 곳</summary>

모델 분석은 기본적으로 꺼져 있고, 켜더라도 **리포트 생성**을 클릭할 때만 실행됩니다. 최근 7일간 직접 시작했고 내 턴이 2개 이상인 Claude Code와 Codex 세션을 읽습니다. 기본값은 전체이며, 4~30개만 샘플링할 수도 있습니다. 이미 읽었고 그 뒤 바뀌지 않은 세션은 다시 보내지 않습니다.

세션마다 최대 8,000자의 요약을 보냅니다. 요약에는 프로젝트 이름, 시작 시각과 비용, 직접 입력한 각 프롬프트(각 최대 600자), 에이전트가 어떤 종류의 도구를 몇 번 썼는지, 검증을 실행했는지, 각 턴에서 에이전트가 마지막으로 한 말(각 최대 300자)이 들어갑니다. 비밀 정보로 보이는 문자열은 먼저 가리지만, 이 방식으로 민감한 내용을 모두 걸러 낼 수는 없습니다.

요약은 설정에서 고른 CLI(기본값은 `codex`, Codex가 설치되어 있지 않으면 `claude`)를 거쳐 그 공급사인 OpenAI 또는 Anthropic으로 기존 로그인 정보를 써서 전송되며, 요금제 한도를 사용합니다. 따라서 Claude Code 세션을 OpenAI가, Codex 세션을 Anthropic이 읽을 수도 있습니다. 첫 리포트를 만들기 전에 설정에서 받는 곳을 확인하도록 요청합니다. 설정 화면에는 다음 리포트가 읽을 세션이 모두 나열되고, 어느 세션이든 요약을 전송될 그대로 볼 수 있습니다. CLI가 바뀌거나(Codex를 설치해 기본값이 `codex`로 바뀐 경우 포함) 범위가 샘플에서 전체 세션으로 넓어지면 다시 확인을 요청합니다.

</details>

## 제거

개발 버전은 Homebrew로 설치한 경우에도 **설정 → CLI와 Skill**에 **명령 제거** 버튼이 있으면 먼저 눌러 주세요. 아래 단계에서 앱 데이터를 삭제하면 Skill도 함께 삭제됩니다.

<details>
<summary>macOS</summary>

1. TokenDot을 종료합니다. 메뉴 막대 항목을 오른쪽 클릭하고 **종료**를 선택합니다.
2. `/Applications/TokenDot.app` 앱을 삭제합니다.
3. 데이터와 앱 설정을 삭제합니다.

   ```sh
   rm -rf ~/Library/Application\ Support/TokenDot
   rm -rf ~/Library/WebKit/com.tokendot.desktop ~/Library/Caches/com.tokendot.desktop
   rm -f ~/Library/Preferences/com.tokendot.desktop.plist
   ```

Homebrew로 설치했다면 `brew uninstall --zap --cask tokendot` 명령으로 세 단계를 한 번에 처리할 수 있습니다.

</details>

<details>
<summary>Windows</summary>

1. TokenDot을 종료합니다. 트레이 아이콘을 오른쪽 클릭하고 **종료**를 선택합니다.
2. **설정 → 앱**에서 TokenDot을 제거합니다.
3. `%LOCALAPPDATA%\TokenDot\` 폴더와 `%LOCALAPPDATA%\com.tokendot.desktop\` 폴더를 삭제합니다.

</details>

<details>
<summary>Linux</summary>

1. 트레이 메뉴에서 TokenDot을 종료합니다.
2. 설치한 패키지를 제거하거나 AppImage 파일을 삭제합니다.
3. `~/.local/share/tokendot/`(또는 `$XDG_DATA_HOME/tokendot/`) 폴더를 삭제하고, `~/.local/share/com.tokendot.desktop/` 폴더와 `~/.cache/com.tokendot.desktop/` 폴더가 있으면 함께 삭제합니다.

</details>

Claude Code 요금제 한도를 설정했다면 그 변경도 되돌리세요. 상태 표시줄 스크립트에서 추가한 두 줄을 지우세요. 원래 상태 표시줄 명령을 감싸려고 새 스크립트를 만들었다면 `statusLine`이 다시 원래 명령을 가리키게 하고 그 스크립트를 삭제하세요. 그런 다음 스크립트가 저장한 파일을 삭제하세요. 이 작업도 Claude Code에게 맡길 수 있습니다.

TokenDot은 로그인 항목, 백그라운드 서비스, 훅을 추가하지 않으며, 에이전트의 파일도 원래 그대로입니다.

## 개발

`make test`는 Go와 웹 단위 테스트를 실행하고, `cd web && pnpm dev`는 샘플 데이터로 인터페이스를 실행합니다.

### 소스에서 빌드

Go 1.26 이상, Node.js 22.13 이상, pnpm 11, Rust 1.80 이상과 함께, 시스템별로 Tauri에 필요한 것([Tauri 사전 요구 사항](https://v2.tauri.app/start/prerequisites/))이 필요합니다. macOS에서는 Xcode Command Line Tools, Windows에서는 Microsoft C++ Build Tools와 WebView2, Linux에서는 WebKitGTK와 관련 패키지입니다. pnpm과 rustup은 저장소가 고정한 버전(`packageManager`, `rust-toolchain.toml`)으로 전환하며, 처음 사용할 때 내려받습니다. 빌드에는 `make`와 `bash`를 쓰므로, Windows에서는 MSYS2처럼 둘 다 있는 셸에서 실행하세요.

```sh
make desktop
```

결과물은 `desktop/src-tauri/target/release/bundle/` 폴더에 생깁니다. macOS에서는 앱과 디스크 이미지, Windows에서는 `.msi`와 설치용 `.exe`, Linux에서는 `.deb`, `.rpm`, `.AppImage` 패키지입니다.

## 피드백

질문과 아이디어는 [Discussions](https://github.com/710leo/tokendot/discussions)에, 버그는 [Issues](https://github.com/710leo/tokendot/issues)에 남겨 주세요. 숫자가 이상해 보이면 **설정 → 데이터**의 상태 페이지에서 각 에이전트에서 읽은 내용을 볼 수 있으니, 보고할 때 함께 알려 주시면 도움이 됩니다. 보안 문제는 [SECURITY.md](SECURITY.md)에 설명된 방법으로 비공개로 알려 주세요.

버그 수정이나 문서 개선을 위한 풀 리퀘스트는 언제든 환영합니다. 새 기능, UI 변경, 다른 에이전트 지원은 코드를 작성하기 전에 Issues나 Discussions에서 먼저 방향을 논의해 주세요.

## 면책 조항

TokenDot은 독립 프로젝트입니다. Anthropic, OpenAI, Google, Moonshot AI, DeepSeek, OpenCode 개발사와 제휴 관계가 없으며, 이들의 보증이나 후원을 받지 않습니다. Claude Code, Codex, Antigravity, Gemini, Kimi Code, OpenCode, DeepSeek Harness는 각 소유자의 이름 또는 상표이며, 여기서는 TokenDot이 어떤 도구를 읽는지 밝히기 위해서만 사용합니다.

비용은 API 정가 기준 추정치이며, 요금제나 청구서의 실제 금액이 아닙니다. DeepSeek 모델은 평일 피크 시간대가 아니면 DeepSeek의 반값으로 계산합니다. DeepSeek는 중국 공휴일에도 반값을 받지만, TokenDot은 평일로 계산합니다. 한도 일괄 초기화 알림은 독립 커뮤니티 사이트인 [codex-reset.com](https://codex-reset.com/)과 [NextReset](https://nextreset.org/)에서 가져오며, 공식 일정이 아닙니다.

## 라이선스

TokenDot은 [Apache License 2.0](LICENSE)에 따라 배포됩니다. 기본 제공 가격표(`internal/pricing/builtin.json`)는 MIT 라이선스를 따르는 [LiteLLM](https://github.com/BerriAI/litellm)의 모델 가격 파일을 바탕으로 만들었습니다. [NOTICE](NOTICE)를 참고하세요. 설치 파일에는 서드파티 Go 모듈, Rust 크레이트, npm 패키지도 들어 있으며, 각각의 라이선스는 [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES)에 정리되어 있습니다. Linux AppImage에는 Ubuntu의 시스템 라이브러리(GTK, WebKitGTK 등)도 각자의 라이선스(대부분 LGPL)에 따라 들어 있으며, 이미지 안의 `usr/lib/TokenDot/SYSTEM_LIBRARIES`에 목록이 있습니다.
