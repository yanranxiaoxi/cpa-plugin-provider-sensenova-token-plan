[English](./README.md) | [简体中文](./README.zh-Hans.md)

# SenseNova Token Plan Provider

[GitHub Releases](https://github.com/yanranxiaoxi/cpa-plugin-provider-sensenova-token-plan/releases) · [GitLab Releases](https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-sensenova-token-plan/-/releases)

[CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）v8 原生插件，通过 API Key 接入
[商汤日日新 SenseNova](https://platform.sensenova.cn/) Token Plan，仅支持中国站。可选关联控制台以查询积分。

本项目为非官方插件，与商汤无隶属关系。

## 特性

| 功能 | 说明 |
|---|---|
| **文本与图片模型** | 对话支持流式输出与工具调用，另支持文生图和图片编辑 |
| **动态模型目录** | 注册官方 `/v1/models` 中带 `tokenplan` 标记的模型 |
| **双积分池** | 通用积分与 Flash-Lite 专属积分，各有 5 小时和每周窗口 |
| **按积分池冷却** | 某一模型组被限流时，不会停用整个凭据 |

## 快速开始

需要支持插件的 CPA v8 及其管理面板 CPAMC。

### 1. 安装

**推荐：从官方插件商店安装**

在 CPAMC 的[官方插件商店](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store)中搜索 **SenseNova Token Plan Provider**，确认作者为 **XiaoXi**、插件 ID 为 `provider-sensenova-token-plan`，然后安装并启用。使用默认官方源时，无需添加下方地址。

**可选：使用自建插件源**

如需从 GitLab 下载正式版或使用 Nightly，请先备份配置和认证目录。将以下示例合并到现有配置，重启 CPA 后在商店中安装。示例使用 Stable，其他通道地址见下表。

```yaml
plugins:
  enabled: true
  store-sources:
    - https://cpa.registry.soraharu.com/registry.json
```

<details>
<summary>手动安装</summary>

从页首发布链接下载与 CPA 主机系统和架构匹配的 ZIP。按下载来源核对同版本的 SHA256：GitHub 提供 `checksums.txt`，GitLab 提供 `SHA256SUMS`。仅将解压后的动态库放入对应插件目录，例如
`plugins/linux/amd64/provider-sensenova-token-plan.so`（macOS 为 `.dylib`，Windows 为 `.dll`）。合并以下配置并重启 CPA：

```yaml
plugins:
  enabled: true
  configs:
    provider-sensenova-token-plan:
      enabled: true
```

</details>

| 通道 | 平台 | 插件源 |
|---|---|---|
| 正式版 | Linux、macOS 12+、Windows，amd64 与 arm64 | `https://cpa.registry.soraharu.com/registry.json` |
| GitHub Releases | Linux、macOS 12+、Windows，amd64 与 arm64 | `https://cpa.registry.soraharu.com/github/registry.json` |
| Nightly | Linux amd64 | `https://cpa.registry.soraharu.com/nightly/registry.json` |

同一插件只选一个源。上例使用 GitLab 正式版；也可替换为 GitHub 源（通过 GitHub API 查询最新正式版，可能受速率限制）或 Nightly。Linux 包需要 glibc 2.17 及以上，不支持 Alpine 等 musl 系统。

### 2. 接入账号

1. 打开 **OAuth 登录 → SenseNova Token Plan**，在 5 分钟内完成接入。该入口打开 CPA 自己的表单，并非商汤 OAuth。
2. 点击输入框旁的[管理 API Key ↗](https://platform.sensenova.cn/console/keys)，在商汤中国站创建或选择 **Token Plan** 密钥。回到原页填写密钥。
3. 只需模型调用时，取消勾选「关联商汤控制台，查询积分」。如需查看积分，请保持勾选并填写同一账号的控制台用户名和密码。密码会先发送给你的 CPA，由插件加密后提交给商汤。

在你控制的 HTTPS 接入页输入 **CPA 管理密钥原文**，不要填写配置中的 bcrypt 哈希。管理密钥用于验证 CPA 管理权限，不是服务商的 API Key；不要在服务商网站填写它。

如需使用「复制链接」，或 CPAMC 与 CPA 不在同一地址，请设置环境变量 `CPA_ORIGIN`，例如 `https://cpa.example.org`。
反向代理需转发 `/v0/resource/plugins/` 和 `/v8/management/`。修改环境变量后请重启 CPA。

账号类型为 `sensenova-token-plan`。更换 Key 会创建新凭据，旧凭据需手动停用。

**可选：保存控制台账号和密码，失效时自动重新授权**（默认关闭）。勾选后，控制台登录信息将以明文保存在 CPA 认证文件中，管理密钥和验证码不随之保存。请使用 HTTPS，严格限制文件、导出和备份的访问权限。旧文件不会自动启用该功能。

已有账号请从 **OAuth 登录 → 接入页 → 重新关联控制台** 进入，选择原文件，无需重新填写模型 API Key。勾选后成功重联即可启用；不勾选并成功重联会清除已保存的控制台密码。操作失败不会应用新的选择。侧栏不再单独显示重联入口。

优先用刷新令牌续期，只有已明确勾选且原授权失效时才尝试密码登录。网络故障、限流不会触发密码登录。自动重登失败后将清除保存的密码，请手动重新关联。

### 3. 确认结果

账号会出现在**认证文件**中，可在此查看模型、设置别名和排除规则。已关联商汤控制台的账号可在**额度管理**中刷新余额。

## 模型

- 文本模型使用 Chat Completions。图片模型以 `openai-image` 类型注册，通过 `/v1/images/generations` 和 `/v1/images/edits` 调用，支持 JSON `images[].image_url` 或 multipart 上传。
- 同时输出文本和其他媒体的模型只注册对话能力。
- 仅对[官方文档](https://platform.sensenova.cn/docs)列出推理档位的模型补充 `reasoning_effort`。

## 额度与冷却

- 打开或刷新额度页时查询，没有后台轮询。额度由整个账号共享，请勿把多把 Key 相加。
- 关联控制台后，CPA 可在令牌到期前最多 2 分钟自动续期，也可单独或批量续期。升级后重启 CPA 重新加载旧凭据。仅有 API Key 的账号不参与控制台续期。
- 控制台续期失败不会禁用模型密钥。因此 CPA 的“续期成功”仅表示主凭据正常返回，请刷新额度确认控制台状态。网络故障默认 5 分钟后重试，授权被拒绝时请使用下方重联页面。认证文件的顶层 `refresh_token` 是控制台刷新令牌的副本，请勿分享。
- `sensenova-*-flash-lite` 优先使用专属积分池，不足时使用通用积分池；其他模型只使用通用积分池。HTTP 429 只冷却受影响的模型组。
- 已关联控制台时，按积分池的 `reset_at` 冷却；否则使用 `Retry-After` 或 CPA 自身的退避策略。
- 额度不可用时不影响推理。

## 重新关联控制台

1. 先备份认证目录。在可信 CPA 地址后加 `/v0/resource/plugins/provider-sensenova-token-plan/relink`，或从插件接入页点击「重新关联控制台」。此页面独立于新增账号，不需要等待原登录页完成。
2. 输入 CPA 管理密钥，选择已启用的认证文件，核对备注、授权状态与本地时间。无需填写或更换 API Key。请使用 HTTPS，避免与其他管理操作或多实例同时写入同一文件。
3. 输入原控制台账号和密码，确认对应关系。成功后回到 CPAMC 刷新额度。若文件已变化，请重新加载列表后再试。

若访问令牌已到期，可先刷新额度。若授权被拒绝，请重新关联。新会话必须能读取积分；可识别的新旧主体不一致时不会写入。插件无法证明密钥归属，请确认账号无误。

## 安全

- 认证文件等同于账号访问权限。请限制认证文件和管理面板的访问，切勿提交、分享或写入日志。
- 不要分享登录链接。CPA 可从公网访问时，请使用 HTTPS。
- 向商汤提交的密码使用商汤公钥加密；这不加密保存在 CPA 文件中的密码。控制台的访问令牌和刷新令牌会保存，其权限可能大于查询额度。
- HTTP 会明文传输密钥和密码，只能用于可信内网。
- 控制台授权被撤销或平台要求验证码时，请重新接入。密码提交限每分钟一次。
- 插件无法证明 API Key 与控制台账号属于同一人，请自行核对。
- 上游接口与条款可能变化，请确认你的使用方式符合平台规定。

## 开发

需要 Go 1.26.12、CGO 和 C 编译器。以 Linux 为例：

```sh
go test -mod=readonly ./...
mkdir -p dist
CGO_ENABLED=1 go build -mod=readonly -trimpath -buildmode=c-shared \
  -ldflags '-s -w -X main.version=0.1.0-dev' \
  -o dist/provider-sensenova-token-plan.so .
```

| 触发 | 发布内容 |
|---|---|
| 推送 `main` | Linux amd64 Nightly，只保留最新一个 |
| `vX.Y.Z` 标签 | 在 GitLab 发布 6 个平台的正式包，核对标签后同步到 GitHub Releases |

两者都会刷新[插件注册表](https://gitlab.soraharu.com/XiaoXi/cpa-plugins-registry)，旧包的保留规则也见该仓库。

## 许可证

[MIT](LICENSE)。再分发时请保留 [NOTICE](NOTICE)。服务商名称与图标仅用于标识。

原生桥接与执行器沿用本系列的 OpenDesign Go 插件。
