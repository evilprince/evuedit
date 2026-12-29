package evuanalytics

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func mock(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return NewClientWithHTTPClient(server.Client(), server.URL+"/data", server.URL+"/admin")
}

func TestRunReportRequestAndRows(t *testing.T) {
	var path, body string
	client := mock(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(data)
		_, _ = w.Write([]byte(`{"dimensionHeaders":[{"name":"pagePath"}],"metricHeaders":[{"name":"screenPageViews"}],"rows":[{"dimensionValues":[{"value":"/"}],"metricValues":[{"value":"42"}]}],"rowCount":1}`))
	})
	report, err := client.RunReport(context.Background(), Request{PropertyID: "123456", Dimensions: "pagePath", Metrics: "screenPageViews", StartDate: "today", OrderBy: "-screenPageViews"})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/data/properties/123456:runReport" {
		t.Fatalf("path = %s", path)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(body), &sent); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"startDate":"today"`, `"endDate":"today"`, `"desc":true`, `"limit":"100"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %s lacks %s", body, want)
		}
	}
	if len(report.Rows) != 1 || report.Rows[0]["pagePath"] != "/" || report.Rows[0]["screenPageViews"] != "42" {
		t.Fatalf("report = %+v", report)
	}
}

func TestListPropertiesAndErrors(t *testing.T) {
	client := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/accountSummaries" {
			_, _ = w.Write([]byte(`{"accountSummaries":[{"displayName":"Acme","propertySummaries":[{"property":"properties/123456","displayName":"Site"}]}]}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"denied","status":"PERMISSION_DENIED"}}`))
	})
	properties, err := client.ListProperties(context.Background())
	if err != nil || len(properties) != 1 || properties[0].ID != "123456" || properties[0].Account != "Acme" {
		t.Fatalf("properties = %+v err = %v", properties, err)
	}
	if _, err := client.ListFields(context.Background(), "123456"); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("err = %v", err)
	}
}

func TestBadInputSendsNothing(t *testing.T) {
	client := mock(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected request " + r.URL.Path) })
	for _, request := range []Request{
		{},
		{PropertyID: "1/../x"},
		{PropertyID: "123456", Metrics: "bad name"},
		{PropertyID: "123456", StartDate: "last week"},
		{PropertyID: "123456", OrderBy: "country"},
		{PropertyID: "123456", Limit: 20000},
	} {
		if _, err := client.RunReport(context.Background(), request); err == nil {
			t.Fatalf("accepted %+v", request)
		}
	}
}
