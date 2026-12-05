package dolt

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/steveyegge/beads/internal/doltserver"
)

// Strict-socket mode (bd-rcq9) in the store's open: a configured socket that
// is down fails the open naming it, and the server's TCP port, where another
// account's process may be listening, receives no connection at all.

// strictSquatter listens on a loopback port as another local account's
// process would on the server's port while the server is down, and counts
// the connections it accepts.
func strictSquatter(t *testing.T) (host string, port int, accepted *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted = new(atomic.Int32)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = conn.Close()
		}
	}()
	h, p, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err = strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return h, port, accepted
}

func strictSocketOn(t *testing.T) {
	t.Helper()
	t.Setenv("BEADS_TEST_MODE", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("BEADS_DOLT_SERVER_SOCKET", "")
	t.Setenv(doltserver.StrictSocketEnv, "1")
}

func TestNewServerMode_StrictSocketDownTCPUpFailsNamingTheSocket(t *testing.T) {
	strictSocketOn(t)
	host, port, accepted := strictSquatter(t)
	socket := filepath.Join(t.TempDir(), "dolt.sock") // nothing listens here
	cfg := &Config{
		Database:     "test_strict_socket_down",
		ServerHost:   host,
		ServerPort:   port,
		ServerSocket: socket,
		AutoStart:    false,
	}

	_, err := newServerMode(context.Background(), cfg)
	if err == nil {
		t.Fatal("open succeeded with the socket down under strict mode")
	}
	if !strings.Contains(err.Error(), socket) {
		t.Errorf("error does not name the socket %s: %v", socket, err)
	}
	if cfg.ServerSocket != socket {
		t.Errorf("transport switched to TCP (socket = %q)", cfg.ServerSocket)
	}
	time.Sleep(50 * time.Millisecond)
	if n := accepted.Load(); n != 0 {
		t.Errorf("the TCP port received %d connection(s) under strict mode, want 0", n)
	}
}

// The circuit breaker's half-open probe dials host:port over TCP, so strict
// mode runs without one.
func TestInitializeServerCircuitBreaker_NoneUnderStrictSocket(t *testing.T) {
	t.Setenv("BEADS_TEST_MODE", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg := &Config{ServerHost: "127.0.0.1", ServerPort: 3308, Database: "test_strict_breaker"}
	t.Setenv(doltserver.StrictSocketEnv, "0")
	if initializeServerCircuitBreaker(cfg) == nil {
		t.Fatal("mode off: no circuit breaker, want one as before")
	}
	t.Setenv(doltserver.StrictSocketEnv, "1")
	if cb := initializeServerCircuitBreaker(cfg); cb != nil {
		t.Errorf("strict mode: circuit breaker for %s:%d, want none (its probe dials TCP)", cb.host, cb.port)
	}
}

func TestNewServerMode_StrictSocketWithNoSocketRefusesBeforeDialing(t *testing.T) {
	strictSocketOn(t)
	host, port, accepted := strictSquatter(t)
	cfg := &Config{
		Database:   "test_strict_socket_none",
		ServerHost: host,
		ServerPort: port,
		AutoStart:  false,
	}

	_, err := newServerMode(context.Background(), cfg)
	if !errors.Is(err, doltserver.ErrStrictSocket) {
		t.Fatalf("open with no socket under strict mode: %v, want ErrStrictSocket", err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := accepted.Load(); n != 0 {
		t.Errorf("the TCP port received %d connection(s) under strict mode, want 0", n)
	}
}
