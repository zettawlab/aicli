<div align="center">

# zettaw aicli

**The AI credit layer for your coding agents, in your terminal.**

[![release](https://img.shields.io/github/v/release/zettawlab/aicli?logo=github)](https://github.com/zettawlab/aicli/releases)
[![license](https://img.shields.io/github/license/zettawlab/aicli)](LICENSE)
[![go](https://img.shields.io/badge/go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)

<a href="https://cli.zettaw.ai"><img src=".github/assets/preview.webp" alt="The zettaw terminal app, cycling through its usage, packages, models, agents and cache tabs" width="720"></a>

<sub>Example data. Click through the tabs yourself at <a href="https://cli.zettaw.ai">cli.zettaw.ai</a>.</sub>

</div>

`zettaw` is the command line for [zettaw.ai](https://zettaw.ai). Sign in once, see what your packages and credit have left, compare model prices, and launch Claude Code, Codex, Pi or Goose through your zettaw account, with no provider keys to manage.

## Supported agents

<p align="center">
<a href="https://code.claude.com/docs"><img src=".github/assets/agents/claude.svg" alt="Claude Code: code.claude.com/docs" width="368" height="96"></a>
<a href="https://developers.openai.com/codex/cli"><img src=".github/assets/agents/codex.svg" alt="Codex CLI: developers.openai.com/codex/cli" width="368" height="96"></a>
<br>
<a href="https://pi.dev/docs"><img src=".github/assets/agents/pi.svg" alt="Pi: pi.dev/docs" width="368" height="96"></a>
<a href="https://goose-docs.ai/"><img src=".github/assets/agents/goose.svg" alt="Goose: goose-docs.ai" width="368" height="96"></a>
</p>

Install the agent itself first; the `agents` tab shows the command, and `c` copies it. The proxy does not translate between API formats, so not every model works with every agent.

## Quick start

```sh
curl -fsSL https://cli.zettaw.ai/install.sh | sh
zettaw
```

1. **Sign in.** Choose `login` and confirm the code in your browser.
2. **Pick a model** in the `models` tab.
3. **Launch an agent** from the `agents` tab, or [straight from your shell](#from-the-command-line) with `zettaw claude`.

You need a package or credit to send requests. Buy a package from the `packages` tab, which opens the checkout in your browser.

## The tabs

| Tab | What it does |
| --- | --- |
| **login** | Signs you in through your browser. The session lasts between runs. |
| **usage** | Shows your credit, how much of each package is left, how many resets it still has, when it ends or renews, and your daily tokens for the last 30 days. `e` turns [extra usage](#what-pays-for-a-request) on or off. |
| **packages** | Lists the packages you hold and the others on sale, with price, length, resets and models. `enter` turns auto-renew on or off for a package you hold, and opens the checkout for any other. |
| **models** | Lists every model with its prices and what would pay for it. `enter` makes it the model your agents use. |
| **api key** | Shows this device's key, its status, last use and expiry. The key stays masked until you press `s`; `c` copies it. |
| **agents** | Shows which agents are installed. `enter` launches one in this terminal. |
| **cache** | Shows the tokens [rtk](https://github.com/rtk-ai/rtk) has saved you, and sets it up for an agent. |
| **logout** | Deletes this device's key and clears the session. |

Anything that changes your billing or an agent's configuration asks `y/n` first.

### Keys

| Key | Action |
| --- | --- |
| `↑` `↓` or `k` `j` | Move |
| `→` or `enter` | Open a tab, or act on the selected row |
| `←` or `esc` | Back to the menu |
| `r` | Refresh |
| `pgup` `pgdn` | Page through a tab that does not fit the terminal |
| `q` twice, or `ctrl+c` | Quit |

## From the command line

The everyday parts of the app also work as commands, for scripts and quick checks.

| Command | What it does |
| --- | --- |
| `zettaw login` | Signs you in: prints a link and a code, and opens your browser. |
| `zettaw logout` | Deletes this device's key and clears the session, without asking first. |
| `zettaw usage` | Shows your credit, what is left of each package, and your tokens for the last 30 days. |
| `zettaw packages` | Lists the packages you hold and the others on sale. |
| `zettaw models` | Lists every model with its prices and what would pay for it. |
| `zettaw models use <model>` | Makes it the model your agents use, as `enter` does in the app. |
| `zettaw <agent>` | [Runs an agent](#running-an-agent). |

`usage`, `packages` and `models` take `--json`:

```sh
zettaw models --json | jq -r '.[] | select(.paid_by == "package") | .id'
```

Buying a package, auto-renew and extra usage stay in the app, where you confirm each change.

All of these except `zettaw <agent>` are new after v1.2.1.

### Running an agent

`zettaw <agent>` runs an agent without opening the app. The agents are `claude`, `codex`, `pi` and `goose`.

```sh
zettaw claude                              # the model you chose in the app
zettaw claude --model opus-5-6             # another model, for this run only
zettaw claude -p "explain this repo"       # no agent UI either: print the answer and exit
zettaw codex exec "fix the failing test"
zettaw pi -p "explain this repo"
zettaw goose run -t "fix the failing test"
```

- `--model`, or `-m`, comes right after the agent's name. It takes a model id, or any part of one that matches a single model: `opus-5-6` finds `claude-opus-5-6`. If several match, zettaw lists them and exits.
- Everything after that goes to the agent unchanged. Put `--` first to pass the agent an option that zettaw would take, as in `zettaw claude -- --model <id>`.
- zettaw prints only to stderr and exits with the agent's own exit code, so this works in scripts and pipes. Errors in zettaw's own options exit with 2.

`zettaw <agent>` is new in v1.2.1.

## What pays for a request

| You have | Model in your packages | Any other model |
| --- | --- | --- |
| A package | The package. While its usage is used up, requests are refused. | Refused |
| A package, with extra usage on | The package, then your credit | Your credit |
| Only credit | — | Your credit |

Free models cost nothing, but are only open to accounts that hold a package or have paid for one before.

Some packages come with resets: once the usage is used up, you get all of it again. Resets are a few hours apart at least, so you may have to wait for the next one. Packages longer than 30 days start over with full usage and all their resets every 30 days.

With auto-renew on, a package is bought again from your credit when its period is over. A package of 30 days or less is also over once its usage and resets are used up, so it can be charged again within a day.

## Installing

The installer supports macOS and Linux on amd64 and arm64. It downloads the latest release, verifies its sha256 checksum, and installs to `/usr/local/bin`, asking for your password if it needs to.

| Variable | Effect |
| --- | --- |
| `ZETTAW_INSTALL_DIR` | Install directory. Default `/usr/local/bin`. |
| `ZETTAW_VERSION` | Release tag to install. Default is the latest release. |

```sh
curl -fsSL https://cli.zettaw.ai/install.sh | ZETTAW_INSTALL_DIR=~/.local/bin sh
```

With [Go](https://go.dev) 1.26 or newer:

```sh
go install github.com/zettawlab/aicli/cmd/zettaw@latest
```

### Updating

```sh
zettaw upgrade
```

This installs the latest release over the binary you are running, after checking its checksum. The app tells you when a new version is out: it asks GitHub once at each start. Set `ZETTAW_NO_UPDATE_CHECK=1` to turn that off.

`zettaw upgrade` is new after v1.1.16. To update an older version, run the installer again.

### Uninstalling

To uninstall, choose `logout` in the app to delete this device's key, then remove the binary.

## Your credentials

Signing in creates one API key for this device, named `cli@<hostname>#<deviceid>`. It expires after 90 days and is replaced automatically. The session and the key are stored in `zettaw/credentials.json` in your user config directory (`~/Library/Application Support` on macOS, `~/.config` on Linux), readable only by you.

## Development

You need Go 1.26+ and [just](https://github.com/casey/just).

```sh
just run          # run the CLI in place
just build        # compile to bin/zettaw
just check        # go vet and go test
just fmt          # gofmt the tree
just release-dry  # build a release locally, without publishing
just release      # tag and push a patch release (or: minor, major)
```

Environment variables override the built-in endpoints:

| Variable | Purpose |
| --- | --- |
| `ZETTAW_API_URL` | Console API base URL |
| `ZETTAW_PROXY_URL` | Agent proxy base URL |
| `ZETTAW_CONSOLE_URL` | Web console, for package checkout |
| `ZETTAW_ISSUER` | OIDC issuer URL |
| `ZETTAW_CLIENT_ID` | OAuth client id |
| `ZETTAW_AUDIENCE` | API resource indicator |

## License

[GNU AGPL-3.0](LICENSE) © Zettaw. Free to use, study and modify, including commercially. Anyone who distributes a modified version, or offers it as a network service, must release its source under AGPL-3.0.
