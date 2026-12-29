# TikTok Ads module: `evutiktok`

`evutiktok` is the separate, **read-only** agent for TikTok Ads. It reads advertiser accounts, campaigns, ad groups, ads and performance reports through the TikTok Business API. It cannot create, edit, pause, or delete anything: every request it sends is a GET. Facebook and Instagram have [`evumeta`](evumeta.md), LinkedIn has [`evulinkedin`](evulinkedin.md), and Google Ads has [`evumarketing`](evumarketing.md).

## Setup

Set these on the machine running `evuedit`. Never pass the token as a flag or put it in a prompt: flags show up in the process list.

```sh
export TIKTOK_ACCESS_TOKEN="your-tiktok-business-access-token"
export TIKTOK_ADVERTISER_IDS="7000000000001,7000000000002"   # accounts the token may read; the first is used when none is named
```

`TIKTOK_ADVERTISER_IDS` lists the accounts for `list_advertisers` and restricts every call to those accounts, so the app secret is never needed. Without it, pass `--advertiser-id` yourself on each call.

You need a TikTok for Business developer app with the Marketing API (Ads Management and Reporting) permissions approved, and an access token authorized by an advertiser account admin. If TikTok answers with an authentication error (code 40100), create a new token and update `TIKTOK_ACCESS_TOKEN`. TikTok returns HTTP 200 for most failures, so `evutiktok` checks the response `code` and reports the error message and request ID.

## Commands

```sh
evuedit --module evutiktok --action list_advertisers
evuedit --module evutiktok --action get_advertiser_info --advertiser-id 7000000000001
evuedit --module evutiktok --action list_objects --advertiser-id 7000000000001 --object-type campaigns --status ENABLE
evuedit --module evutiktok --action get_insights --advertiser-id 7000000000001 --data-level AUCTION_CAMPAIGN --date-preset last_30d
evuedit --module evutiktok --action get_insights --advertiser-id 7000000000001 --metrics spend,clicks,ctr --time-granularity day --since 2026-12-01 --until 2026-12-14
evuedit --module evutiktok --action compare_periods --advertiser-id 7000000000001 --since 2026-12-01 --until 2026-12-14 --compare-since 2026-11-17 --compare-until 2026-11-30
evuedit --module evutiktok --action list_report_options
```

Output is JSON `{action, answer, data}`. Use `--output result.json` to save it under `~/evueditout`.

## Report rules

`get_insights` accepts a curated set of metrics (run `list_report_options`) and rejects invalid requests before calling TikTok:

- one ID dimension per request, chosen by `--data-level`;
- one time dimension per request, chosen by `--time-granularity` (`total`, `day`, `hour`); `lifetime` takes no dates;
- date ranges of at most 365 days that do not end in the future;
- at most 30 metrics, from the catalog; the only extra breakdown is `country_code`.

Large TikTok IDs are returned as exact text, never rounded. The metric catalog is adapted from the Apache-2.0 `getmcpads-com/tiktok-ads-mcp-server`; see `internal/evutiktok/NOTICE.md`.

## Status

The endpoint paths, parameters and error codes come from community projects and have not yet been run against the live TikTok API or checked line by line against TikTok's documentation. Test with your own token before relying on it.
