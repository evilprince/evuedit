# `evutiktok` agent: TikTok Ads

`evutiktok` is the separate, read-only TikTok Ads agent, built like [`evulinkedin`](evulinkedin-linkedin.md) and [`evumeta`](evumeta-facebook.md): a Go client and agent in [`internal/evutiktok`](../../internal/evutiktok), a CLI module in `evutiktok.go`, a strict function schema in [`tools/evutiktok/tools.json`](../../tools/evutiktok/tools.json), and a `tiktok` agent in the `evuai` planner. Usage is in the [module guide](../modules/evutiktok.md).

## Design

- **API:** TikTok Business API at `https://business-api.tiktok.com/open_api/v1.3`. The host is fixed, redirects are not followed, and endpoint names are checked against a strict pattern.
- **Auth:** `TIKTOK_ACCESS_TOKEN` from the environment, sent only in the `Access-Token` header. `TIKTOK_ADVERTISER_IDS` is an optional allow-list. No app secret and no OAuth flow.
- **Tools:** `list_advertisers`, `get_advertiser_info`, `list_objects`, `get_insights`, `compare_periods`, `list_report_options`. Unknown arguments are rejected.
- **TikTok quirks handled:** HTTP 200 with a failing `code`, 64-bit IDs kept as exact text, array parameters sent as JSON strings, and `STATUS_ALL` for ads so archived ads are not hidden.
- **Retries:** only rate limits (code 40301), system errors (40001) and 408/429/5xx.

```go
client, err := evutiktok.NewClientFromEnv()
if err != nil {
    return err
}
agent := evutiktok.NewAgent(client)
result, err := agent.Call(ctx, "get_insights", json.RawMessage(`{"advertiser_id":"7000000000001","date_preset":"last_30d"}`))
```

## Boundaries

Read-only: no creation, editing, pausing, deleting, budgets, audiences, or uploads. Writes would follow the `evumarketing` pattern (validate first, apply only after explicit approval) and are not implemented.
