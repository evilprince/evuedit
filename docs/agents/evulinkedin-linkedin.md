# `evulinkedin` agent: LinkedIn Ads

`evulinkedin` is the separate, read-only LinkedIn Ads agent. It follows the layout of the Meta agent ([`evumeta`](evumeta-facebook.md)) and the Google Ads agent ([`evumarketing`](evumarketing-google.md)): a Go client and agent in [`internal/evulinkedin`](../../internal/evulinkedin), a CLI module in `evulinkedin.go`, strict function schemas in [`tools/evulinkedin/tools.json`](../../tools/evulinkedin/tools.json), and a `linkedin` agent in the `evuai` planner. Usage is in the [module guide](../modules/evulinkedin.md).

## Design

- **API:** LinkedIn Marketing API at `https://api.linkedin.com/rest`, versioned with the `Linkedin-Version` header (default `202611`, override with `LINKEDIN_API_VERSION`), plus `X-Restli-Protocol-Version: 2.0.0`. The base URL is fixed and redirects are not followed.
- **Auth:** `LINKEDIN_ACCESS_TOKEN` from the environment. Optional in-memory refresh when `LINKEDIN_CLIENT_ID`, `LINKEDIN_CLIENT_SECRET` and `LINKEDIN_REFRESH_TOKEN` are all set; the refreshed token is never written to disk. There is no OAuth login flow in `evuedit`.
- **Tools:** `list_ad_accounts`, `get_ad_account`, `list_objects`, `get_object`, `get_analytics`, `compare_periods`. Call `agent.ToolDefinitions()` for their schemas and `agent.Call(ctx, name, arguments)` to dispatch; unknown arguments are rejected.
- **Rest.li queries** are assembled only from validated pieces (numeric IDs, allow-listed enums, URL-encoded URNs) and checked against a strict character set before sending.
- **Compared with the community `danielpopamd/linkedin-ads-mcp`:** the same reporting coverage in six read tools instead of 25 tools, with no write path; the token comes from the environment instead of a browser login and a token file; API errors are returned instead of being turned into empty lists; only transient errors are retried; ratios such as CTR and CPC are computed in Go; and input is validated before any request.

```go
client, err := evulinkedin.NewClientFromEnv()
if err != nil {
    return err
}
agent := evulinkedin.NewAgent(client)
result, err := agent.Call(ctx, "get_analytics", json.RawMessage(`{"account_id":"123456789","date_preset":"last_30d"}`))
```

## Boundaries

Read-only: no creation, editing, pausing, deleting, budgets, audiences, or image upload. Writes would follow the `evumarketing` pattern (validate first, apply only after explicit approval) and are not implemented.
