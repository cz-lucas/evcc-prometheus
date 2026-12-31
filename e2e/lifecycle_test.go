//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Suite: process lifecycle, configuration and HTTP endpoints.
func TestLifecycleSuite(t *testing.T) {
	t.Run("endpoints", func(t *testing.T) {
		_, e := newConnectedExporter(t)
		if c, b, _ := e.get("/health"); c != 200 || b != "OK" {
			t.Fatalf("health: %d %q", c, b)
		}
		if c, b, _ := e.get("/ready"); c != 200 || b != "Ready" {
			t.Fatalf("ready: %d %q", c, b)
		}
		c, b, _ := e.get("/")
		if c != 200 || !strings.Contains(b, "/metrics") {
			t.Fatalf("root: %d %q", c, b)
		}
		c, b, _ = e.get("/metrics")
		if c != 200 || !strings.Contains(b, "evcc_connected{url=") {
			t.Fatalf("metrics: %d %q", c, b)
		}
	})

	t.Run("evcc_connected gauge follows connection", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		e.waitMetric("} 1\n")
		if !strings.Contains(e.metrics(), `evcc_connected{url="`+f.URL()+`"} 1`) {
			t.Fatal("expected evcc_connected 1")
		}
	})

	t.Run("go metrics enabled by default and disabled by flag", func(t *testing.T) {
		_, e := newConnectedExporter(t)
		if !strings.Contains(e.metrics(), "go_goroutines") {
			t.Fatal("expected go metrics")
		}
		_, e2 := newConnectedExporter(t, "GO_METRICS_ENABLED=false")
		if strings.Contains(e2.metrics(), "go_goroutines") {
			t.Fatal("go metrics should be disabled")
		}
	})

	t.Run("invalid GO_METRICS_ENABLED falls back to true", func(t *testing.T) {
		_, e := newConnectedExporter(t, "GO_METRICS_ENABLED=banana")
		if !strings.Contains(e.metrics(), "go_goroutines") {
			t.Fatal("expected go metrics")
		}
	})

	t.Run("unknown route still serves root page", func(t *testing.T) {
		_, e := newConnectedExporter(t)
		if c, _, _ := e.get("/nope"); c != 200 {
			t.Fatalf("got %d", c)
		}
	})

	t.Run("graceful shutdown on SIGTERM and SIGINT", func(t *testing.T) {
		for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
			_, e := newConnectedExporter(t)
			e.signal(sig)
			select {
			case err := <-e.done:
				if err != nil {
					t.Fatalf("%v: non-zero exit: %v", sig, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%v: did not exit", sig)
			}
		}
	})

	t.Run("log level debug logs payloads", func(t *testing.T) {
		f, e := newConnectedExporter(t, "LOG_LEVEL=debug")
		f.Send(`{"homePower":1}`)
		eventually(t, 5*time.Second, "debug log", func() bool {
			return strings.Contains(e.out.String(), "Received message from EVCC")
		})
	})

	t.Run("log level error hides info logs", func(t *testing.T) {
		_, e := newConnectedExporter(t, "LOG_LEVEL=error")
		if strings.Contains(e.out.String(), "Starting evcc prometheus exporter") {
			t.Fatal("info log leaked")
		}
	})
}

// Suite: invalid startup configuration.
func TestConfigurationSuite(t *testing.T) {
	invalid := []string{
		"http://127.0.0.1:1/ws",
		"ws://127.0.0.1:1/other",
		"ws://127.0.0.1:1/ws with space",
		"ws:///ws",
		"not a url",
	}
	for _, u := range invalid {
		t.Run("rejects "+u, func(t *testing.T) {
			e := startExporter(t, u)
			select {
			case err := <-e.done:
				if err != nil {
					t.Fatalf("expected clean exit, got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("exporter should exit on invalid URL")
			}
			if !strings.Contains(e.out.String(), "Invalid WebSocket URL") {
				t.Fatalf("missing error log: %s", e.out.String())
			}
		})
	}

	t.Run("port already in use stops the exporter", func(t *testing.T) {
		f := newFakeEVCC(t)
		busy := newFakeEVCC(t) // occupies a port
		e := startExporter(t, f.URL(), "PROMETHEUS_ADDR="+busy.addr)
		select {
		case <-e.done:
		case <-time.After(10 * time.Second):
			t.Fatal("exporter should exit when port is busy")
		}
		if !strings.Contains(e.out.String(), "Prometheus server stopped") {
			t.Fatalf("missing log: %s", e.out.String())
		}
	})

	t.Run("not ready before EVCC is reachable", func(t *testing.T) {
		f := newFakeEVCC(t)
		url := f.URL()
		f.Stop()
		e := startExporter(t, url)
		e.waitHTTP()
		if c, _, _ := e.get("/ready"); c != http.StatusServiceUnavailable {
			t.Fatalf("ready = %d", c)
		}
		if c, _, _ := e.get("/health"); c != 200 {
			t.Fatalf("health = %d", c)
		}
	})
}
