# Google Analytics module: `evuanalytics`

Read-only Google Analytics 4. It lists properties, runs reports and realtime reports, and lists available fields. It cannot change anything.

## Set up

1. In a Google Cloud project, enable the **Google Analytics Data API** and **Google Analytics Admin API**.
2. Get a refresh token for your OAuth client with the scope `https://www.googleapis.com/auth/analytics.readonly`. A Google Ads token does not have this scope.
3. Set the environment:

```bash
export GOOGLE_ANALYTICS_CLIENT_ID="..."
export GOOGLE_ANALYTICS_CLIENT_SECRET="..."
export GOOGLE_ANALYTICS_REFRESH_TOKEN="..."
export GOOGLE_ANALYTICS_PROPERTY_ID="123456789"   # used when none is named
```

`GOOGLE_ANALYTICS_ACCESS_TOKEN` can be set instead of the first three. It expires in about an hour.

## Use

```bash
evuedit --module evuanalytics --action list_properties
evuedit --module evuanalytics --action run_report --metrics activeUsers,sessions --start-date 7daysAgo --end-date yesterday
evuedit --module evuanalytics --action run_report --dimensions pagePath --metrics screenPageViews --order-by -screenPageViews --limit 10
evuedit --module evuanalytics --action run_realtime_report --dimensions country
evuedit --module evuanalytics --action list_fields
```

The `analytics` and `inference` agents of `evuai` can answer these questions, for example `evuai --agent inference --query "how many visitors did my site have in the last 7 days?"`.

On the server, `evuanalytics` is listed in `/v1/capabilities` only when credentials are set, and a job returns a `.json` result. On a shared server every user sees the same Google account.

## Not included

Comparing two date ranges, filters, funnels, and any change to Analytics settings.
