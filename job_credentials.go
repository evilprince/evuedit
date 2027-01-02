package main

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"evuedit/internal/evuanalytics"
	"evuedit/internal/evumarketing"
	"evuedit/internal/evumeta"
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

type metaAdsCredentials struct {
	AccessToken string `json:"accessToken"`
	AccountID   string `json:"accountId"` // act_<digits>; empty only when listing accounts
}

type metaAdsCredentialsKey struct{}

// jobCredentials holds the one account a job may carry.
type jobCredentials struct {
	GoogleAds       *googleAdsCredentials       `json:"googleAds"`
	GoogleAnalytics *googleAnalyticsCredentials `json:"googleAnalytics"`
	MetaAds         *metaAdsCredentials         `json:"metaAds"`
}

// module is the only module allowed to receive these credentials.
func (c *jobCredentials) module() string {
	if c.GoogleAds != nil {
		return "evumarketing"
	}
	if c.MetaAds != nil {
		return "evumeta"
	}
	return "evuanalytics"
}

func (c *jobCredentials) attach(ctx context.Context) context.Context {
	if c.GoogleAds != nil {
		return context.WithValue(ctx, googleAdsCredentialsKey{}, c.GoogleAds)
	}
	if c.MetaAds != nil {
		return context.WithValue(ctx, metaAdsCredentialsKey{}, c.MetaAds)
	}
	return context.WithValue(ctx, googleAnalyticsCredentialsKey{}, c.GoogleAnalytics)
}

var (
	accessTokenPattern    = regexp.MustCompile(`^[A-Za-z0-9._\-/+=]+$`)
	googleCustomerPattern = regexp.MustCompile(`^[0-9]{10}$`)
	googlePropertyPattern = regexp.MustCompile(`^([0-9]{4,20})?$`)
	metaAccountPattern    = regexp.MustCompile(`^(act_[0-9]{1,30})?$`)
)

// Variables so tests can point them at a mock.
var (
	newUserGoogleAdsClient = evumarketing.NewClientWithAccessToken
	newUserAnalyticsClient = evuanalytics.NewClientWithAccessToken
	newUserMetaClient      = evumeta.NewClientWithAccessToken
)

func validAccessToken(token string) bool {
	return len(token) >= 10 && len(token) <= 4096 && accessTokenPattern.MatchString(token)
}

// count is how many accounts were sent; a job takes exactly one.
func (c *jobCredentials) count() int {
	total := 0
	for _, present := range []bool{c.GoogleAds != nil, c.GoogleAnalytics != nil, c.MetaAds != nil} {
		if present {
			total++
		}
	}
	return total
}

// parseJobCredentials reads the "credentials" field of a job. Its errors never
// repeat the submitted values.
func parseJobCredentials(value []byte) (*jobCredentials, error) {
	var credentials jobCredentials
	if err := json.Unmarshal(value, &credentials); err != nil || credentials.count() != 1 {
		return nil, errors.New("credentials must be a JSON object with one of googleAds, googleAnalytics or metaAds")
	}
	if ads := credentials.GoogleAds; ads != nil {
		ads.CustomerID = strings.ReplaceAll(ads.CustomerID, "-", "")
		if !validAccessToken(ads.AccessToken) || !googleCustomerPattern.MatchString(ads.CustomerID) {
			return nil, errors.New("credentials.googleAds needs an access token and a ten-digit customer ID")
		}
	}
	if analytics := credentials.GoogleAnalytics; analytics != nil {
		if !validAccessToken(analytics.AccessToken) || !googlePropertyPattern.MatchString(analytics.PropertyID) {
			return nil, errors.New("credentials.googleAnalytics needs an access token and a numeric property ID")
		}
	}
	if meta := credentials.MetaAds; meta != nil {
		if !validAccessToken(meta.AccessToken) || !metaAccountPattern.MatchString(meta.AccountID) {
			return nil, errors.New("credentials.metaAds needs an access token and an act_<digits> account ID")
		}
	}
	return &credentials, nil
}
