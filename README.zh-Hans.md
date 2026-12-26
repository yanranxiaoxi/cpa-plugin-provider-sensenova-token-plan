[English](./README.md) | [简体中文](#)

# SenseNova Token Plan Provider

[CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI)（CPA）v8 原生插件，通过 API Key 接入
[商汤日日新 SenseNova](https://platform.sensenova.cn/) Token Plan，仅支持中国站。可选关联控制台以查询积分。

本项目为非官方插件，与商汤无隶属关系。

## 特性

| | |
|---|---|
| **文本与图片模型** | 对话支持流式输出与工具调用，另支持文生图和图片编辑 |
| **动态模型目录** | 注册官方 `/v1/models` 中带 `tokenplan` 标记的模型 |
| **双积分池** | 通用积分与 Flash-Lite 专属积分，各有 5 小时和每周窗口 |
| **按积分池冷却** | 某一模型组被限流时，不会停用整个凭据 |

## 快速开始

需要支持插件的 CPA v8 及其管理面板 CPAMC。

### 1. 安装

在 CPA 配置中加入插件源，然后在插件商店安装并启用 `provider-sensenova-token-plan`：

```yaml
plugins:
  enabled: true
  store-sources:
    - https://cpa.registry.soraharu.com/registry.json
```

<details>
<summary>手动安装</summary>

从 [Releases](https://gitlab.soraharu.com/XiaoXi/cpa-plugin-provider-sensenova-token-plan/-/releases) 下载对应平台的安装包，将动态库放入相应的插件目录，例如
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
| Nightly | Linux amd64 | `https://cpa.registry.soraharu.com/nightly/registry.json` |

两个通道请二选一。Linux 包需要 glibc 2.17 及以上，不支持 Alpine 等 musl 系统。

### 2. 接入账号

在 CPAMC 打开 **OAuth 登录 → SenseNova Token Plan**。打开的是由你自己的 CPA 提供的接入页，并非第三方 OAuth。
请在 5 分钟内填写已有的 [Token Plan API Key](https://platform.sensenova.cn/console/keys)。

「关联商汤控制台，查询积分」默认勾选，需要填写该 Key 所属的账号和密码。取消勾选则只提交 API Key，可以调用模型，但不显示积分。

接入页需要填写 CPA 管理密钥明文，因为配置文件中只保存了 bcrypt 密文。

如需使用「复制链接」，或 CPAMC 与 CPA 不在同一地址，请设置环境变量 `CPA_ORIGIN`，例如 `https://cpa.example.org`。
反向代理需转发 `/v0/resource/plugins/` 和 `/v8/management/`。修改环境变量后请重启 CPA。

账号类型为 `sensenova-token-plan`。更换 Key 会创建新凭据，旧凭据需手动停用。

### 3. 确认结果

账号会出现在**认证文件**中，可在此查看模型、设置别名和排除规则。在**额度管理**中刷新即可查看余额。

## 模型

- 文本模型使用 Chat Completions。图片模型以 `openai-image` 类型注册，通过 `/v1/images/generations` 和 `/v1/images/edits` 调用，支持 JSON `images[].image_url` 或 multipart 上传。
- 同时输出文本和其他媒体的模型只注册对话能力。
- 仅对[官方文档](https://platform.sensenova.cn/docs)列出推理档位的模型补充 `reasoning_effort`。

## 额度与冷却

- 打开或刷新额度页时查询，没有后台轮询。额度由整个账号共享，请勿把多把 Key 相加。
- 关联控制台后，CPA 可在令牌到期前最多 2 分钟自动续期，也可单独或批量续期。升级后重启 CPA 重新加载旧凭据。仅有 API Key 的账号不参与控制台续期。
- 控制台续期失败不会禁用模型密钥。因此 CPA 的“续期成功”仅表示主凭据正常返回，请刷新额度确认控制台状态。网络故障默认 5 分钟后重试，授权被拒绝时请用原 Key 重新关联。认证文件的顶层 `refresh_token` 是控制台刷新令牌的副本，请勿分享。
- `sensenova-*-flash-lite` 优先使用专属积分池，不足时使用通用积分池；其他模型只使用通用积分池。HTTP 429 只冷却受影响的模型组。
- 已关联控制台时，按积分池的 `reset_at` 冷却；否则使用 `Retry-After` 或 CPA 自身的退避策略。
- 额度不可用时不影响推理。

## 安全

- 认证文件等同于账号访问权限。请限制认证文件和管理面板的访问，切勿提交、分享或写入日志。
- 不要分享登录链接。CPA 可从公网访问时，请使用 HTTPS。
- 控制台密码使用商汤公钥加密后只提交一次，不会保存。控制台的访问令牌和刷新令牌会保存，其权限可能大于查询额度。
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
| `vX.Y.Z` 标签 | 6 个平台的正式包，并创建 GitLab Release |

两者都会刷新[插件注册表](https://gitlab.soraharu.com/XiaoXi/cpa-plugins-registry)，旧包的保留规则也见该仓库。

## 许可证

[MIT](LICENSE)。再分发时请保留 [NOTICE](NOTICE)。服务商名称与图标仅用于标识。

原生桥接与执行器沿用本系列的 OpenDesign Go 插件。
