# Google marketing module: `evumarketing`

The `evumarketing` module connects to the Google Ads API v26 using OAuth credentials supplied by the host environment. It is the API agent for account discovery, read-only GAQL queries, and image asset uploads. An explicit request to upload/submit selects the `upload_assets_to_google_ads` tool, which renders the campaign sizes, validates with `validateOnly: true`, then applies the upload. The user's explicit submit request is the approval; there is no `APPLY` prompt. A request to generate or preview assets alone uses `evuads` and does not contact Google Ads.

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

Pass the Google Ads API `operations` array as JSON. The `create_asset_or_mutate` CLI action validates and prints the operation but does not upload it. For a user request that explicitly says upload or submit, the separate `upload_assets_to_google_ads` function validates and applies the operation:

```sh
evuedit --module evumarketing --platform google \
  --action create_asset_or_mutate \
  --customer-id 1234567890 \
  --operations '[{"create":{"name":"Spring promotion","textAsset":{"text":"Spring promotion"}}}]'
```

The dedicated `upload_assets_to_google_ads` function is the explicit approval step. It returns both the validation preview and the applied result. Host applications can still use the proposal API to collect approval through their own UI.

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

The operation generates the configured Performance Max image sizes, including logo sizes when `--logo` is supplied. The generated JPG files follow the `evuads` naming and output rules. It validates the complete batch, then uploads it because invoking this action explicitly requests upload. Set `--fit crop` or `--padding auto` (or a solid `#RRGGBB`) to control rendering; defaults are `pad` and `blur`.

The combined action uploads standalone account assets. It does not attach them to an existing campaign or publish a campaign. A server job submitted with this action also uploads after validation; submitting the job is the explicit request.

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

The server job returns the validation and upload result in its progress output. Submitting this job is an explicit upload request.

### Prepare, upload, or reject across turns

Use the same named `--session` to keep a generated local asset batch pending between CLI calls. The first request generates files under the configured output directory and records their exact paths in the private session file; it does not upload them:

```sh
evuai --session spring-ads --query "Prepare Performance Max assets from ./product.jpg"
```

Then the user can say:

```sh
evuai --session spring-ads --query "Submit these assets to Google Ads customer 1234567890"
```

The planner selects `upload_prepared_google_ads_assets`, which revalidates the recorded files and uploads them. To reject the pending batch instead:

```sh
evuai --session spring-ads --query "Reject these and try a new version"
```

The reject tool deletes only the generated local files recorded in that session, clears the pending batch, and asks for a new creative brief. It never deletes assets already uploaded to Google Ads. Rejection requires the same session used to prepare the batch.

## `evuai` planner

The planner recognizes this as the separate `evumarketing` agent:

```sh
evuai --agent evumarketing "show Google Ads customers"
evuai --agent evumarketing "query clicks and conversions for my account this month"
```

`evuai` executes selected module functions by default and logs the equivalent command to stderr. Use `--plan-only` to inspect the selected function and command without executing it. For a multi-turn prepare/upload/reject flow, pass the same `--session` value on each request. Planner and command-line use both require the OAuth environment variables above.

## Errors and limits

The module reports missing OAuth environment variables, invalid customer IDs, missing or invalid GAQL/operations, Google API errors, and canceled or unavailable approvals. Access to accounts and resources is determined by the Google user's permissions and the Google Cloud project's Ads API access. API request retries, OAuth consent/login, persistent proposal storage, campaign mutations, and budget controls are not implemented yet.
