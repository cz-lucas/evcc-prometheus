//go:build e2e

package e2e

import (
	"errors"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"
)

// Suite: connection loss, reconnect and EVCC outages.
func TestResilienceSuite(t *testing.T) {
	t.Run("hard connection drop then reconnect", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":10}`)
		e.waitSample("evcc_home_power_watts 10")
		f.DropConnections()
		eventually(t, 10*time.Second, "reconnect", func() bool { return f.Accepted() >= 2 })
		e.waitReady(http.StatusOK)
		f.Send(`{"homePower":20}`)
		e.waitSample("evcc_home_power_watts 20")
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
		e.waitSample("evcc_home_power_watts 10")
		f.Stop()
		e.waitReady(http.StatusServiceUnavailable)
		e.waitSample(`evcc_connected{url="` + f.URL() + `"} 0`)
		e.assertAlive()
		e.waitSample("evcc_home_power_watts 10")
		f.Restart()
		e.waitReady(http.StatusOK)
		f.Send(`{"homePower":30}`)
		e.waitSample("evcc_home_power_watts 30")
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
		e.waitSample("evcc_home_power_watts 5")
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
		ln, err := net.Listen("tcp", f.addr)
		if err != nil {
			t.Fatal(err)
		}
		requested := make(chan struct{}, 1)
		plain := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case requested <- struct{}{}:
			default:
			}
			w.Write([]byte("hello"))
		})}
		served := make(chan struct{})
		var serveErr error
		go func() {
			serveErr = plain.Serve(ln)
			close(served)
		}()
		t.Cleanup(func() {
			plain.Close()
			<-served
			if !errors.Is(serveErr, http.ErrServerClosed) {
				t.Errorf("HTTP fixture failed: %v", serveErr)
			}
		})
		e := startExporter(t, url)
		e.waitHTTP()
		select {
		case <-requested:
		case <-served:
			t.Fatalf("HTTP fixture stopped: %v", serveErr)
		case <-time.After(10 * time.Second):
			t.Fatal("HTTP fixture received no request")
		}
		e.waitReady(http.StatusServiceUnavailable)
		e.assertAlive()
	})
}
