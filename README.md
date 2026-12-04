# zettaw code

CLI for [zettaw.ai](https://zettaw.ai) — the ai credit layer for your coding agents. Sign in, check usage and plan, browse model prices, and launch [Claude Code](https://claude.com/claude-code) through your zettaw account.

## what it does

- **login** — OAuth2 device-code flow against the zettaw IdP; tokens persist between runs, so you sign in once. Login also creates this device's API key (`cli@<hostname>#<deviceid>`, 90-day expiry, rotated automatically), stored with the tokens
- **usage** — credit balance, plan details, and the plan's rolling/weekly/monthly usage windows
- **models** — model catalog with input/output prices
- **api key** — shows this device's key (masked, `s` to reveal), its status, last use, and expiry
- **agents** — supported coding agents (Claude Code, Codex CLI, OpenCode, Goose) with install status; enter launches one against the zettaw proxy using this device's key
- **logout** — deletes this device's key and clears the stored session

Single-box TUI (Bubble Tea): banner up top, vertical option list, content below. Keys: `tab`/`↑↓` move · `enter` choose · `q` twice (or `ctrl+c`) quit.

## install

Requires Go 1.26+.

    go install github.com/zettawlab/code/cmd/zettaw@latest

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
| `ZETTAW_ISSUER`     | OIDC issuer URL              |
| `ZETTAW_CLIENT_ID`  | OAuth client id              |
| `ZETTAW_AUDIENCE`   | API resource indicator       |

Tokens persist at `$(UserConfigDir)/zettaw/credentials.json` (0600).
