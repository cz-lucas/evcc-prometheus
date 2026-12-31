//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Suite: connection loss, reconnect and EVCC outages.
func TestResilienceSuite(t *testing.T) {
	t.Run("hard connection drop then reconnect", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":10}`)
		e.waitMetric("evcc_home_power_watts 10")
		f.DropConnections()
		eventually(t, 10*time.Second, "reconnect", func() bool { return f.Accepted() >= 2 })
		e.waitReady(http.StatusOK)
		f.Send(`{"homePower":20}`)
		e.waitMetric("evcc_home_power_watts 20")
	})

	t.Run("graceful close then reconnect", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.CloseGracefully()
		eventually(t, 10*time.Second, "reconnect", func() bool { return f.Accepted() >= 2 })
		e.waitReady(http.StatusOK)
	})

	t.Run("evcc crash keeps exporter alive and recovers on restart", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":10}`)
		e.waitMetric("evcc_home_power_watts 10")
		f.Stop()
		e.waitReady(http.StatusServiceUnavailable)
		e.waitMetric(`evcc_connected{url="` + f.URL() + `"} 0`)
		e.assertAlive()
		if !strings.Contains(e.metrics(), "evcc_home_power_watts 10") {
			t.Fatal("last known value should remain")
		}
		f.Restart()
		e.waitReady(http.StatusOK)
		f.Send(`{"homePower":30}`)
		e.waitMetric("evcc_home_power_watts 30")
	})

	t.Run("repeated flapping", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		for i := 0; i < 3; i++ {
			before := f.Accepted()
			f.DropConnections()
			eventually(t, 15*time.Second, "reconnect", func() bool { return f.Accepted() > before })
		}
		e.waitReady(http.StatusOK)
		e.assertAlive()
	})

	t.Run("evcc unavailable at startup appears later", func(t *testing.T) {
		f := newFakeEVCC(t)
		f.Stop()
		e := startExporter(t, f.URL())
		e.waitHTTP()
		e.waitReady(http.StatusServiceUnavailable)
		f.Restart()
		e.waitReady(http.StatusOK)
		f.Send(`{"homePower":5}`)
		e.waitMetric("evcc_home_power_watts 5")
	})

	t.Run("shutdown while evcc is down", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Stop()
		e.waitReady(http.StatusServiceUnavailable)
		e.signal(syscall.SIGTERM)
		select {
		case err := <-e.done:
			if err != nil {
				t.Fatalf("exit: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("did not exit")
		}
	})

	t.Run("server that is not a websocket", func(t *testing.T) {
		f := newFakeEVCC(t)
		url := f.URL()
		f.Stop()
		plain := &http.Server{Addr: f.addr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("hello"))
		})}
		go plain.ListenAndServe()
		t.Cleanup(func() { plain.Close() })
		time.Sleep(200 * time.Millisecond)
		e := startExporter(t, url)
		e.waitHTTP()
		e.waitReady(http.StatusServiceUnavailable)
		e.assertAlive()
	})
}
