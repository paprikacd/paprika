package insights

import "testing"

func TestDecodePrometheusMetricInfoHistogramBucket(t *testing.T) {
	body := []byte(`{
	  "status": "success",
	  "data": {
	    "http_server_request_duration_seconds": [
	      {"type": "histogram", "help": "Duration of HTTP requests.", "unit": "seconds"}
	    ]
	  }
	}`)
	metric := "http_server_request_duration_seconds_bucket"
	family := prometheusMetricFamily(metric)
	if family != "http_server_request_duration_seconds" {
		t.Fatalf("family = %q, want http_server_request_duration_seconds", family)
	}
	info, err := decodePrometheusMetricInfo(body, metric, family)
	if err != nil {
		t.Fatalf("decodePrometheusMetricInfo failed: %v", err)
	}
	if info.Type != "histogram" || info.Unit != "seconds" || info.Help != "Duration of HTTP requests." {
		t.Fatalf("unexpected metric info: %+v", info)
	}
}
