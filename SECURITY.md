# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**, or go straight to <https://github.com/710leo/tokendot/security/advisories/new>. Please do not open a public issue, discussion or pull request for a security problem.

Include the TokenDot version (shown on the status page under **Settings → Data**), your operating system, and the steps that show the problem. Leave out real session content, keys and tokens; made-up values that show the pattern are enough.

## Supported versions

Fixes go into the latest release only. Update to it before reporting.

## Scope

TokenDot runs on your own machine. Reports are in scope when they break one of these properties:

- **Session files.** TokenDot reads the session files that Claude Code, Codex, Antigravity, Kimi Code, OpenCode and DeepSeek Harness write on your machine, and never writes to them. Its database keeps numbers, titles and paths, not prompt or reply text. If you turn on model analysis, its reviews and reports may quote prompt excerpts of up to 120 characters each; Settings can delete them.
- **Local API.** The core serves its interface and HTTP API on 127.0.0.1 only. Every request needs an access token, which the desktop app generates at each start; requests addressed to another host name are refused, and so are writes from another origin. Another website, or another machine on your network, should not be able to read or change anything through it.
- **Showing a session.** When you open a session, the conversation is read from the agent's file, strings that look like secrets (API keys, tokens, passwords, private keys) are masked, and nothing is kept.
- **Kimi Code login.** TokenDot reads the Kimi Code login token only after you turn on the Kimi Code limits query in Settings, and sends it only to the usage endpoint shown there: `api.kimi.com`, or the HTTPS `base_url` from Kimi Code's own config once you confirm it. Kimi Code itself sends the same token to that address. TokenDot stores only the used percentages and reset times, not the token.
- **Network and commands.** TokenDot connects to the internet and runs other programs only in the cases listed under "Your data" in the [README](README.md), and the desktop app opens only a fixed list of external links.

Out of scope: vulnerabilities in the agents themselves or in the services TokenDot contacts, and attacks that already require running code as your user account, which can read the agents' files directly. Masking is pattern-based, so a secret format it does not recognize is a regular bug: report it as an issue with a made-up example.
