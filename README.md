[English](./README.md) | [简体中文](./README.zh-Hans.md)

# SenseNova Token Plan Provider

[GitHub Releases](https://github.com/yanranxiaoxi/cpa-plugin-provider-sensenova-token-plan/releases) · [GitLab Releases](https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-sensenova-token-plan/-/releases)

A native [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA) v8 plugin that connects the
[SenseNova](https://platform.sensenova.cn/) (商汤日日新) Token Plan with an API key. China site only.
Linking the console is optional and adds credit balances.

This is an unofficial plugin, not affiliated with SenseTime.

## Features

| Feature | Details |
|---|---|
| **Text and image models** | Chat with streaming and tool calls, plus image generation and editing |
| **Live model catalogue** | Registers models flagged `tokenplan` in the official `/v1/models` |
| **Two credit pools** | General and Flash-Lite credits, each with 5-hour and weekly windows |
| **Per-pool cooldown** | A rate limit on one model group does not disable the whole credential |

## Quick start

You need CPA v8 with plugin support and its management panel, CPAMC.

### 1. Install

**Recommended: install from the official plugin store**

In CPAMC, search the [official plugin store](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store) for **SenseNova Token Plan Provider**. Check that the author is **XiaoXi** and the plugin ID is `provider-sensenova-token-plan`, then install and enable it. If you use the default store, skip the registry configuration below.

**Alternative: use a custom registry**

For GitLab downloads or Nightly builds, back up your configuration and credentials, merge the example below into your existing configuration, then restart CPA and install from the store. The example uses Stable. See the table below for other channels.

```yaml
plugins:
  enabled: true
  store-sources:
    - https://cpa.registry.soraharu.com/registry.json
```

<details>
<summary>Install manually</summary>

Download the ZIP for the CPA host OS and architecture from either release page above. Verify its SHA256 against `checksums.txt` on GitHub or `SHA256SUMS` on GitLab for that release. Extract only the library into the matching plugin directory, for example
`plugins/linux/amd64/provider-sensenova-token-plan.so` (`.dylib` on macOS,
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
| GitHub Releases | Linux, macOS 12+, Windows; amd64 and arm64 | `https://cpa.registry.soraharu.com/github/registry.json` |
| Nightly | Linux amd64 | `https://cpa.registry.soraharu.com/nightly/registry.json` |

Use one source for this plugin. To switch from the GitLab stable example, replace its URL with the GitHub or Nightly URL. The GitHub source resolves the latest stable release and is subject to GitHub API rate limits. Linux builds need glibc 2.17 or later, so Alpine and other musl systems are not supported.

### 2. Connect an account

1. In CPAMC, open **OAuth Login → SenseNova Token Plan**. This is a CPA form, not SenseTime OAuth. Complete it within 5 minutes.
2. Use [Manage API Key ↗](https://platform.sensenova.cn/console/keys) beside the input to create or select a **Token Plan** key on the China site, then enter the key on the original page.
3. For inference only, uncheck the console link option. To see credits, leave it checked and provide the matching console username and password. The password goes to your CPA first; the plugin encrypts it before sending it to SenseTime.

On your own HTTPS form, enter the **original CPA management key**, not the bcrypt hash from the config. It authenticates requests to CPA, not to the provider. Never enter it on the provider’s website.

Copying the link, or running CPAMC and CPA at different addresses, requires the `CPA_ORIGIN` environment
variable, for example `https://cpa.example.org`. A reverse proxy must forward `/v0/resource/plugins/` and
`/v8/management/`. Restart CPA after changing environment variables.

The account type is `sensenova-token-plan`. A new key creates a new credential, so disable the old one yourself.

**Optional automatic sign-in (off by default).** If you opt in, the CPA credential file stores the console account and password in plain text, not the CPA management key or verification codes. Use HTTPS and restrict access to the file, exports and backups. Legacy files do not opt in automatically.

For existing accounts, choose **OAuth Login → setup page → reconnect console**. Select the original file; no model API key is needed. Reconnect successfully with the option checked to enable it, or unchecked to remove the saved password. There is no separate sidebar entry.

The refresh token takes priority. Only an invalid grant or an expired session without a refresh token can trigger password sign-in. Network errors and rate limits do not trigger it. If automatic sign-in fails, the saved credentials are removed. Reconnect manually.

### 3. Check the result

The account appears under **Auth Files**, where you can view its models and set aliases or exclusions.
If you linked the console, refresh **Quota Management** to see the credit balance.

## Models

- Text models use Chat Completions. Image models are registered as `openai-image` and served through `/v1/images/generations` and `/v1/images/edits`, with JSON `images[].image_url` or multipart uploads.
- A model that outputs both text and other media is registered for chat only.
- `reasoning_effort` levels are added only for models whose levels are listed in the [official documentation](https://platform.sensenova.cn/docs).

## Quota and cooldown

- Quota is queried when you open or refresh the quota page; there is no background polling. It is shared by the whole account, so do not add up several keys.
- Restart CPA after upgrading. Linked console grants support automatic renewal up to two minutes before expiry, individual refresh and bulk refresh. API-key-only accounts do not require console renewal.
- A failed console renewal leaves inference available. CPA may report the primary credential as refreshed; check quota separately. Temporary failures retry after five minutes; reconnect revoked grants using the page below. The top-level `refresh_token` mirrors the console refresh token; keep the whole file private.
- `sensenova-*-flash-lite` models use the Flash-Lite pool first and then the general pool. Other models use only the general pool. An HTTP 429 cools down the affected model group.
- With the console linked, the cooldown follows the pool's `reset_at`. Otherwise it uses `Retry-After` or CPA's own backoff.
- If quota is unavailable, inference still works.

## Reconnect the console

Back up the auth directory. Open `/v0/resource/plugins/provider-sensenova-token-plan/relink` on your trusted CPA host over HTTPS, or follow the reconnect link on the setup page. Enter the CPA management key, choose an enabled file, check its note and expiry, then sign in to the original console account. No model API key is required. Do not edit the file concurrently. Reload the list if it changes. Refresh quota in CPAMC after success.

Try refreshing quota first for an expired access token. Reconnect if the grant was rejected. A quota read must succeed and conflicting subject identifiers are rejected. Check ownership manually: the plugin cannot prove the key belongs to the account.

## Security

- Credential files grant access to your account. Restrict who can read them and the management panel, and never commit, share or log them.
- Do not share sign-in links. Use HTTPS when CPA is reachable from a public network.
- The console password is encrypted with SenseTime's public key, but this does not encrypt the optional copy in the CPA credential file. The console access and refresh tokens are stored, and may grant more than quota access.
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
| `vX.Y.Z` tag | Six platform ZIPs on GitLab, mirrored to GitHub Releases after tag verification |

Both refresh the [plugin registry](https://gitlab.soraharu.com/XiaoXi/cpa-plugins-registry), which also documents how
long older packages are kept.

## Licence

[MIT](LICENSE). Redistributions must keep [NOTICE](NOTICE). The provider's name and icon are used for identification only.

The native bridge and executor follow the OpenDesign Go plugin in this series.
