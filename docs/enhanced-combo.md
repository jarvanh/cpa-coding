# Enhanced Combo Router 配置

```yaml
plugins:
  configs:
    cpa-coding:
      enabled: true
      max_attempts: 1
      attempt_timeout_seconds: 30
      first_byte_timeout_seconds: 30
      require_stream_done: true
      retry_statuses: [401, 402, 403, 429, 500, 502, 503, 504]
      no_fallback_statuses: [400, 413]
      response_validation:
        forbidden_substrings: ["当前网络的请求存在异常", "已被临时限制访问"]
        min_content_length: 1
      model_chains:
        free:
          - {model: "666/deepseek-v4.1-flash", provider: "openai-compatible-666"}
          - {model: "astdark/meta/muse-ember-1.1:free", provider: "openai-compatible-astdark"}
          - {model: "runner-autoclaw/glm-5.3-flash", provider: "openai-compatible-runner-autoclaw"}
          - {model: "runner-workbuddy/hy4flash-free", provider: "openai-compatible-runner-workbuddy"}
```

`response_validation` 与 `require_stream_done` 可按 combo 在管理页单独覆盖；
部分字段未出现在旧 UI 时，YAML 配置与 `/v0/management/plugins/cpa-coding/combos` 均生效。

注意：最后一条腿的最后一次尝试仍受 host/客户端总 deadline 约束，建议客户端保留 120–180s 总超时。
