package main

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"evuedit/internal/evumarketing"
)

// A trusted backend may send one end user's ad account with a job. The values
// live only in memory for that job: they are never written to disk or logged.

type googleAdsCredentials struct {
	AccessToken string `json:"accessToken"`
	CustomerID  string `json:"customerId"`
}

type googleAdsCredentialsKey struct{}

var (
	googleAccessTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._\-/+=]+$`)
	googleCustomerPattern    = regexp.MustCompile(`^[0-9]{10}$`)
)

// newUserGoogleAdsClient is a variable so tests can point it at a mock.
var newUserGoogleAdsClient = evumarketing.NewClientWithAccessToken

// parseJobCredentials reads the "credentials" field of a job. Its errors never
// repeat the submitted values.
func parseJobCredentials(value []byte) (*googleAdsCredentials, error) {
	var payload struct {
		GoogleAds *googleAdsCredentials `json:"googleAds"`
	}
	if err := json.Unmarshal(value, &payload); err != nil || payload.GoogleAds == nil {
		return nil, errors.New("credentials must be a JSON object with googleAds.accessToken and googleAds.customerId")
	}
	credentials := payload.GoogleAds
	credentials.CustomerID = strings.ReplaceAll(credentials.CustomerID, "-", "")
	if len(credentials.AccessToken) < 10 || len(credentials.AccessToken) > 4096 || !googleAccessTokenPattern.MatchString(credentials.AccessToken) || !googleCustomerPattern.MatchString(credentials.CustomerID) {
		return nil, errors.New("credentials.googleAds needs an access token and a ten-digit customer ID")
	}
	return credentials, nil
}
