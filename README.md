<div align="center">

<img src=".github/assets/banner.png" alt="zettaw.ai" width="564">

# zettaw aicli

[![release](https://img.shields.io/github/v/release/zettawlab/aicli?logo=github)](https://github.com/zettawlab/aicli/releases)
[![license](https://img.shields.io/github/license/zettawlab/aicli)](LICENSE)
[![go](https://img.shields.io/badge/go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)

</div>

CLI for [zettaw.ai](https://zettaw.ai) — the ai credit layer for your coding agents. Sign in, check usage and plan, browse model prices, and launch [Claude Code](https://claude.com/claude-code) through your zettaw account.

## quick install

```sh
curl -fsSL https://cli.zettaw.ai/install.sh | sh
```

## what it does

- **login** — OAuth2 device-code flow against the zettaw IdP; tokens persist between runs, so you sign in once. Login also creates this device's API key (`cli@<hostname>#<deviceid>`, 90-day expiry, rotated automatically), stored with the tokens
- **usage** — credit balance, how much of each plan's included usage is used and when the plan ends, and a daily token chart for the last 30 days. `e` turns extra usage on or off (asks `y/n`): with it on, credit pays for what your plans cannot
- **plans** — the plans you hold, with when each ends or renews, and the others on sale with price, length and models. Enter on a held plan turns auto-renew on or off (asks `y/n`); enter on another opens its checkout in the browser
- **models** — model catalog with input/output prices and what pays for each: a plan or credit. Any model can be chosen; for one outside your plans it offers to turn on extra usage
- **api key** — shows this device's key (masked, `s` to reveal), its status, last use, and expiry
- **agents** — supported coding agents (Claude Code, Codex CLI, OpenCode, Goose) with install status; enter launches one against the zettaw proxy using this device's key
- **cache** — [rtk](https://github.com/rtk-ai/rtk) results: tokens saved (with an estimate at the chosen model's input price) and which agents use it; enter on an agent previews what `rtk init` would change and asks `y/n` before applying
- **logout** — deletes this device's key and clears the stored session

Single-box TUI (Bubble Tea): banner up top, vertical option list, content below. Keys: `tab`/`↑↓` move · `enter` choose · `q` twice (or `ctrl+c`) quit.

## install

One-line installer (macOS / Linux) — downloads the latest released binary, verifies its checksum, installs to `/usr/local/bin`. Docs live at [cli.zettaw.ai](https://cli.zettaw.ai):

    curl -fsSL https://cli.zettaw.ai/install.sh | sh

Check the installed version with `zettaw --version`.

Override the install dir or pin a version:

    curl -fsSL https://cli.zettaw.ai/install.sh | ZETTAW_INSTALL_DIR=~/.local/bin ZETTAW_VERSION=v1.1.2 sh

With [Go](https://go.dev) 1.26+:

    go install github.com/zettawlab/aicli/cmd/zettaw@latest

Or build from a checkout:

    just build
    ./bin/zettaw

## development

[just](https://github.com/casey/just) is the command runner:

    just          # list recipes
    just run      # run the CLI in place
    just build    # compile to bin/zettaw
    just check    # go vet + go test
    just fmt      # gofmt the tree
    just tidy     # go mod tidy + verify
    just release  # cross-compile darwin/linux amd64/arm64
    just clean    # remove bin/

### configuration

Defaults are baked in; environment variables override for local development:

| variable            | purpose                      |
| ------------------- | ---------------------------- |
| `ZETTAW_API_URL`    | Console API base URL         |
| `ZETTAW_PROXY_URL`  | Agent proxy base URL         |
| `ZETTAW_CONSOLE_URL` | Web console (plan checkout) |
| `ZETTAW_ISSUER`     | OIDC issuer URL              |
| `ZETTAW_CLIENT_ID`  | OAuth client id              |
| `ZETTAW_AUDIENCE`   | API resource indicator       |

Tokens persist at `$(UserConfigDir)/zettaw/credentials.json` (0600).

## license

[GNU AGPL-3.0](LICENSE) © Zettaw. Free to use, study, and modify — including commercially — but anyone who distributes a modified version (or offers it as a network service) must release its source under AGPL-3.0.
