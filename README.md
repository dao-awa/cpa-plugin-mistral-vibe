# cpa-plugin-mistral-vibe

A `CLIProxyAPI` **v8.1.40** native Go plugin for Mistral Vibe. It provides a Chat Completions executor, static plus dynamic Vibe model discovery, PKCE browser sign-in, static `mstr` API-key import, reasoning translation, tool-call forwarding, and Management API helpers. The plugin intentionally does not pool or expose its own `/v1` routes; CLIProxyAPI remains the scheduler and public API gateway.

## Install

Build inside Debian Bookworm so the shared library is compatible with glibc 2.36:

```sh
docker build -f Dockerfile.build -t cpa-plugin-mistral-vibe-build .
docker create --name plugin-build cpa-plugin-mistral-vibe-build
docker cp plugin-build:/dist/cpa-plugin-mistral-vibe-linux-amd64.so ./plugins/
docker rm plugin-build
```

Add this to `config.yaml` (`config-version: 8`):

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
      model-prefix: ""
```

CLIProxyAPI v8.1.40 loads native `.so` files from the configured host filesystem `plugins.dir`. The Management API can list plugins and install only entries from configured plugin-store registries (`GET /plugin-store`, `POST /plugin-store/:id/install`); it does **not** accept an arbitrary GitHub repository URL. Until this project is published to a registry, copy the `.so` to the host plugins directory.

## Auth files

Create one JSON file per Vibe account under the CLIProxyAPI auth directory (typically `/root/.cli-proxy-api/`). For the owner's three accounts, use three names such as `mistral-vibe-1.json`, `mistral-vibe-2.json`, and `mistral-vibe-3.json`:

```json
{
  "type": "mistral-vibe",
  "api_key": "mstr_test_dummy_key_00000000000000000000000000",
  "label": "Mistral Vibe account 1",
  "plan": "INDIVIDUAL"
}
```

CLIProxyAPI detects all three as separate auth records and its built-in scheduler rotates them on failures and rate limits. `POST /v8/management/plugin-routes/mistral-vibe/import-key` returns a normalized auth file; write the returned `auth_file` to a distinct file. `POST .../check-key` validates a key without logging it, and `POST .../account` reads whoami plus billing metadata. The exact routes are registered relative to the host-provided plugin management prefix.

PKCE login is available through CLIProxyAPI's auth-provider login flow (`auth.login.start` and `auth.login.poll`). The plugin stores only the in-flight verifier and polls the Mistral console flow; the resulting static Vibe API key is stored by the host. Static keys are never refreshed or rewritten.

## Feature notes

- Header hygiene preserves only `content-type`, `accept`, `x-affinity`, `x-session-id`, and `x-session-affinity`; the selected account key is the sole credential.
- The static catalog contains the nine Vibe models from `@solary/magpie-mistral-vibe` v0.3.2. Per-auth discovery prefers `/model-catalog?surface=vibe-code`, then `/models`, then the static fallback.
- Request-side reasoning fields are translated to Mistral's typed `thinking` part. Response-side thinking parts are normalized to `reasoning_content` for OpenAI-compatible clients in both normal and streaming responses.
- Chat requests preserve tools, tool choice, response format, temperature, and token limits; the plugin only adds `metadata.call_source: vibe_code` when absent.
- HTTP 401, 403, 429, and 5xx responses return CLIProxyAPI plugin errors so the host cools down or rotates credentials.

## Verify

```sh
go test -v ./...
go vet ./...
```

Attribution: the behavioral contract is based on `@solary/magpie-mistral-vibe` v0.3.2 and `dao-awa/magpie-mistral-code`, and the ABI follows `router-for-me/CLIProxyAPI` v8.1.40 and `lovingfish/workbuddy-cliproxy`.
