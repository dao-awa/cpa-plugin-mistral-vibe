# cpa-plugin-mistral-vibe

面向 `CLIProxyAPI` **v8.1.40** 的 Mistral Vibe 原生 Go 插件，提供 Chat Completions 执行器、静态与动态 Vibe 模型发现、PKCE 浏览器登录、静态 `mstr` API Key 导入、推理内容转换、工具调用转发以及管理 API 辅助路由。插件不自行池化密钥或暴露 `/v1` 路由；调度、限速冷却和多账号故障转移都由 CLIProxyAPI 完成。

## 安装

在 Debian Bookworm 中构建，确保与 glibc 2.36 兼容：

```sh
docker build -f Dockerfile.build -t cpa-plugin-mistral-vibe-build .
docker create --name plugin-build cpa-plugin-mistral-vibe-build
docker cp plugin-build:/dist/cpa-plugin-mistral-vibe-linux-amd64.so ./plugins/
docker rm plugin-build
```

`config.yaml`（`config-version: 8`）示例：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    mistral-vibe:
      enabled: true
      base-url: "https://api.mistral.ai/v1"
      console-base-url: "https://console.mistral.ai"
      timeout-seconds: 120
      enable-thinking-rewrite: true
```

CLIProxyAPI v8.1.40 从主机文件系统的 `plugins.dir` 加载原生 `.so`。管理 API 可以列出插件，并安装已配置插件商店注册表中的条目（`GET /plugin-store`、`POST /plugin-store/:id/install`）；它不接受任意 GitHub 仓库 URL。本项目发布到注册表前，请直接复制 `.so` 到主机插件目录。

## 账号文件

在 CLIProxyAPI 认证目录（通常为 `/root/.cli-proxy-api/`）为每个账号创建一个 JSON 文件。三个本地账号可分别命名为 `mistral-vibe-1.json`、`mistral-vibe-2.json`、`mistral-vibe-3.json`：

```json
{
  "type": "mistral-vibe",
  "api_key": "mstr_test_dummy_key_00000000000000000000000000",
  "label": "Mistral Vibe account 1",
  "plan": "INDIVIDUAL"
}
```

CLIProxyAPI 会把它们识别成三个独立认证记录，并由内置调度器在失败或限速时自动轮换。`POST /v8/management/plugin-routes/mistral-vibe/import-key` 返回规范化认证文件内容；将返回的 `auth_file` 写入不同文件即可。`POST .../check-key` 不会记录密钥，`POST .../account` 可读取 whoami 与计费元数据。实际路由会挂载到主机提供的插件管理前缀下。

PKCE 登录通过 CLIProxyAPI 的认证流程触发（`auth.login.start` / `auth.login_poll`）。插件只保存进行中的 verifier 并轮询 Mistral 控制台；最终得到的静态 Vibe API Key 由主机保存。静态 Key 不会被刷新或改写。

## 验证

```sh
go test -v ./...
go vet ./...
```

致谢：行为契约参考 `@solary/magpie-mistral-vibe` v0.3.2 与 `dao-awa/magpie-mistral-code`，ABI 参考 `router-for-me/CLIProxyAPI` v8.1.40 与 `lovingfish/workbuddy-cliproxy`。
