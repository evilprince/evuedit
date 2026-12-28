# Meta Ads module: `evumeta`

`evumeta` is the separate, **read-only** agent for Meta (Facebook and Instagram) Ads. It reads ad accounts, campaigns, ad sets, ads, creatives, performance insights, and change history through the Meta Marketing (Graph) API. It cannot create, edit, pause, or delete anything: every request it sends is a GET. Google Ads has its own agent, [`evumarketing`](evumarketing.md).

## Setup

Set the credentials on the machine running `evuedit`. Never pass them as flags or put them in prompts: flags show up in the process list.

```sh
export META_ACCESS_TOKEN="your-meta-access-token"   # needs the ads_read permission
# Optional:
export META_AD_ACCOUNT_ID="act_123456789"         # account used when none is named
export META_APP_SECRET="your-app-secret"            # adds appsecret_proof to each request
export META_API_VERSION="v26.0"                     # default is v26.0
```

Use a long-lived or system-user token. A short-lived user token expires in about an hour, and Meta reports an expired token as error code 190; `evumeta` then tells you to create a new token and update `META_ACCESS_TOKEN`. The token is redacted from every error and result.

## Commands

```sh
evuedit --module evumeta --action list_ad_accounts
evuedit --module evumeta --action get_ad_account --account-id act_123456789
evuedit --module evumeta --action list_objects --parent-id act_123456789 --object-type campaigns --effective-status ACTIVE
evuedit --module evumeta --action list_objects --parent-id 120200000000000 --object-type ads
evuedit --module evumeta --action get_object --object-id 120200000000000 --fields name,status,effective_status
evuedit --module evumeta --action get_insights --object-id act_123456789 --level campaign --date-preset last_7d
evuedit --module evumeta --action get_insights --object-id act_123456789 --since 2026-11-01 --until 2026-11-30 --breakdowns age,gender
evuedit --module evumeta --action get_activities --object-id act_123456789 --since 2026-11-01
```

`--limit` (1-500) and `--after` page through results: pass the cursor from `paging.cursors.after` as `--after`. `--output result.json` writes the result under `~/evueditout` (or `--output-dir`) instead of printing it; existing files are never overwritten.

The output is JSON with `action`, a one-line `answer`, and the Graph `data`. Money fields such as `spend` come back as the account-currency strings Meta returns, not micros.

## What the agent protects

- **Read-only.** There is no write path; the client only issues GET requests.
- **No token in results.** Meta's `paging.next` URLs embed the access token, so they are removed. Results carry `paging.hasNextPage` and the cursor instead.
- **Validated input.** IDs, field lists, statuses, dates, presets, breakdowns, limits, and cursors are checked before any request is sent. An ad account ID must look like `act_<digits>`.
- **Rate limits.** Meta rate-limit and transient errors are retried up to three times with backoff, honoring `Retry-After`.

## `evuai` and server jobs

`evuai` selects this module under the `meta` agent for Facebook or Instagram ad questions (`evuai --agent meta "how much did my Facebook campaigns spend last week"`). The `inference` agent can also answer these questions. Google Ads requests go to `evumarketing`.

The server advertises `evumeta` in `/v1/capabilities` only when `META_ACCESS_TOKEN` is set in the server environment. A job takes no file upload; submit the options and the result is a job-scoped `.json` file returned inline as `rawData` with the `answer`:

```js
const job = await client.submitJob({
  module: 'evumeta',
  options: { action: 'get_insights', object_id: 'act_123456789', level: 'campaign', date_preset: 'last_7d' }
});
```

## Not included

Creating or changing campaigns, ad sets, ads, creatives, budgets, or audiences; uploading ad images; Instagram organic content; and workflows. Adding writes would need a validate-then-approve step like the one in `evumarketing`.
