# zapx — command line tool for ZAP-Hosting ZapX

`zapx` manages your ZAP-Hosting ZapX services from the terminal: order vServers, start/stop/reinstall them, take snapshots, edit the firewall and SSH keys, and cancel them again. It talks to the ZapX customer API (`/api/v1`) and is built on [zapx-go](https://github.com/zaphosting/zapx-go).

```console
$ zapx vserver list
ID                         NUMBER  NAME   STATUS   IPV4           OS                    REGION
cmxoocpum0pzu4tmx1zqmkyka  326     web-1  running  203.0.113.20   Debian 12 EN - 64bit  Frankfurt / Eygelshoven
```

## Install

Binaries for Linux, macOS and Windows (amd64 and arm64) are attached to each [release](https://github.com/zaphosting/zapx-cli/releases). With a package manager:

```sh
brew install zaphosting/tap/zapx          # macOS / Linux

scoop bucket add zaphosting https://github.com/zaphosting/scoop-bucket
scoop install zapx                         # Windows
```

On macOS, Homebrew is the easiest way. If you download the archive with a browser instead, macOS blocks the program ("Apple could not verify ..."), because the binaries are not notarized by Apple yet. Remove the download flag once:

```sh
xattr -d com.apple.quarantine ./zapx
```

From source (Go 1.26+):

```sh
go install github.com/zaphosting/zapx-cli/cmd/zapx@latest
```

## Log in

Create an API token in the ZapX dashboard under **Settings → API Access**. For everything in this README the token needs the `vserver.*` permissions and, for ordering, the account permissions `orders.view` and `orders.create`. API access needs an active ZapX Pass (any tier).

```sh
zapx login                       # prompts for the token, checks it, stores it in context "default"
zapx login --name work           # several accounts: one context each
zapx context list
zapx context use work
zapx me                          # shows the token and its permissions
```

The token is stored in `<user config dir>/zapx/config.toml` (Linux: `~/.config/zapx/config.toml`) with mode 0600. Alternatively set `ZAPX_TOKEN` (and optionally `ZAPX_ENDPOINT`), e.g. in CI:

```sh
ZAPX_TOKEN=zapx_... zapx vserver list -o json
```

## Order a vServer

```sh
zapx plans                       # vServer plans and prices
zapx regions                     # where they can be ordered
zapx vserver templates           # OS templates (ids)

zapx vserver order --plan vps-4gb --cycle monthly --region de-egh \
  --template <template-id> --name web-1 --hostname web-1 --ssh-key <key-id>
```

The command always shows the price preview first and asks before ordering (`--yes` skips the question, `--preview` only shows the price). Because of the right of withdrawal it also asks whether the service should start right away; in scripts pass `--request-immediate-start` if you agree, otherwise most orders are refused. It charges the default payment method of your account, then waits until the vServer is running and prints its IP addresses. If the connection drops, retry with the printed `--idempotency-key`: the API returns the first order instead of creating a second one. `zapx vserver order-status <order-id> --wait` resumes waiting, `zapx orders` lists your orders.

## Everyday commands

```sh
zapx services list                         # all services of the account
zapx vserver show web-1                    # id, dashboard number or exact name
zapx vserver start|stop|restart web-1      # waits for the operation (--no-wait returns at once)
zapx vserver reinstall web-1 --template <template-id>   # deletes data and snapshots, keeps the firewall
zapx vserver reinstall web-1 --reset-firewall           # also removes all firewall rules
zapx vserver rescue enable|disable web-1
zapx vserver rename web-1 "Web 1"

zapx vserver snapshot list web-1
zapx vserver snapshot create web-1 beforeupdate --description "before apt upgrade"
zapx vserver snapshot rollback web-1 beforeupdate        # leaves the server stopped if taken without RAM
zapx vserver snapshot delete web-1 beforeupdate

zapx ssh-key create laptop --public-key-file ~/.ssh/id_ed25519.pub
zapx ssh-key list
zapx vserver ssh-key assign web-1 <key-id>

zapx vserver firewall show web-1
zapx vserver firewall rule add web-1 --macro SSH --source 203.0.113.0/24
zapx vserver firewall rule add web-1 --proto tcp --dport 25565 --comment minecraft
zapx vserver firewall rule move web-1 2 1
zapx vserver firewall rule delete web-1 2
zapx vserver firewall options web-1 on --policy-in DROP --policy-out ACCEPT
```

Snapshots need free backup slots, which come with a ZapX Pass.

## Cancel

```sh
zapx vserver billing web-1          # current term, auto-renew, notice period
zapx vserver cancel web-1           # ends at the end of the paid term
zapx vserver revoke-cancel web-1    # changed your mind
```

A vServer cannot be deleted immediately through the API; it keeps running until the end of the term.

## Output and scripting

- `-o json` prints machine-readable JSON for every command.
- Destructive commands (order, reinstall, rollback, cancel, delete) ask for confirmation. Without a terminal they refuse unless `--yes` is given.
- `--debug` logs each HTTP request (method, path, status, duration) to stderr; the token is never printed.
- `--timeout` (default 30m) and `--poll-interval` (default 3s) control waiting.
- Exit code 0 on success, 1 on any error.
- Shell completion: `zapx completion bash|zsh|fish|powershell`.

## Configuration reference

| Setting | Flag | Environment |
|---|---|---|
| Token | (from context) | `ZAPX_TOKEN` |
| API base URL | `--endpoint` | `ZAPX_ENDPOINT` (default `https://zap-hosting.com`) |
| Context | `--context` | `ZAPX_CONTEXT` |
| Config file | `--config` | `ZAPX_CONFIG` |

`ZAPX_TOKEN` wins over the active context unless a context is selected explicitly.

## Development

```sh
go test ./...
go build -o zapx ./cmd/zapx
goreleaser release --snapshot --clean   # local build for all platforms
```

## Help

GitHub issues are disabled for this repository. For bugs, questions and feature requests, contact the ZAP-Hosting support: https://zap-hosting.com/support (after login). Never share API tokens. Security vulnerabilities can be reported privately via "Report a vulnerability" in the Security tab of this repository.

## License

MIT, see [LICENSE](./LICENSE). Copyright (c) 2026 ZAP-Hosting GmbH.
