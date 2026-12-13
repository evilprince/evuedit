# `evumarketing` agent: Google platform

`evumarketing` is the separate marketing API agent for the Google platform. Its Google Ads REST client targets API `v26`. It is separate from the image agent and the `evuads` CLI module: `evuads` renders campaign images, while `evumarketing` discovers Google Ads accounts, queries account data, and prepares API asset mutations.

The Go implementation is in [`internal/evumarketing`](../../internal/evumarketing). The CLI and `evuai` planner are documented in the [module usage guide](../modules/evumarketing.md). The Node client does not yet have a dedicated Google Ads helper.

## Configure the Google client

Create the client with the Google OAuth web client ID, client secret, and refresh token used by the application's Google OAuth flow. Keep these values in a secret manager or server environment and pass them into the constructor; never put them in prompts, tool arguments, or checked-in configuration.

```go
client := evumarketing.NewClient(
    ctx,
    googleClientID,
    googleClientSecret,
    googleRefreshToken,
    managerCustomerID, // empty when the user accesses the customer directly
)
agent := evumarketing.NewAgent(client)
```

The client requests the `https://www.googleapis.com/auth/adwords` scope. `golang.org/x/oauth2` exchanges the refresh token for short-lived access tokens and caches them in the OAuth transport while the process is running. The refresh token itself must be supplied by the application's existing credential store. `managerCustomerID` is optional; when present, the client sends it as `login-customer-id` after removing hyphens.

This client uses the Google Cloud managed access path and does not send a `developer-token` header. Confirm that the Google Cloud project has Google Ads API access enabled for this mode. Legacy access still requires its developer token; this client does not implement that header. See Google's [authentication and headers guide](https://developers.google.com/google-ads/api/rest/auth) and [developer token migration guide](https://developers.google.com/google-ads/api/docs/api-policy/developer-token).

## Available tools

Call `agent.ToolDefinitions()` to get the tool names, descriptions, and JSON parameter schemas. Dispatch a selected call with `agent.Call(ctx, name, arguments)`. The host should expose `upload_assets_to_google_ads` only when the user's current request explicitly says to upload or submit assets; selecting it is the user's authorization to apply the validated upload.

### `list_accessible_customers`

Takes an empty JSON object and returns the customer resource names directly accessible to the authenticated user:

```json
{}
```

This API method does not take a customer ID. A manager account's client accounts are not necessarily all listed; use the manager account and Google Ads customer-client queries when the user needs its hierarchy.

### `query_ads_metrics`

Runs a read-only Google Ads Query Language `searchStream` query. Customer IDs can include or omit hyphens; the client normalizes them to ten digits.

```json
{
  "customerId": "123-456-7890",
  "gaql": "SELECT campaign.id, campaign.name, metrics.impressions, metrics.clicks, metrics.cost_micros, metrics.conversions FROM campaign WHERE segments.date DURING LAST_30_DAYS"
}
```

Use GAQL fields and resources supported by v26. Cost is returned in micros; divide `metrics.cost_micros` by 1,000,000 to present the account currency amount. The method returns the API's streaming JSON response as raw JSON. It rejects malformed customer IDs and empty queries.

### `create_asset_or_mutate`

Accepts a customer ID and Google Ads asset mutation operations. The tool always sends `validateOnly: true` first and returns the validation response with a one-time `proposalId` and `requiresUserApproval: true`:

```json
{
  "customerId": "1234567890",
  "operations": [
    { "create": { "name": "Spring promotion", "textAsset": { "text": "Spring promotion" } } }
  ]
}
```

Show the validated operation and response to the user. Only after the user explicitly approves that preview should the host application call `agent.ApproveProposal(ctx, proposalID)`. The LLM tool dispatcher cannot approve its own proposal. Proposal state is held in memory and is lost when the process exits; do not treat an old proposal ID as valid after restart. The mutation endpoint currently targets Google Ads `assets:mutate`, not arbitrary campaign or budget mutation methods.

### `upload_assets_to_google_ads`

Accepts the same customer ID and operations as `create_asset_or_mutate`. The tool always sends `validateOnly: true` first, then applies the mutation and returns both the validation and upload results. The host should offer this tool to the planner only for an explicit user request such as “upload these assets to Google Ads” or “submit these assets.” It only creates standalone Google Ads assets; it does not publish campaigns or attach assets to campaigns.

### `reject_asset_proposal_and_request_revision`

Accepts a pending `proposalId`, discards the unsubmitted operation from this agent's in-memory state, and returns a prompt asking for a revised creative brief. It never removes assets already uploaded to Google Ads. The CLI's `reject_prepared_google_ads_assets` tool separately deletes only locally generated files recorded in the same named evuai session.

## Example tool dispatch

```go
definitions := agent.ToolDefinitions()
_ = definitions // expose these schemas to the marketing agent's LLM loop

result, err := agent.Call(ctx, "list_accessible_customers", json.RawMessage(`{}`))
if err != nil {
    return err
}
fmt.Println(string(result))
```

The host loop is responsible for selecting tools and passing their JSON arguments. For proposal-based UI approval, it can still display validation output and call `ApproveProposal` after collecting user consent. For conversational uploads, it should route only explicit upload/submit requests to `upload_assets_to_google_ads`. The current package does not implement the LLM loop or credential persistence.

## Current boundaries

- API version: Google Ads REST `v26`.
- Read operation: GAQL `searchStream`.
- Mutation operation: asset creation through `assets:mutate`, with mandatory `validateOnly` first. Conversational upload functions are exposed only for an explicit upload/submit request; proposal-based hosts can use the separate approval gate.
- The client has no retry policy, durable proposal store, OAuth consent/login flow, campaign creation, budget changes, or general-purpose mutate endpoint yet.
- `evuads` remains the image-generation module and is documented separately in [`docs/modules/evuads.md`](../modules/evuads.md).
