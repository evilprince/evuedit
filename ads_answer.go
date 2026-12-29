package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// The ads platforms name the same things differently. These helpers describe any
// of their result rows in plain sentences. Keys are compared in lower case with
// punctuation removed, after the "metrics" and "dimensions" wrappers are dropped.

var adsTitleKeys = []string{
	"campaignname", "campaigngroupname", "adsetname", "adgroupname", "adname", "keyword", "objectname",
	"advertisername", "accountname", "name", "descriptivename", "campaigndescriptivename",
	"customerdescriptivename", "campaigngroup", "pivotvalues", "key", "campaignid", "adgroupid", "adid", "accountid", "advertiserid", "id",
}

// adsFields lists what a row may report, in the order it is said.
var adsFields = []struct {
	key, label string
	money      bool
}{
	{"eventtype", "change", false}, {"eventtime", "at", false},
	{"status", "status", false}, {"effectivestatus", "status", false}, {"campaignstatus", "status", false}, {"accountstatus", "status", false},
	{"impressions", "impressions", false}, {"clicks", "clicks", false}, {"reach", "people reached", false},
	{"spend", "spend", true}, {"cost", "spend", true}, {"costmicros", "spend", true}, {"costinlocalcurrency", "spend", true}, {"costinusd", "spend (USD)", true},
	{"ctrpercent", "click-through rate", false}, {"cpc", "cost per click", true}, {"averagecpc", "cost per click", true}, {"cpm", "cost per 1,000 impressions", true},
	{"conversions", "conversions", false}, {"conversion", "conversions", false}, {"externalwebsiteconversions", "conversions", false},
	{"oneclickleads", "leads", false}, {"leads", "leads", false},
	{"amountspent", "total spend", true}, {"currency", "currency", false}, {"currencycode", "currency", false},
}

var metaAccountStatuses = map[string]string{"1": "active", "2": "disabled", "3": "unsettled", "7": "pending review", "9": "in grace period", "101": "closed"}

// Meta reports amount_spent in the currency's smallest unit; these have none.
var wholeUnitCurrencies = map[string]bool{"CLP": true, "COP": true, "CRC": true, "HUF": true, "ISK": true, "IDR": true, "JPY": true, "KRW": true, "PYG": true, "TWD": true, "VND": true}

func adsKey(key string) string {
	var clean strings.Builder
	for _, r := range strings.ToLower(key) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			clean.WriteRune(r)
		}
	}
	return clean.String()
}

func adsScalar(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	case bool:
		return strconv.FormatBool(typed)
	case []any:
		var parts []string
		for _, item := range typed {
			if text := adsScalar(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

// flattenAdsRow turns {"campaign":{"name":"x"}} into campaignname=x, and a
// comparison {"spend":{"current":2,"previous":1}} into spend="2 (before: 1)".
func flattenAdsRow(row map[string]any) map[string]string {
	flat := map[string]string{}
	var walk func(prefix string, value map[string]any)
	walk = func(prefix string, value map[string]any) {
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			name := adsKey(key)
			if name != "metrics" && name != "dimensions" && name != "derived" {
				name = prefix + name
			} else {
				name = prefix
			}
			child, nested := value[key].(map[string]any)
			if !nested {
				if text := adsScalar(value[key]); text != "" {
					flat[name] = text
				}
				continue
			}
			current, hasCurrent := child["current"]
			previous, hasPrevious := child["previous"]
			if hasCurrent || hasPrevious {
				flat[name] = fmt.Sprintf("%s (before: %s)", orZero(adsScalar(current)), orZero(adsScalar(previous)))
				continue
			}
			walk(name, child)
		}
	}
	walk("", row)
	return flat
}

func orZero(value string) string {
	if value == "" {
		return "0"
	}
	return value
}

func adsValue(key string, money bool, value, currency string) string {
	if key == "accountstatus" {
		if label := metaAccountStatuses[value]; label != "" {
			return label
		}
	}
	if key == "status" || key == "effectivestatus" || key == "campaignstatus" {
		return strings.ToLower(strings.ReplaceAll(value, "_", " "))
	}
	if key == "ctrpercent" {
		return value + "%"
	}
	if !money {
		return value
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return value // a comparison, already worded
	}
	if key == "costmicros" || key == "averagecpc" && number >= 10000 {
		number /= 1e6
	}
	if key == "amountspent" && !wholeUnitCurrencies[currency] {
		number /= 100
	}
	return strings.TrimSpace(fmt.Sprintf("%.2f %s", number, currency))
}

// describeAdsRow returns the row's title, if it has one, and its details.
func describeAdsRow(row map[string]string) (string, string) {
	title, titleKey := "", ""
	for _, key := range adsTitleKeys {
		if row[key] != "" {
			title, titleKey = row[key], key
			break
		}
	}
	currency := row["currency"]
	for _, key := range []string{"currencycode", "customercurrencycode"} {
		if currency == "" {
			currency = row[key]
		}
	}
	var parts []string
	said := map[string]bool{}
	for _, field := range adsFields {
		value := row[field.key]
		for _, prefix := range []string{"campaign", "customer", "adgroup"} {
			if value == "" {
				value = row[prefix+field.key]
			}
		}
		if value == "" || said[field.label] || field.label == "currency" && said["total spend"] {
			continue
		}
		said[field.label] = true
		unit := currency
		if field.key == "costinusd" {
			unit = "USD"
		}
		parts = append(parts, field.label+" "+adsValue(field.key, field.money, value, unit))
	}
	if title != "" && !strings.HasSuffix(titleKey, "id") {
		for _, key := range []string{"id", "accountid", "campaignid"} {
			if row[key] != "" {
				parts = append(parts, "ID "+row[key])
				break
			}
		}
	} else if title != "" {
		title = "ID " + title
	}
	return title, strings.Join(parts, ", ")
}

// adsPeriod words a date range; empty when the request has none.
func adsPeriod(preset, since, until string) string {
	switch {
	case since != "" && until != "":
		return fmt.Sprintf("from %s to %s", since, until)
	case since != "":
		return "since " + since
	case preset == "":
		return ""
	case preset == "today" || preset == "yesterday":
		return preset
	case strings.HasPrefix(preset, "last_") && strings.HasSuffix(preset, "d"):
		return "in the last " + strings.TrimSuffix(strings.TrimPrefix(preset, "last_"), "d") + " days"
	}
	return strings.ReplaceAll(preset, "_", " ")
}

// adsAnswer describes result rows. what names them, such as "campaigns".
func adsAnswer(platform, what, period string, rows []any, more bool) string {
	subject := platform
	if period != "" {
		subject += " " + period
	}
	if len(rows) == 0 {
		return fmt.Sprintf("%s: no %s found. This is normal if nothing ran in that time or nothing has been created yet.", subject, what)
	}
	var lines []string
	for i, item := range rows {
		if i == maxAnswerItems {
			break
		}
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		title, details := describeAdsRow(flattenAdsRow(object))
		switch {
		case title != "" && details != "":
			lines = append(lines, fmt.Sprintf("%d. %s: %s", i+1, title, details))
		case title != "" || details != "":
			lines = append(lines, fmt.Sprintf("%d. %s%s", i+1, title, details))
		}
	}
	if len(lines) == 0 {
		return fmt.Sprintf("%s: found %d %s; see the result data for details.", subject, len(rows), what)
	}
	if len(rows) == 1 {
		lines[0] = strings.TrimPrefix(lines[0], "1. ")
	}
	text := subject + ":\n" + strings.Join(lines, "\n")
	if len(rows) > maxAnswerItems {
		text += fmt.Sprintf("\nThere are %d more %s in the result data.", len(rows)-maxAnswerItems, what)
	}
	if more {
		text += "\nThe platform has more results than were fetched."
	}
	return text
}

// googleAdsAnswer reads the Google Ads responses: searchStream batches of
// results, or the list of accessible customers.
func googleAdsAnswer(data any) string {
	if object, ok := data.(map[string]any); ok {
		if names, ok := object["resourceNames"].([]any); ok {
			rows := []any{}
			for _, name := range names {
				rows = append(rows, map[string]any{"id": strings.TrimPrefix(adsScalar(name), "customers/")})
			}
			return adsAnswer("Google Ads", "accounts", "", rows, false)
		}
	}
	batches, ok := data.([]any)
	if !ok {
		batches = []any{data}
	}
	rows := []any{}
	for _, batch := range batches {
		if object, ok := batch.(map[string]any); ok {
			results, _ := object["results"].([]any)
			rows = append(rows, results...)
		}
	}
	return adsAnswer("Google Ads", "results", "", rows, false)
}
