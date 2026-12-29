# Microsoft Advertising module: `evumsads`

`evumsads` is the separate, **read-only** agent for Microsoft Advertising (Bing Ads). It reads accounts, campaigns, ad groups, ads and performance reports through Microsoft's REST API. It cannot create, edit, pause, or delete anything. Other platforms: [`evumeta`](evumeta.md), [`evulinkedin`](evulinkedin.md), [`evutiktok`](evutiktok.md), [`evumarketing`](evumarketing.md) (Google).

It uses the REST interface only. Microsoft has announced that the older SOAP interface is scheduled for full deprecation on 31 January 2027.

## Setup

Set these on the machine running `evuedit`. Never pass them as flags or put them in a prompt: flags show up in the process list.

```sh
export MSADS_ACCESS_TOKEN="a Microsoft Advertising OAuth access token"
export MSADS_DEVELOPER_TOKEN="your Microsoft Advertising developer token"
export MSADS_CUSTOMER_ID="1234567"            # needed for campaigns and reports
export MSADS_ACCOUNT_IDS="111111,222222"      # optional allow-list; the first is used when none is named
# Optional: MSADS_SANDBOX=true uses Microsoft's sandbox.
# Optional, to renew an expired access token in memory (nothing is written to disk):
export MSADS_CLIENT_ID="..." MSADS_REFRESH_TOKEN="..."   # plus MSADS_CLIENT_SECRET for web apps
```

Microsoft Advertising has two credentials: a **developer token** for your app and a **user OAuth token** for the person whose accounts you read (scope `https://ads.microsoft.com/msads.manage`). There is no app-only sign-in, so every call acts as a user. Access tokens last about an hour; refresh tokens last longer but can be revoked at any time. `list_accounts` shows your accounts; its `ParentCustomerId` is the value for `MSADS_CUSTOMER_ID`.

## Commands

```sh
evuedit --module evumsads --action list_accounts
evuedit --module evumsads --action list_objects --account-id 111111 --object-type campaigns
evuedit --module evumsads --action list_objects --account-id 111111 --object-type adgroups --campaign-id 987654321
evuedit --module evumsads --action get_report --account-id 111111 --report-type campaign --date-preset last_30d
evuedit --module evumsads --action get_report --account-id 111111 --report-type keyword --columns Keyword,Clicks,Spend --aggregation daily --since 2026-12-01 --until 2026-12-14
evuedit --module evumsads --action compare_periods --account-id 111111 --report-type campaign --since 2026-12-01 --until 2026-12-14 --compare-since 2026-11-17 --compare-until 2026-11-30
evuedit --module evumsads --action list_report_options
```

Output is JSON `{action, answer, data}`. Use `--output result.json` to save it under `~/evueditout`.

## Reports

Microsoft builds reports asynchronously: `evumsads` submits the request, polls until it is ready, downloads the ZIP and returns the rows. This can take a few minutes; it gives up after 5 minutes and returns the report request ID. Rules enforced before any request is sent (see `list_report_options`):

- columns come from a curated list; each report needs at least one attribute and one statistic column;
- daily, weekly and monthly reports get the `TimePeriod` column added automatically;
- date ranges are custom ranges of at most 365 days that do not end in the future;
- at most 40 columns, 300 campaign IDs and 5000 returned rows.

The report download link is only followed if it points at a Microsoft host, and no credentials are sent to it.

## Status

The paths, headers and columns follow Microsoft's REST documentation, but the error body format, some status values and the account-search filter values were not documented on the pages read, and nothing has run against the live API or sandbox yet. Test with your own sandbox or account before relying on it.
