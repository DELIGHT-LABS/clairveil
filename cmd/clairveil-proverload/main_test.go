package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	privacyproverservice "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/proverservice"
	privacyprovertransport "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provertransport"
)

func TestParsePositiveInts(t *testing.T) {
	got, err := parsePositiveInts("1, 2,4")
	if err != nil {
		t.Fatalf("parse positive ints: %v", err)
	}
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 4 {
		t.Fatalf("unexpected parsed ints: %+v", got)
	}
	if _, err := parsePositiveInts("1,0"); err == nil {
		t.Fatalf("expected non-positive concurrency error")
	}
}

func TestParseBaseURLsPrefersCommaSeparatedPool(t *testing.T) {
	got, err := parseBaseURLs("http://ignored:9090", "http://a:9090, http://b:9090, http://a:9090")
	if err != nil {
		t.Fatalf("parse base urls: %v", err)
	}
	if len(got) != 2 || got[0] != "http://a:9090" || got[1] != "http://b:9090" {
		t.Fatalf("unexpected base urls: %+v", got)
	}
}

func TestParseBaseURLsRequiresAtLeastOneURL(t *testing.T) {
	if _, err := parseBaseURLs("", " , "); err == nil {
		t.Fatalf("expected missing base url error")
	}
}

func TestLoadRequestsFromFixtureBundle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bundle.json")
	err := os.WriteFile(path, []byte(`{
  "transfer": {"request": {"version":"v1","payload":{"kind":"transfer"}}},
  "withdraw": {"request": {"version":"v1","payload":{"kind":"withdraw"}}}
}`), 0o644)
	if err != nil {
		t.Fatalf("write fixture bundle: %v", err)
	}

	requests, err := loadRequests("mixed_80_20", path, "", "")
	if err != nil {
		t.Fatalf("load requests: %v", err)
	}
	if len(requests) != 5 {
		t.Fatalf("expected mixed profile request schedule, got %d", len(requests))
	}
	if requests[0].Route != "transfer" || requests[4].Route != "withdraw" {
		t.Fatalf("unexpected request routes: %+v", requests)
	}
}

func TestLoadRequestsGeneratesTransportValidDefaults(t *testing.T) {
	requests, err := loadRequests("mixed_80_20", "", "", "")
	if err != nil {
		t.Fatalf("load requests: %v", err)
	}
	if len(requests) != 5 {
		t.Fatalf("expected mixed profile request schedule, got %d", len(requests))
	}

	transferRequest, err := privacyprovertransport.DecodeTransferProofRequestJSON(requests[0].Body)
	if err != nil {
		t.Fatalf("decode generated transfer request: %v", err)
	}
	if err := privacyprovertransport.ValidateTransferProofRequest(*transferRequest); err != nil {
		t.Fatalf("validate generated transfer request: %v", err)
	}
	withdrawRequest, err := privacyprovertransport.DecodeWithdrawProofRequestJSON(requests[4].Body)
	if err != nil {
		t.Fatalf("decode generated withdraw request: %v", err)
	}
	if err := privacyprovertransport.ValidateWithdrawProofRequest(*withdrawRequest, time.Now()); err != nil {
		t.Fatalf("validate generated withdraw request: %v", err)
	}
}

func TestAuditFieldOnlyRequiresCompleteV2Request(t *testing.T) {
	if _, err := loadRequests("audit_field_only", "", "", ""); err == nil || !strings.Contains(err.Error(), "complete V2 witness") {
		t.Fatalf("expected missing V2 audit request error, got %v", err)
	}
	path := filepath.Join(t.TempDir(), "audit-request.json")
	if err := os.WriteFile(path, []byte(`{"version":"v1"}`), 0o600); err != nil {
		t.Fatalf("write malformed audit request: %v", err)
	}
	if _, err := loadRequests("audit_field_only", "", "", "", path); err == nil || !strings.Contains(err.Error(), "V2 audit request") {
		t.Fatalf("expected strict V2 audit request decode error, got %v", err)
	}
}

func TestAuditFieldRequestDoesNotExposeErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"witness must not be logged"}`))
	}))
	defer server.Close()

	result := doRequest(context.Background(), server.Client(), server.URL, "", requestPayload{
		Route: "audit_field", Path: privacyprovertransport.AuditFieldProofPath, Body: []byte(`{}`),
	})
	if result.Err == nil || result.ResponseBody != "" {
		t.Fatalf("audit request error body must be redacted: %+v", result)
	}
}

func TestPreflightRequestsFailsBeforeMeasuredLoad(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"constraint #32267 is not satisfied"}`))
	}))
	defer server.Close()

	err := preflightRequests(
		context.Background(),
		server.Client(),
		server.URL,
		"",
		[]requestPayload{{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{}`)}},
	)
	if err == nil {
		t.Fatal("expected preflight failure")
	}
	if !strings.Contains(err.Error(), "status=400") || !strings.Contains(err.Error(), "constraint #32267") {
		t.Fatalf("expected status and prover response in preflight error, got %v", err)
	}
}

func TestPreflightEndpointPoolAllowsUnhealthyEndpoints(t *testing.T) {
	healthyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer healthyServer.Close()
	unhealthyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"warming"}`))
	}))
	defer unhealthyServer.Close()

	healthy, failures, err := preflightEndpointPool(
		context.Background(),
		healthyServer.Client(),
		[]string{healthyServer.URL, unhealthyServer.URL},
		"",
		[]requestPayload{{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{}`)}},
		true,
	)
	if err != nil {
		t.Fatalf("expected degraded preflight to continue with healthy endpoints: %v", err)
	}
	if len(healthy) != 1 || healthy[0] != healthyServer.URL {
		t.Fatalf("unexpected healthy endpoints: %+v", healthy)
	}
	if len(failures) != 1 || failures[0].Endpoint != unhealthyServer.URL {
		t.Fatalf("unexpected preflight failures: %+v", failures)
	}
}

func TestPreflightEndpointPoolFailsWhenAllEndpointsUnhealthy(t *testing.T) {
	unhealthyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unhealthyServer.Close()

	_, failures, err := preflightEndpointPool(
		context.Background(),
		unhealthyServer.Client(),
		[]string{unhealthyServer.URL},
		"",
		[]requestPayload{{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{}`)}},
		true,
	)
	if err == nil {
		t.Fatal("expected all-unhealthy preflight failure")
	}
	if len(failures) != 1 {
		t.Fatalf("expected one failed endpoint, got %+v", failures)
	}
}

func TestSummarizeLoadBucket(t *testing.T) {
	started := time.Unix(1_700_000_000, 0)
	summary := summarizeLoadBucket(
		"transfer_only",
		[]requestPayload{{Route: "transfer", Body: []byte("request")}},
		2,
		1,
		2,
		5*time.Second,
		10*time.Second,
		[]loadResult{
			{Endpoint: "http://a:9090", LatencyMS: 100, RequestBytes: 10, ResponseBytes: 20},
			{Endpoint: "http://b:9090", LatencyMS: 200, RequestBytes: 10, ResponseBytes: 30},
			{Endpoint: "http://a:9090", Err: errBoom{}},
		},
		[]telemetrySample{
			{
				CapturedAt: started,
				Metrics: privacyproverservice.MetricsResponse{
					Goroutines:        8,
					HeapAllocBytes:    1024,
					HeapSysBytes:      4096,
					SysBytes:          8192,
					RSSBytes:          16_384,
					MaxRSSBytes:       16_384,
					ProcessCPUSeconds: 10,
				},
			},
			{
				CapturedAt: started.Add(10 * time.Second),
				Metrics: privacyproverservice.MetricsResponse{
					Goroutines:        10,
					HeapAllocBytes:    2048,
					HeapSysBytes:      4096,
					SysBytes:          8192,
					RSSBytes:          20_480,
					MaxRSSBytes:       20_480,
					ProcessCPUSeconds: 12,
				},
			},
		},
	)

	if summary.Name != "ProverLoadTransferOnlyC2" {
		t.Fatalf("unexpected summary name %q", summary.Name)
	}
	if summary.Samples != 3 || summary.ClaimType != "prover_rps" || summary.Concurrency != 2 {
		t.Fatalf("unexpected summary metadata: %+v", summary)
	}
	if summary.EndpointCount != 2 {
		t.Fatalf("unexpected endpoint count: %+v", summary)
	}
	requireFloatNear(t, "requests/sec", summary.Metrics["requests/sec"].Mean, 0.2)
	requireFloatNear(t, "latency p50", summary.Metrics["latency_ms"].P50, 150)
	requireFloatNear(t, "error rate", summary.Metrics["error_rate"].Mean, 1.0/3.0)
	requireFloatNear(t, "cpu percent", summary.Metrics["cpu_percent"].Mean, 20)
	requireFloatNear(t, "max rss", summary.Metrics["max_rss_bytes"].Mean, 20_480)
	requireFloatNear(t, "endpoint count metric", summary.Metrics["endpoint_count"].Mean, 2)
	requireFloatNear(t, "configured endpoint count metric", summary.Metrics["configured_endpoint_count"].Mean, 3)
	requireFloatNear(t, "unhealthy endpoint count metric", summary.Metrics["unhealthy_endpoint_count"].Mean, 1)
	requireFloatNear(t, "requests per endpoint max", summary.Metrics["requests_per_endpoint"].Max, 2)
	requireFloatNear(t, "telemetry error rate", summary.Metrics["telemetry_error_rate"].Mean, 0)
}

func TestTelemetryCPUPercentGroupsByEndpoint(t *testing.T) {
	started := time.Unix(1_700_000_000, 0)
	got, ok := telemetryCPUPercent([]telemetrySample{
		{
			Endpoint:   "http://a:9090",
			CapturedAt: started,
			Metrics:    privacyproverservice.MetricsResponse{ProcessCPUSeconds: 10},
		},
		{
			Endpoint:   "http://b:9090",
			CapturedAt: started.Add(time.Second),
			Metrics:    privacyproverservice.MetricsResponse{ProcessCPUSeconds: 100},
		},
		{
			Endpoint:   "http://a:9090",
			CapturedAt: started.Add(10 * time.Second),
			Metrics:    privacyproverservice.MetricsResponse{ProcessCPUSeconds: 11},
		},
		{
			Endpoint:   "http://b:9090",
			CapturedAt: started.Add(11 * time.Second),
			Metrics:    privacyproverservice.MetricsResponse{ProcessCPUSeconds: 102},
		},
	})
	if !ok {
		t.Fatal("expected endpoint CPU percent")
	}
	requireFloatNear(t, "mean endpoint CPU percent", got, 15)
}

func TestRunLoadBucketDrainsMoreResultsThanChannelBuffer(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	done := make(chan []loadResult, 1)
	go func() {
		results, _, _ := runLoadBucket(
			context.Background(),
			server.Client(),
			[]string{server.URL},
			"",
			[]requestPayload{{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{}`)}},
			1,
			50*time.Millisecond,
			false,
			0,
		)
		done <- results
	}()

	select {
	case results := <-done:
		if len(results) <= 4 {
			t.Fatalf("expected more results than the old channel buffer, got %d after %d requests", len(results), requests.Load())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runLoadBucket blocked while publishing benchmark results")
	}
}

func TestRunLoadBucketDistributesRequestsAcrossEndpoints(t *testing.T) {
	var first atomic.Int64
	var second atomic.Int64
	firstServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer firstServer.Close()
	secondServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer secondServer.Close()

	results, _, _ := runLoadBucket(
		context.Background(),
		firstServer.Client(),
		[]string{firstServer.URL, secondServer.URL},
		"",
		[]requestPayload{{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{}`)}},
		2,
		50*time.Millisecond,
		false,
		0,
	)

	if len(results) == 0 {
		t.Fatal("expected load results")
	}
	if first.Load() == 0 || second.Load() == 0 {
		t.Fatalf("expected both endpoints to receive requests, got first=%d second=%d", first.Load(), second.Load())
	}
}

func TestRequestForLoadIndexDistributesMixedProfileAcrossEndpoints(t *testing.T) {
	requests, err := scheduleRequests("mixed_80_20", map[string]requestPayload{
		"transfer": {Route: "transfer", Body: []byte(`{}`)},
		"withdraw": {Route: "withdraw", Body: []byte(`{}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	endpointCount := 5
	counts := make([]map[string]int, endpointCount)
	for endpoint := range counts {
		counts[endpoint] = make(map[string]int)
	}
	for index := uint64(0); index < uint64(endpointCount*len(requests)); index++ {
		endpoint := int(index) % endpointCount
		payload := requestForLoadIndex(index, endpointCount, requests)
		counts[endpoint][payload.Route]++
	}
	for endpoint, routes := range counts {
		if routes["transfer"] != 4 || routes["withdraw"] != 1 {
			t.Fatalf("endpoint %d got skewed route mix: %+v", endpoint, routes)
		}
	}
}

type slowSuccessTransport struct{}

func (slowSuccessTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(30 * time.Millisecond):
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	}
}

func TestRunLoadBucketLetsInFlightRequestFinishAtDurationDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &http.Client{Transport: slowSuccessTransport{}, Timeout: time.Second}
		results, _, _ := runLoadBucket(
			context.Background(),
			client,
			[]string{"http://prover.test"},
			"",
			[]requestPayload{{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{}`)}},
			1,
			5*time.Millisecond,
			false,
			0,
		)
		if len(results) != 1 || results[0].Err != nil {
			t.Fatalf("expected one successful in-flight request after the bucket deadline, got %+v", results)
		}
	})
}

func TestDoRequestClassifiesClientTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := server.Client()
	client.Timeout = 10 * time.Millisecond
	result := doRequest(
		context.Background(),
		client,
		server.URL,
		"",
		requestPayload{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{}`)},
	)
	if result.Err == nil {
		t.Fatal("expected timeout error")
	}
	if !result.Timeout {
		t.Fatalf("expected client timeout to be classified for timeout_rate, got %+v", result)
	}
}

type bodyReadTimeoutTransport struct{}

const partialTimeoutResponse = `{"partial":`

func (bodyReadTimeoutTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := io.MultiReader(strings.NewReader(partialTimeoutResponse), timeoutBodyReader{ctx: req.Context()})
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
}

type timeoutBodyReader struct {
	ctx context.Context
}

func (r timeoutBodyReader) Read(_ []byte) (int, error) {
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func TestDoRequestClassifiesBodyReadTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &http.Client{Transport: bodyReadTimeoutTransport{}, Timeout: 10 * time.Millisecond}
		result := doRequest(
			context.Background(),
			client,
			"http://prover.test",
			"",
			requestPayload{Route: "transfer", Path: "/prove/transfer", Body: []byte(`{"request":true}`)},
		)
		if !errors.Is(result.Err, context.DeadlineExceeded) {
			t.Fatalf("expected body read deadline error, got %v", result.Err)
		}
		if !result.Timeout {
			t.Fatalf("expected body read timeout to be classified for timeout_rate, got %+v", result)
		}
		if result.StatusCode != http.StatusOK {
			t.Fatalf("expected response status to be preserved, got %+v", result)
		}
		if result.RequestBytes == 0 || result.LatencyMS <= 0 {
			t.Fatalf("expected request metadata to be preserved, got %+v", result)
		}
		if result.ResponseBytes != len(partialTimeoutResponse) {
			t.Fatalf("expected the partial response to be read before the timeout, got %+v", result)
		}
	})
}

type errBoom struct{}

func (errBoom) Error() string { return "boom" }

func requireFloatNear(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("unexpected %s: got %.12g want %.12g", name, got, want)
	}
}
