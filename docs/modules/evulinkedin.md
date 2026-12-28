# LinkedIn Ads module: `evulinkedin`

`evulinkedin` is the separate, **read-only** agent for LinkedIn Ads. It reads ad accounts, campaign groups, campaigns, creatives and performance analytics through the LinkedIn Marketing API. It cannot create, edit, pause, or delete anything: every request it sends is a GET. Facebook and Instagram have [`evumeta`](evumeta.md); Google Ads has [`evumarketing`](evumarketing.md).

## Setup

Set the token on the machine running `evuedit`. Never pass it as a flag or put it in a prompt: flags show up in the process list.

```sh
export LINKEDIN_ACCESS_TOKEN="your-linkedin-access-token"   # scopes r_ads and r_ads_reporting
# Optional:
export LINKEDIN_AD_ACCOUNT_ID="512345678"                     # account used when none is named
export LINKEDIN_API_VERSION="202611"                        # default is 202611
# Optional, to refresh an expired token in memory (only if LinkedIn issued your app a refresh token):
export LINKEDIN_CLIENT_ID="..." LINKEDIN_CLIENT_SECRET="..." LINKEDIN_REFRESH_TOKEN="..."
```

You need a LinkedIn developer app with the **Advertising API** product approved, and a LinkedIn user with a role (VIEWER is enough) on the ad accounts you read. Create the token in the developer portal's token generator or with LinkedIn's OAuth flow. LinkedIn access tokens last about 60 days; when one expires LinkedIn answers HTTP 401 and `evulinkedin` tells you to create a new token and update `LINKEDIN_ACCESS_TOKEN`. If all three refresh variables are set, it instead exchanges the refresh token once and keeps the new access token in memory only; nothing is written to disk. LinkedIn issues programmatic refresh tokens to a limited set of apps, so most users will simply replace the token.

LinkedIn retires each API version about a year after release. If requests fail with HTTP 426, set `LINKEDIN_API_VERSION` to a current version.

## Commands

Account IDs are the numeric IDs shown in Campaign Manager.

```sh
evuedit --module evulinkedin --action list_ad_accounts --status ACTIVE
evuedit --module evulinkedin --action get_ad_account --account-id 123456789
evuedit --module evulinkedin --action list_objects --account-id 123456789 --object-type campaigns --status ACTIVE
evuedit --module evulinkedin --action list_objects --account-id 123456789 --object-type creatives --campaign-id 987654321
evuedit --module evulinkedin --action get_object --account-id 123456789 --object-type creatives --object-id 555555555
evuedit --module evulinkedin --action get_analytics --account-id 123456789 --pivot CAMPAIGN --date-preset last_30d
evuedit --module evulinkedin --action get_analytics --account-id 123456789 --pivot MEMBER_JOB_FUNCTION --since 2026-11-01 --until 2026-11-30
evuedit --module evulinkedin --action get_analytics --account-id 123456789 --time-granularity DAILY --date-preset last_7d --metrics impressions,clicks,costInLocalCurrency
evuedit --module evulinkedin --action compare_periods --account-id 123456789 --since 2026-12-01 --until 2026-12-07 --compare-since 2026-11-24 --compare-until 2026-11-30
```

- `--page-size` and `--page-token` page through list results: pass `metadata.nextPageToken` as `--page-token`. Analytics is not paged by LinkedIn; a response holds up to 15,000 rows.
- `--output result.json` writes the result under `~/evueditout` (or `--output-dir`) instead of printing it; existing files are never overwritten.
- Presets `last_7d`, `last_14d`, `last_30d` (the default) and `last_90d` end yesterday; `this_month` and `year_to_date` end today; `last_month` is the previous calendar month. With `--since` and no `--until`, the range ends today.
- Pivots: `CAMPAIGN` (default), `CAMPAIGN_GROUP`, `CREATIVE`, `ACCOUNT`, `SHARE`, `COMPANY`, `CONVERSION`, `SERVING_LOCATION`, `CARD_INDEX`, `PLACEMENT_NAME`, `IMPRESSION_DEVICE_TYPE` and the member demographics `MEMBER_COMPANY_SIZE`, `MEMBER_INDUSTRY`, `MEMBER_SENIORITY`, `MEMBER_JOB_TITLE`, `MEMBER_JOB_FUNCTION`, `MEMBER_COUNTRY_V2`, `MEMBER_REGION_V2`, `MEMBER_COMPANY`, `MEMBER_DESIGNATED_MARKET_AREA`.
- Default metrics are `impressions`, `clicks`, `landingPageClicks`, `totalEngagements`, `costInLocalCurrency`, `costInUsd`, `externalWebsiteConversions` and `oneClickLeads`. `--metrics` takes LinkedIn metric names, up to 18.

The output is JSON with `action`, a one-line `answer`, and the LinkedIn `data`. Every analytics row also gets a `derived` object computed locally: `ctrPercent`, `cpm`, `cpc`, `costPerConversion`, `engagementRatePercent` and `conversionRatePercent`, each left out when its denominator is zero. `compare_periods` runs the same query for two ranges and returns both plus `changes` with the difference and percentage change per metric and row.

LinkedIn rules the agent enforces up front: `approximateMemberReach` cannot be combined with `MEMBER_*` pivots and needs a range of 92 days or fewer. Demographic data can lag by 24 to 48 hours, values with fewer than three events are dropped, and demographic pivot values come back as LinkedIn URNs rather than names.

## What the agent protects

- **Read-only.** There is no write path; the client only issues GET requests.
- **No token in results.** The access token, refresh token and client secret are redacted from every error and result.
- **Validated input.** IDs, statuses, pivots, metrics, dates, presets and page tokens are checked before any request is sent, and unknown arguments are rejected.
- **Real errors.** A permission, expiry or version problem is returned as an error, never as an empty list.
- **Retries.** HTTP 408, 429 and 5xx responses are retried up to three times with backoff, honoring `Retry-After`; other errors are not retried.

## `evuai` and server jobs

`evuai` selects this module under the `linkedin` agent for LinkedIn ad questions (`evuai --agent linkedin "which LinkedIn campaigns had the lowest cost per click last month"`).

The server advertises `evulinkedin` in `/v1/capabilities` only when `LINKEDIN_ACCESS_TOKEN` is set in the server environment. A job takes no file upload; submit the options and the result is a job-scoped `.json` file returned inline as `rawData` with the `answer`:

```js
const job = await client.submitJob({
  module: 'evulinkedin',
  options: { action: 'get_analytics', account_id: '123456789', pivot: 'CAMPAIGN', date_preset: 'last_30d' }
});
```

## Not included

Creating or changing campaign groups, campaigns, creatives, budgets or audiences; image upload; conversion rules, lead forms and saved audiences; resolving creative post content and demographic URNs to readable names; and workflows. Adding writes would need a validate-then-approve step like the one in `evumarketing`.
