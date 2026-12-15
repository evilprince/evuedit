# `evumeta` agent: Meta (Facebook and Instagram) Ads

`evumeta` is the separate, read-only Meta Ads agent. It mirrors the layout of the Google Ads agent ([`evumarketing`](evumarketing-google.md)): a Go client and agent in [`internal/evumeta`](../../internal/evumeta), a CLI module in `evumeta.go`, strict function schemas in [`tools/evumeta/tools.json`](../../tools/evumeta/tools.json), and a `meta` agent in the `evuai` planner. Usage is in the [module guide](../modules/evumeta.md).

## Design

- **API:** Meta Graph API, default `v26.0` (override with `META_API_VERSION`). The base URL is fixed to `https://graph.facebook.com`.
- **Auth:** `META_ACCESS_TOKEN` from the environment, optional `META_APP_SECRET` for `appsecret_proof`. Redirects are not followed.
- **Tools:** `list_ad_accounts`, `get_ad_account`, `list_objects`, `get_object`, `get_insights`, `get_activities`. Call `agent.ToolDefinitions()` for their schemas and `agent.Call(ctx, name, arguments)` to dispatch; unknown arguments are rejected.
- **Compared with the community `gomarble-ai/facebook-ads-mcp-server`:** the same read-only coverage in six tools instead of 21, with the token taken from the environment instead of a command-line argument, paging URLs replaced by cursors so the token never reaches the model, input validation, and retry on rate limits.

```go
client, err := evumeta.NewClientFromEnv()
if err != nil {
    return err
}
agent := evumeta.NewAgent(client)
result, err := agent.Call(ctx, "get_insights", json.RawMessage(`{"object_id":"act_123456789","date_preset":"last_7d"}`))
```

## Boundaries

Read-only: no creation, editing, pausing, deleting, budgets, audiences, or image upload. Writes would follow the `evumarketing` pattern (validate first, apply only after explicit approval) and are not implemented.
