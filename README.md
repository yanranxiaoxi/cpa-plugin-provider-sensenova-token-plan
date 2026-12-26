[English](#) | [简体中文](./README.zh-Hans.md)

# SenseNova Token Plan Provider

A native [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA) v8 plugin that connects the
[SenseNova](https://platform.sensenova.cn/) (商汤日日新) Token Plan with an API key. China site only.
Linking the console is optional and adds credit balances.

This is an unofficial plugin, not affiliated with SenseTime.

## Features

| | |
|---|---|
| **Text and image models** | Chat with streaming and tool calls, plus image generation and editing |
| **Live model catalogue** | Registers models flagged `tokenplan` in the official `/v1/models` |
| **Two credit pools** | General and Flash-Lite credits, each with 5-hour and weekly windows |
| **Per-pool cooldown** | A rate limit on one model group does not disable the whole credential |

## Quick start

You need CPA v8 with plugin support and its management panel, CPAMC.

### 1. Install

Add the plugin registry to your CPA config, then install and enable `provider-sensenova-token-plan` from the plugin store:

```yaml
plugins:
  enabled: true
  store-sources:
    - https://cpa.registry.soraharu.com/registry.json
```

<details>
<summary>Install manually</summary>

Download the package for your platform from [Releases](https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-sensenova-token-plan/-/releases) and put the library in the
matching plugin directory, for example `plugins/linux/amd64/provider-sensenova-token-plan.so` (`.dylib` on macOS,
`.dll` on Windows). Merge this into your config and restart CPA:

```yaml
plugins:
  enabled: true
  configs:
    provider-sensenova-token-plan:
      enabled: true
```

</details>

| Channel | Platforms | Registry |
|---|---|---|
| Stable | Linux, macOS 12+, Windows; amd64 and arm64 | `https://cpa.registry.soraharu.com/registry.json` |
| Nightly | Linux amd64 | `https://cpa.registry.soraharu.com/nightly/registry.json` |

Use one channel at a time. Linux builds need glibc 2.17 or later, so Alpine and other musl systems are not supported.

### 2. Connect an account

In CPAMC open **OAuth Login → SenseNova Token Plan**. This opens a form served by your own CPA; it is not
third-party OAuth. Within 5 minutes, enter an existing
[Token Plan API key](https://platform.sensenova.cn/console/keys).

Linking the console to query credits is ticked by default and needs the account and password that own the
key. Untick it to submit only the API key: models work, but credits are not shown.

The form asks for the CPA management key in plain text, because the config file stores only a bcrypt hash.

Copying the link, or running CPAMC and CPA at different addresses, requires the `CPA_ORIGIN` environment
variable, for example `https://cpa.example.org`. A reverse proxy must forward `/v0/resource/plugins/` and
`/v8/management/`. Restart CPA after changing environment variables.

The account type is `sensenova-token-plan`. A new key creates a new credential, so disable the old one yourself.

### 3. Check the result

The account appears under **Auth Files**, where you can view its models and set aliases or exclusions.
Refresh **Quota Management** to see the balance.

## Models

- Text models use Chat Completions. Image models are registered as `openai-image` and served through `/v1/images/generations` and `/v1/images/edits`, with JSON `images[].image_url` or multipart uploads.
- A model that outputs both text and other media is registered for chat only.
- `reasoning_effort` levels are added only for models whose levels are listed in the [official documentation](https://platform.sensenova.cn/docs).

## Quota and cooldown

- Quota is queried when you open or refresh the quota page; there is no background polling. It is shared by the whole account, so do not add up several keys.
- Restart CPA after upgrading. Linked console grants support automatic renewal up to two minutes before expiry, individual refresh and bulk refresh. API-key-only accounts do not require console renewal.
- A failed console renewal leaves inference available. CPA may report the primary credential as refreshed; check quota separately. Temporary failures retry after five minutes; re-link revoked grants using the original key. The top-level `refresh_token` mirrors the console refresh token; keep the whole file private.
- `sensenova-*-flash-lite` models use the Flash-Lite pool first and then the general pool. Other models use only the general pool. An HTTP 429 cools down the affected model group.
- With the console linked, the cooldown follows the pool's `reset_at`. Otherwise it uses `Retry-After` or CPA's own backoff.
- If quota is unavailable, inference still works.

## Security

- Credential files grant access to your account. Restrict who can read them and the management panel, and never commit, share or log them.
- Do not share sign-in links. Use HTTPS when CPA is reachable from a public network.
- The console password is encrypted with SenseTime's public key, submitted once and never stored. The console access and refresh tokens are stored, and may grant more than quota access.
- Plain HTTP exposes the key and password. Use it only on a trusted internal network.
- If the console authorisation is revoked or a captcha is required, connect again. Password submission is limited to once per minute.
- The plugin cannot prove that the API key and console account belong together; check this yourself.
- Upstream APIs and terms may change. Make sure your use is permitted.

## Development

Requires Go 1.26.12, CGO and a C compiler. On Linux:

```sh
go test -mod=readonly ./...
mkdir -p dist
CGO_ENABLED=1 go build -mod=readonly -trimpath -buildmode=c-shared \
  -ldflags '-s -w -X main.version=0.1.0-dev' \
  -o dist/provider-sensenova-token-plan.so .
```

| Trigger | Published |
|---|---|
| Push to `main` | Nightly for Linux amd64; only the latest is kept |
| `vX.Y.Z` tag | Stable packages for 6 platforms and a GitLab Release |

Both refresh the [plugin registry](https://gitlab.soraharu.com/XiaoXi/cpa-plugins-registry), which also documents how
long older packages are kept.

## Licence

[MIT](LICENSE). Redistributions must keep [NOTICE](NOTICE). The provider's name and icon are used for identification only.

The native bridge and executor follow the OpenDesign Go plugin in this series.
