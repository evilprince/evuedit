package evutiktok

// Metric describes one report metric the agent accepts.
type Metric struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Format      string `json:"format"`
}

// Level describes one report data level and the ID dimension it groups by.
type Level struct {
	Name        string `json:"name"`
	IDDimension string `json:"idDimension"`
}

// A curated subset of TikTok's report metrics. Anything else is rejected with a
// pointer to list_report_options, which keeps requests inside metrics this
// project has actually checked. Money metrics are in the advertiser's currency.
var metricCatalog = []Metric{
	{"spend", "Total amount spent", "core", "currency"},
	{"impressions", "Times the ads were shown", "core", "number"},
	{"clicks", "Clicks on the ads", "core", "number"},
	{"ctr", "Click-through rate, clicks / impressions x 100", "core", "percentage"},
	{"cpm", "Cost per 1,000 impressions", "core", "currency"},
	{"cpc", "Cost per click", "core", "currency"},
	{"reach", "Unique users reached", "core", "number"},
	{"frequency", "Average impressions per user reached", "core", "number"},
	{"cost_per_1000_reached", "Cost per 1,000 users reached", "core", "currency"},
	{"cost_per_result", "Cost per optimization-goal result", "core", "currency"},

	{"video_play_actions", "Video plays", "video", "number"},
	{"video_watched_2s", "Video views of at least 2 seconds", "video", "number"},
	{"video_watched_6s", "Video views of at least 6 seconds", "video", "number"},
	{"video_views_p25", "Views that reached 25% of the video", "video", "number"},
	{"video_views_p50", "Views that reached 50% of the video", "video", "number"},
	{"video_views_p75", "Views that reached 75% of the video", "video", "number"},
	{"video_views_p100", "Views that reached 100% of the video", "video", "number"},
	{"average_video_play", "Average seconds of video watched per play", "video", "number"},
	{"engaged_view", "Engaged views", "video", "number"},

	{"engagements", "Total engagements", "social", "number"},
	{"likes", "Likes", "social", "number"},
	{"comments", "Comments", "social", "number"},
	{"shares", "Shares", "social", "number"},
	{"follows", "New followers", "social", "number"},
	{"profile_visits", "Profile visits", "social", "number"},

	{"complete_payment", "Completed payments (website events)", "conversion", "number"},
	{"total_complete_payment_value", "Value of completed payments", "conversion", "currency"},
	{"complete_payment_roas", "Return on ad spend for completed payments", "conversion", "number"},
	{"cost_per_complete_payment", "Cost per completed payment", "conversion", "currency"},
	{"registration", "Registrations (app events)", "conversion", "number"},
	{"app_install", "App installs", "conversion", "number"},
	{"purchase", "Purchases (app events)", "conversion", "number"},
}

var metricByKey = func() map[string]Metric {
	result := make(map[string]Metric, len(metricCatalog))
	for _, metric := range metricCatalog {
		result[metric.Key] = metric
	}
	return result
}()

// AUCTION levels only; reservation campaigns are not covered.
var levelCatalog = []Level{
	{"AUCTION_ADVERTISER", "advertiser_id"},
	{"AUCTION_CAMPAIGN", "campaign_id"},
	{"AUCTION_ADGROUP", "adgroup_id"},
	{"AUCTION_AD", "ad_id"},
}

var levelByName = func() map[string]Level {
	result := make(map[string]Level, len(levelCatalog))
	for _, level := range levelCatalog {
		result[level.Name] = level
	}
	return result
}()

// Extra breakdowns allowed next to the level's ID dimension. Time breakdowns are
// chosen with time_granularity instead.
var breakdownDimensions = map[string]bool{"country_code": true}

// Time granularities. TikTok allows only one time dimension per request, and a
// lifetime query takes no dates and no time dimension.
var timeGranularities = map[string]string{"total": "", "day": "stat_time_day", "hour": "stat_time_hour", "lifetime": ""}

// defaultMetrics are valid at every data level.
var defaultMetrics = []string{"spend", "impressions", "clicks", "ctr", "cpc", "cpm"}

const (
	maxMetrics       = 30
	maxDateRangeDays = 365
)

// RulesSummary lists the report rules the agent enforces, for list_report_options.
var RulesSummary = []string{
	"Exactly one ID dimension per request, chosen by data_level: advertiser_id, campaign_id, adgroup_id or ad_id.",
	"Only one time dimension per request, chosen by time_granularity: day or hour. total returns one row per ID for the date range.",
	"A lifetime query takes no dates and no time dimension.",
	"Date ranges are at most 365 days and cannot end in the future.",
	"At most 30 metrics per request; metrics must come from this catalog.",
	"The only extra breakdown is country_code.",
}
