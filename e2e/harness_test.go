//go:build e2e

// Package e2e runs the compiled exporter against a fake EVCC WebSocket server.
package e2e

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

var binaryPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "evcc-e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binaryPath = filepath.Join(dir, "evcc-prometheus")
	build := exec.Command("go", "build", "-race", "-o", binaryPath, "../cmd")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build failed:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// fakeEVCC is a controllable WebSocket server standing in for EVCC.
type fakeEVCC struct {
	t        *testing.T
	addr     string
	mu       sync.Mutex
	srv      *http.Server
	ln       net.Listener
	conns    []*websocket.Conn
	onConn   func(*websocket.Conn)
	accepted int
}

func newFakeEVCC(t *testing.T) *fakeEVCC {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeEVCC{t: t, addr: ln.Addr().String()}
	f.serve(ln)
	t.Cleanup(f.Stop)
	return f
}

func (f *fakeEVCC) serve(ln net.Listener) {
	up := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			f.mu.Unlock()
			return
		}
		f.conns = append(f.conns, c)
		f.accepted++
		hook := f.onConn
		f.mu.Unlock()
		if hook != nil {
			hook(c)
		}
		// Drain so close frames/pings are processed.
		go func() {
			for {
				if _, _, err := c.ReadMessage(); err != nil {
					return
				}
			}
		}()
	})
	f.ln = ln
	f.srv = &http.Server{Handler: mux}
	go f.srv.Serve(ln)
}

func (f *fakeEVCC) URL() string { return "ws://" + f.addr + "/ws" }

func (f *fakeEVCC) Accepted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepted
}

// Send writes a text frame to every connected client.
func (f *fakeEVCC) Send(msg string) { f.write(websocket.TextMessage, []byte(msg)) }

func (f *fakeEVCC) write(typ int, data []byte) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		if err := c.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			f.t.Fatalf("set WebSocket write deadline: %v", err)
		}
		if err := c.WriteMessage(typ, data); err != nil {
			f.t.Fatalf("write WebSocket message: %v", err)
		}
	}
}

func (f *fakeEVCC) SendBinary(data []byte) { f.write(websocket.BinaryMessage, data) }

// Close sends a clean close frame to all clients.
func (f *fakeEVCC) CloseGracefully() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		_ = c.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseGoingAway, "bye"), time.Now().Add(time.Second))
		c.Close()
	}
	f.conns = nil
}

// DropConnections kills TCP connections without a close handshake.
func (f *fakeEVCC) DropConnections() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		c.UnderlyingConn().Close()
	}
	f.conns = nil
}

// Stop shuts the server down completely (EVCC crash).
func (f *fakeEVCC) Stop() {
	f.DropConnections()
	if f.ln != nil {
		f.ln.Close()
		f.ln = nil
	}
	if f.srv != nil {
		f.srv.Close()
		f.srv = nil
	}
}

// Restart starts the server again on the same address.
func (f *fakeEVCC) Restart() {
	var ln net.Listener
	var err error
	for i := 0; i < 50; i++ {
		if ln, err = net.Listen("tcp", f.addr); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	f.serve(ln)
}

// exporter is a running exporter process.
type exporter struct {
	t      *testing.T
	cmd    *exec.Cmd
	base   string
	out    *syncBuffer
	done   chan error
	waited chan struct{}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// startExporter launches the binary; env entries are KEY=VALUE.
func startExporter(t *testing.T, wsURL string, env ...string) *exporter {
	t.Helper()
	addr := freeAddr(t)
	e := &exporter{t: t, base: "http://" + addr, out: &syncBuffer{}, done: make(chan error, 1), waited: make(chan struct{})}
	e.cmd = exec.Command(binaryPath)
	e.cmd.Env = append(os.Environ(), "EVCC_WS_URL="+wsURL, "PROMETHEUS_ADDR="+addr, "LOG_LEVEL=debug")
	e.cmd.Env = append(e.cmd.Env, env...)
	e.cmd.Stdout, e.cmd.Stderr = e.out, e.out
	if err := e.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		e.done <- e.cmd.Wait()
		close(e.waited)
	}()
	t.Cleanup(func() {
		select {
		case <-e.waited:
		default:
			_ = e.cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-e.waited:
			case <-time.After(5 * time.Second):
				_ = e.cmd.Process.Kill()
				select {
				case <-e.waited:
				case <-time.After(5 * time.Second):
					t.Error("exporter did not exit after being killed")
				}
			}
		}
		if strings.Contains(e.out.String(), "WARNING: DATA RACE") {
			t.Error("exporter reported a data race")
		}
		if t.Failed() {
			t.Logf("exporter output:\n%s", e.out.String())
		}
	})
	return e
}

// waitHTTP waits until the HTTP server answers.
func (e *exporter) waitHTTP() {
	e.t.Helper()
	eventually(e.t, 10*time.Second, "http server up", func() bool {
		_, _, err := e.get("/health")
		return err == nil
	})
}

func (e *exporter) get(path string) (int, string, error) {
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(e.base + path)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

func (e *exporter) metrics() string {
	e.t.Helper()
	code, body, err := e.get("/metrics")
	if err != nil || code != http.StatusOK {
		e.t.Fatalf("metrics scrape failed: status %d: %v", code, err)
	}
	return body
}

// waitMetric waits until the exposition contains the given line prefix/substring.
func (e *exporter) waitMetric(substr string) {
	e.t.Helper()
	eventually(e.t, 10*time.Second, "metric "+substr, func() bool {
		code, body, err := e.get("/metrics")
		return err == nil && code == http.StatusOK && strings.Contains(body, substr)
	})
}

func (e *exporter) waitSample(sample string) {
	e.t.Helper()
	eventually(e.t, 10*time.Second, "sample "+sample, func() bool {
		code, body, err := e.get("/metrics")
		if err != nil || code != http.StatusOK {
			return false
		}
		for _, line := range strings.Split(body, "\n") {
			if line == sample {
				return true
			}
		}
		return false
	})
}

func (e *exporter) waitNoMetric(substr string) {
	e.t.Helper()
	eventually(e.t, 10*time.Second, "absence of metric "+substr, func() bool {
		code, body, err := e.get("/metrics")
		return err == nil && code == http.StatusOK && !strings.Contains(body, substr)
	})
}

func (e *exporter) waitReady(code int) {
	e.t.Helper()
	eventually(e.t, 15*time.Second, fmt.Sprintf("/ready == %d", code), func() bool {
		c, _, err := e.get("/ready")
		return err == nil && c == code
	})
}

func (e *exporter) assertAlive() {
	e.t.Helper()
	select {
	case err := <-e.done:
		e.t.Fatalf("exporter exited unexpectedly: %v", err)
	default:
	}
	if c, _, err := e.get("/health"); err != nil || c != 200 {
		e.t.Fatalf("health check failed: %d %v", c, err)
	}
}

func (e *exporter) signal(s syscall.Signal) { _ = e.cmd.Process.Signal(s) }

func eventually(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// newConnectedExporter starts a fake EVCC and an exporter that is already connected.
func newConnectedExporter(t *testing.T, env ...string) (*fakeEVCC, *exporter) {
	t.Helper()
	f := newFakeEVCC(t)
	e := startExporter(t, f.URL(), env...)
	e.waitHTTP()
	e.waitReady(http.StatusOK)
	return f, e
}
