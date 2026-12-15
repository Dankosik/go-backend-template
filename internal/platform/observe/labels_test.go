package observe

import (
	"testing"

	"go.opentelemetry.io/otel/attribute"
)

func TestHTTPOutcomeLabels(t *testing.T) {
	const key = "http.response.status_code"
	for code, want := range map[int64]bool{99: false, 100: true, 599: true, 600: false} {
		if got := outcomeLabel(attribute.Int64(key, code)); got != want {
			t.Errorf("status %d: admitted=%t, want %t", code, got, want)
		}
	}
	if outcomeLabel(attribute.String(key, "200")) {
		t.Error("string status must not become a metric label")
	}
}
