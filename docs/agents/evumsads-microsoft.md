# `evumsads` agent: Microsoft Advertising

`evumsads` is the separate, read-only Microsoft Advertising agent, built like [`evutiktok`](evutiktok-tiktok.md) and [`evulinkedin`](evulinkedin-linkedin.md): a Go client and agent in [`internal/evumsads`](../../internal/evumsads), a CLI module in `evumsads.go`, a strict schema in [`tools/evumsads/tools.json`](../../tools/evumsads/tools.json), and an `msads` agent in the `evuai` planner. Usage is in the [module guide](../modules/evumsads.md).

## Design

- **API:** Microsoft Advertising REST (v13) on fixed `*.api.bingads.microsoft.com` hosts (or the sandbox hosts). Redirects are not followed.
- **Auth:** `MSADS_ACCESS_TOKEN` and `MSADS_DEVELOPER_TOKEN` from the environment; `CustomerId` and `CustomerAccountId` headers on campaign and report calls. Optional in-memory refresh on a 401. No OAuth login flow in `evuedit`.
- **Tools:** `list_accounts`, `list_objects`, `get_report`, `compare_periods`, `list_report_options`. Unknown arguments are rejected.
- **Reports:** submit, poll (5 seconds, growing to 15), download, unzip and parse the CSV; compare runs two reports. Size caps apply to the download and the unpacked file.
- **Errors:** the REST error body is not documented precisely, so the client extracts a code and message from whatever JSON comes back and redacts every credential.
- **Retries:** only rate limits (code 117, HTTP 429), 408 and 5xx.

## Boundaries

Read-only: no creation, editing, pausing, deleting, budgets, audiences or uploads. Writes would follow the `evumarketing` pattern (validate first, apply only after explicit approval) and are not implemented.
