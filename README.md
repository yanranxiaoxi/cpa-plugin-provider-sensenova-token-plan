# SenseNova Token Plan Provider

适用于商汤日日新中国站的 CPA v8 原生插件，本地预览版。插件 ID `provider-sensenova-token-plan`，账号类型 `sensenova-token-plan`。非商汤官方产品。

## 接入模型

1. 将 `provider-sensenova-token-plan.so` 放入支持动态插件的 CPA 的 `plugins/linux/amd64/`。在 CPA 合并下列配置并启动。远端部署请在启动 CPA 前设置环境变量 `SENSENOVA_CPA_ORIGIN=https://你的CPA域名`，反代需转发 `/v0/resource/plugins/` 和 `/v8/management/`。默认链接指向 CPA 所在机器的 127.0.0.1，远程浏览器无法直接使用。不要将插件页部署在不可信的公共代理下。

```yaml
plugins:
  enabled: true
  configs:
    provider-sensenova-token-plan:
      enabled: true
```

2. 从 CPAMC 的 OAuth 登录 → SenseNova Token Plan 发起接入。这里复用 CPA 登录入口，**不是第三方 OAuth**。在本人可信的 CPA 站点输入 CPA 管理密钥和已有的 [Token Plan API Key](https://platform.sensenova.cn/console/keys)。表单在五分钟内有效，仅验证目录，不调用推理。记录成功提示中的同步 ID，回管理页等待认证文件落盘。同步 ID 也是文件名去掉 `.json`。不要上传认证文件、分享登录链接或公开管理密钥。
3. 在认证文件中检查模型。动态读取官方 `/v1/models`，仅注册带 `tokenplan` 标记且支持文本输出的模型。流式和非流式走 Chat Completions，工具字段保留，别名与排除交 CPA。未实现图片生成；消息与 Responses 入口依赖 CPA 转换。官方服务决定实际权限和计费。CPA 保存 API Key；换 Key 会创建新的凭据，旧记录需要手动停用。

## 可选：同步积分

模型 Key 不能直接查控制台额度。请在有图形界面的可信电脑上运行随包提供的助手，不需要在 CPA 服务器上安装浏览器。使用 Node.js 22+、npm、Bash；在只存放这套助手的目录执行：

```bash
npm install --no-save playwright@1.66.1
npx playwright install chromium
read -rsp 'CPA 管理密钥: ' CPA_MANAGEMENT_KEY; echo
CPA_MANAGEMENT_KEY="$CPA_MANAGEMENT_KEY" node quota-sync.cjs https://你的CPA域名 sensenova-token-plan-替换为实际ID后缀
unset CPA_MANAGEMENT_KEY
```

在弹出的商汤官方页面登录。**请自行核对商汤账号与 API Key 属于同一账号**，推理目录无法证明归属。助手仅将两个积分池的数值和重置时间发送给指定 CPA，不读取或导出浏览器 Cookie、授权码、令牌或账号密码。它使用临时浏览器，登录后保持在控制台首页，每 3 分钟刷新一次。商汤登录过期时需在网页重新登录。点击 CPAMC「刷新额度」读取最近一次快照，不会主动驱动电脑浏览器。关闭浏览器停止同步，10 分钟后不再返回旧快照；CPA 重启后也需要重新同步。重启后若电脑助手仍运行，下一次同步可恢复数据。

通用积分与 Flash-Lite 专属积分各有 `5h`、`weekly` 两个窗口。额度按账号共享，不可把多把 Key 的余额相加。插件按原始时间戳显示，不合并积分池，不推算额度上限。管理面板时间轴可能每个视图只选择一条，详情接口应包含两组。额度不可用不会中断推理。控制台的页面结构和接口可能发生变化。

## 构建与发布

```sh
go test -mod=readonly ./...
mkdir -p dist
CGO_ENABLED=1 go build -mod=readonly -trimpath -buildmode=c-shared -ldflags '-s -w -X main.version=0.1.0-dev' -o dist/provider-sensenova-token-plan.so .
```

使用 Go 1.26.12、C 编译器。MIT 代码；保留 LICENSE 和 NOTICE。图标来自商汤网站，仅用于标识服务。原生桥接与执行器沿用 XiaoXi 的 OpenDesign Go 插件。仓库路径预设为 `XiaoXi/cpa-plugin-provider-sensenova-token-plan`，上线前核对项目路径、注册表项目号及权限。预置 GitLab CI：main Nightly 只保留最近成功版本，标签发正式包及 Release，发布后触发统一注册表；本地阶段未运行远端流水线。
