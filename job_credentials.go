package main

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"evuedit/internal/evuanalytics"
	"evuedit/internal/evumarketing"
)

// A trusted backend may send one end user's ad account with a job. The values
// live only in memory for that job: they are never written to disk or logged.

type googleAdsCredentials struct {
	AccessToken string `json:"accessToken"`
	CustomerID  string `json:"customerId"`
}

type googleAdsCredentialsKey struct{}

type googleAnalyticsCredentials struct {
	AccessToken string `json:"accessToken"`
	PropertyID  string `json:"propertyId"` // empty only when listing properties
}

type googleAnalyticsCredentialsKey struct{}

// jobCredentials holds the one account a job may carry.
type jobCredentials struct {
	GoogleAds       *googleAdsCredentials       `json:"googleAds"`
	GoogleAnalytics *googleAnalyticsCredentials `json:"googleAnalytics"`
}

// module is the only module allowed to receive these credentials.
func (c *jobCredentials) module() string {
	if c.GoogleAds != nil {
		return "evumarketing"
	}
	return "evuanalytics"
}

func (c *jobCredentials) attach(ctx context.Context) context.Context {
	if c.GoogleAds != nil {
		return context.WithValue(ctx, googleAdsCredentialsKey{}, c.GoogleAds)
	}
	return context.WithValue(ctx, googleAnalyticsCredentialsKey{}, c.GoogleAnalytics)
}

var (
	googleAccessTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._\-/+=]+$`)
	googleCustomerPattern    = regexp.MustCompile(`^[0-9]{10}$`)
	googlePropertyPattern    = regexp.MustCompile(`^([0-9]{4,20})?$`)
)

// Variables so tests can point them at a mock.
var (
	newUserGoogleAdsClient = evumarketing.NewClientWithAccessToken
	newUserAnalyticsClient = evuanalytics.NewClientWithAccessToken
)

func validGoogleToken(token string) bool {
	return len(token) >= 10 && len(token) <= 4096 && googleAccessTokenPattern.MatchString(token)
}

// parseJobCredentials reads the "credentials" field of a job. Its errors never
// repeat the submitted values.
func parseJobCredentials(value []byte) (*jobCredentials, error) {
	var credentials jobCredentials
	if err := json.Unmarshal(value, &credentials); err != nil || (credentials.GoogleAds == nil) == (credentials.GoogleAnalytics == nil) {
		return nil, errors.New("credentials must be a JSON object with either googleAds or googleAnalytics")
	}
	if ads := credentials.GoogleAds; ads != nil {
		ads.CustomerID = strings.ReplaceAll(ads.CustomerID, "-", "")
		if !validGoogleToken(ads.AccessToken) || !googleCustomerPattern.MatchString(ads.CustomerID) {
			return nil, errors.New("credentials.googleAds needs an access token and a ten-digit customer ID")
		}
	}
	if analytics := credentials.GoogleAnalytics; analytics != nil {
		if !validGoogleToken(analytics.AccessToken) || !googlePropertyPattern.MatchString(analytics.PropertyID) {
			return nil, errors.New("credentials.googleAnalytics needs an access token and a numeric property ID")
		}
	}
	return &credentials, nil
}
