# Google marketing module: `evumarketing`

The `evumarketing` module connects to the Google Ads API v26 using OAuth credentials supplied by the host environment. It is the API agent for account discovery, read-only GAQL queries, and asset creation. When a request needs campaign images uploaded, its `generate_and_upload_assets` action runs the existing `evuads` renderer, builds Google image asset operations from the output files, and sends the batch through validation and approval.

## Setup

Set the Google OAuth web client ID, client secret, and refresh token on the machine running `evuedit`. The client ID and secret must belong to the Google Cloud OAuth client used to obtain the refresh token.

```sh
export GOOGLE_ADS_CLIENT_ID="your-google-oauth-client-id"
export GOOGLE_ADS_CLIENT_SECRET="your-google-oauth-client-secret"
export GOOGLE_ADS_REFRESH_TOKEN="your-google-refresh-token"
# Optional, for API requests through a manager account:
export GOOGLE_ADS_LOGIN_CUSTOMER_ID="1234567890"
```

Keep these values in a secret manager or protected environment. Do not pass them as CLI options or include them in prompts. The client requests the Google Ads OAuth scope and refreshes access tokens through `golang.org/x/oauth2`.

This client sends OAuth bearer authentication and optional `login-customer-id`; it does not send a developer token. Configure Google Cloud managed access for the project. Legacy Google Ads API access requires a developer token and is not supported by this module.

## Discover accounts

```sh
evuedit --module evumarketing --platform google --action list_accessible_customers
```

This returns customer resource names directly accessible to the signed-in Google user.

## Query account data

Use `query_ads_metrics` with a customer ID and a read-only GAQL `SELECT` query:

```sh
evuedit --module evumarketing --platform google \
  --action query_ads_metrics \
  --customer-id 1234567890 \
  --gaql 'SELECT campaign.id, campaign.name, metrics.impressions, metrics.clicks, metrics.cost_micros, metrics.conversions FROM campaign WHERE segments.date DURING LAST_30_DAYS'
```

The client accepts ten digit IDs with or without hyphens. `metrics.cost_micros` is in micros; divide it by 1,000,000 to display the account currency amount. GAQL fields must be supported by v26.

## Create a Google Ads asset

Pass the Google Ads API `operations` array as JSON. The module always sends a validation-only request first, prints the validation response, and waits for the exact confirmation word `APPLY` before sending the mutation:

```sh
evuedit --module evumarketing --platform google \
  --action create_asset_or_mutate \
  --customer-id 1234567890 \
  --operations '[{"create":{"name":"Spring promotion","textAsset":{"text":"Spring promotion"}}}]'
```

Review the validation output before entering `APPLY`. Any other response cancels without making a change. When run as a server job, the module returns the validation preview but does not apply it because the server job API does not yet have an interactive approval endpoint. The proposal ID is in-memory and only valid within that process.

The current mutation support is limited to Google Ads `assets:mutate`. It does not create or publish campaigns, ad groups, ads, or budgets. Use the module's read-only tools and asset creation as building blocks; campaign publishing operations still need implementation.

## Generate with `evuads` and upload with `evumarketing`

Use this combined action when the request asks for campaign image sizes and asks to upload them to a Google Ads account. It calls the `evuads` image renderer internally, then builds one `assets:mutate` operation per generated image. Pass the source file, target account, and campaign image preset:

```sh
evuedit --module evumarketing --platform google \
  --action generate_and_upload_assets \
  --customer-id 1234567890 \
  --adtype performance_max \
  --file ./product.jpg \
  --logo ./brand.png
```

The operation generates the configured Performance Max image sizes, including logo sizes when `--logo` is supplied. The generated JPG files follow the `evuads` naming and output rules. The module then returns a validation preview for the complete asset batch. Inspect it and type `APPLY` to upload the assets. Set `--fit crop` or `--padding auto` (or a solid `#RRGGBB`) to control rendering; defaults are `pad` and `blur`.

The combined action uploads standalone account assets. It does not attach them to an existing campaign or publish a campaign. Server-submitted jobs can render and validate the batch, but the server API currently has no interactive approval step, so it does not apply the upload. Run the suggested command locally to review and approve the batch.

The server Node client can submit the same generation/validation action with file uploads:

```js
const job = await client.submitJob({
  module: 'evumarketing',
  options: {
    platform: 'google',
    action: 'generate_and_upload_assets',
    customer_id: '1234567890',
    adtype: 'performance_max',
    file: null,
    logo: null,
    gaql: '',
    operations: '',
    fit: null,
    padding: null,
    output_dir: null
  },
  files: { file: './product.jpg', logo: './brand.png' }
});
```

The server job returns the validation preview in its progress output. It does not apply the upload because the server API currently has no interactive approval endpoint. Run the local CLI command above to review and approve the batch.

## `evuai` planner

The planner recognizes this as the separate `evumarketing` agent:

```sh
evuai --agent evumarketing "show Google Ads customers"
evuai --agent evumarketing "query clicks and conversions for my account this month"
```

`evuai` prints a suggested command; it does not execute it. Run the suggested `evuedit --module evumarketing ...` command to make the API request. Planner and command-line use both require the OAuth environment variables above.

## Errors and limits

The module reports missing OAuth environment variables, invalid customer IDs, missing or invalid GAQL/operations, Google API errors, and canceled or unavailable approvals. Access to accounts and resources is determined by the Google user's permissions and the Google Cloud project's Ads API access. API request retries, OAuth consent/login, persistent proposal storage, campaign mutations, and budget controls are not implemented yet.
