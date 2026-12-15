package observe

import (
	"testing"
	"time"
)

func TestDefaultSignalTimeout(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "")
	for _, signal := range []string{"METRICS", "TRACES"} {
		t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_TIMEOUT", "")
		timeout, err := signalTimeout(signal)
		if err != nil || timeout != 2*time.Second {
			t.Errorf("%s timeout = %v, %v", signal, timeout, err)
		}
	}
}
