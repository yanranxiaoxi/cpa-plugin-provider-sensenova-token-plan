# SenseNova Token Plan Provider

适用于商汤日日新中国站的 CPA v8 原生插件，Nightly 预览版。插件 ID `provider-sensenova-token-plan`，账号类型 `sensenova-token-plan`。非商汤官方产品。

## 接入模型

1. 将 `provider-sensenova-token-plan.so` 放入支持动态插件的 CPA 的 `plugins/<系统>/<架构>/`，例如 `plugins/linux/amd64/`（macOS 为 `.dylib`，Windows 为 `.dll`）。在 CPA 合并下列配置并启动。登录链接自动使用你打开 CPAMC 的地址，反代需转发 `/v0/resource/plugins/` 和 `/v8/management/`。可信内网可以直接用 `http://内网IP:端口`，经过公网时请使用 HTTPS。可选环境变量 `CPA_ORIGIN`（例如 `http://192.168.1.10:8317`）指定 CPA 的访问地址，在两种情况下需要：想用 CPAMC 的「复制链接」按钮，或 CPAMC 与 CPA 不在同一地址。不要将插件页部署在不可信的公共代理下。

```yaml
plugins:
  enabled: true
  configs:
    provider-sensenova-token-plan:
      enabled: true
```

2. 从 CPAMC 的 OAuth 登录 → SenseNova Token Plan 发起接入。这里复用 CPA 登录入口，**不是第三方 OAuth**。在本人可信的 CPA 站点输入已有的 [Token Plan API Key](https://platform.sensenova.cn/console/keys)。CPA 配置文件中的管理密钥是 bcrypt 密文，无法还原为明文用于登录，因此接入页始终需要手动填写 CPA 管理密钥（明文）。表单在五分钟内有效，仅验证目录，不调用推理。「关联商汤控制台，查询积分」默认勾选。填写对应账号和密码后提交；不查询积分时请取消勾选，仅提交 API Key。回管理页等待轮询成功并保存认证文件。不要上传认证文件、分享登录链接或公开管理密钥。
3. 在认证文件中检查模型。动态读取官方 `/v1/models`，注册带 `tokenplan` 标记的文本模型和图片模型（如 `sensenova-u1.6-lite`）。文本模型（如 `sensenova-6.9-flash`）支持流式与工具调用，走 Chat Completions；图片模型以 `openai-image` 类型注册，可通过 CPA 的 `/v1/images/generations` 文生图和 `/v1/images/edits` 图片编辑调用（支持 JSON `images[].image_url` 以及 multipart 图片上传）。别名与排除交 CPA，其他协议入口依赖 CPA 转换。官方服务决定实际权限和计费。CPA 保存 API Key；换 Key 会创建新的凭据，旧记录需要手动停用。

目录保留上游发版时间和有效的上下文、输出上限。纯图片输出按输入模态声明生成或编辑方法；同时有文本与其他输出时只注册对话，不假定同一 ID 有独立图片接口。仅对[官方文档](https://platform.sensenova.cn/docs)明确列出推理档位的模型补充 `reasoning_effort`，不会用固定名单限制模型发现。

## 可选：独立查询额度

插件直接连接商汤中国站控制台和 SenseCore IAM，不再需要 Node.js、Playwright、浏览器常驻或额外服务。仅填写 API Key 时可以调用模型，但不能查看控制台积分。旧预览版用户如需额度，请重新发起接入并勾选控制台选项。

- **信任边界**：这是非官方控制台接入，不是第三方注册 OAuth 客户端。只在本人管理的 CPA 上使用，并确认符合平台授权及使用条款。CPA 服务器会收到本次输入的密码，由插件使用商汤公钥加密后向 IAM 提交一次；不保存密码，不做密码重试。HTTP 会明文传输密钥和密码，只能用于可信内网，经过公网必须使用 HTTPS；关闭反代和应用层请求正文记录，切勿把管理页面放在不可信服务器上。
- **持久化**：CPA 认证文件保存推理密钥及 `quota_auth` 下的访问令牌、刷新令牌和过期时间，控制台令牌权限可能大于查额度。本插件仅查询积分，不管理 API Key。限制认证目录访问和备份权限，禁止公开或提交凭据。自行核对 Key 和账号归属，插件无法通过模型目录证明两者一致。
- **按需刷新**：进入额度管理或手动刷新时直接请求控制台。访问令牌剩余不足两分钟或收到 401 时尝试续期一次，成功后经 CPA 保存新授权。插件不持续轮询。刷新授权被撤销、平台要求验证码或接口变化时请重新接入，不会自动重试密码。密码提交限每实例每分钟一次。控制台网络使用 Go 默认代理环境，不跟随单个 API Key 的推理代理。
- **验证范围**：官方 CPA v8.1.29 上完成实际账号登录、模型目录、双积分池读取，修改临时认证文件的本地到期时间后，重启触发实际续期并再次重启验证。未等待自然到期，未调用真实推理。

通用积分与 Flash-Lite 专属积分各有 `5h`、`weekly` 两个窗口。额度按账号共享，不可把多把 Key 的余额相加。插件按原始时间戳显示，不合并积分池，不推算额度上限。管理面板时间轴可能每个视图只选择一条，详情接口应包含两组。额度不可用不会中断推理。控制台的页面结构和接口可能发生变化。

- **按模型组冷却**：推理遇到 HTTP 429 时按模型级冷却处理，不会停用整把凭据。`sensenova-*-flash-lite` 使用 Flash-Lite 专属积分池（不足时自动回退通用积分池），通用模型只使用通用积分池。因此通用模型 429 不会冷却 flash-lite 模型；flash-lite 模型 429 也不会冷却通用模型。插件有控制台授权时会读取对应积分池的 `reset_at` 计算冷却时间：通用模型取通用池恢复时间，flash-lite 模型仅在专属池与通用池都耗尽时取两个池中最早恢复的时间；无法读取积分池时退回 `Retry-After` 或 CPA 的指数退避。

## 构建与发布

正式版提供 Linux、macOS（12 及以上）和 Windows 的 amd64 与 arm64 安装包，Nightly 只提供 Linux amd64。Linux 包需要 glibc 2.17 及以上，不支持 Alpine 等 musl 系统。

```sh
go test -mod=readonly ./...
mkdir -p dist
CGO_ENABLED=1 go build -mod=readonly -trimpath -buildmode=c-shared -ldflags '-s -w -X main.version=0.2.0-dev' -o dist/provider-sensenova-token-plan.so .
```

使用 Go 1.26.12、C 编译器。MIT 代码；保留 LICENSE 和 NOTICE。图标来自商汤网站，仅用于标识服务。原生桥接与执行器沿用 XiaoXi 的 OpenDesign Go 插件。GitLab CI 在 main 推送时构建 Nightly，只保留最近成功版本；打标签发布正式包及 Release。发布后触发统一注册表更新。测试版源：`https://cpa.registry.soraharu.com/nightly/registry.json`，正式版源：`https://cpa.registry.soraharu.com/registry.json`。
