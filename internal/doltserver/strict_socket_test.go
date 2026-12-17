package doltserver

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/steveyegge/beads/internal/configfile"
	"github.com/steveyegge/beads/internal/storage/doltutil"
)

// Strict-socket mode (bd-rcq9): under it bd never dials the Dolt server over
// TCP. These tests run without a Dolt server: a stub probe stands in for the
// socket and the port, and a bare TCP listener counts the connections a
// squatter on the server's port would receive.

// isolateStrictSocketEnv clears every input SocketStrict and
// SharedServerSocket read, so the developer's own environment and user config
// never decide a case.
func isolateStrictSocketEnv(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows' os.UserHomeDir
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv(StrictSocketEnv, "")
	t.Setenv("BEADS_DOLT_SERVER_SOCKET", "")
	t.Setenv("BEADS_DOLT_SHARED_SERVER", "")
	t.Setenv("BEADS_SHARED_SERVER_DIR", t.TempDir())
}

type strictProbeCall struct{ network, addr string }

func strictStubProbe(reachable map[string]bool) (func(string, string, time.Duration) error, *[]strictProbeCall) {
	var calls []strictProbeCall
	return func(network, addr string, _ time.Duration) error {
		calls = append(calls, strictProbeCall{network, addr})
		if reachable[network+"|"+addr] {
			return nil
		}
		return errors.New("stub: unreachable " + network + " " + addr)
	}, &calls
}

func writeUserConfigYAML(t *testing.T, body string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), ".config", "bd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSocketStrict_Sources(t *testing.T) {
	cases := []struct {
		name     string
		env      string
		userYAML string
		want     bool
	}{
		{name: "unset is off"},
		{name: "env true", env: "true", want: true},
		{name: "env 1", env: "1", want: true},
		{name: "env false", env: "false"},
		{name: "env off", env: "off"},
		{name: "env mistyped fails closed", env: "yes please", want: true},
		{name: "user config true", userYAML: "dolt.socket-strict: true\n", want: true},
		{name: "user config false", userYAML: "dolt.socket-strict: false\n"},
		{name: "user config no", userYAML: "dolt.socket-strict: \"no\"\n"},
		{name: "user config without the key", userYAML: "dolt.auto-start: false\n"},
		{name: "user config with a commented-out dolt section", userYAML: "dolt:\n  # socket-strict: true\n"},
		{name: "user config that does not parse fails closed", userYAML: "dolt.socket-strict: true\n\tbroken: [\n", want: true},
		{name: "env false overrides user config", env: "false", userYAML: "dolt.socket-strict: true\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateStrictSocketEnv(t)
			t.Setenv(StrictSocketEnv, tc.env)
			if tc.userYAML != "" {
				writeUserConfigYAML(t, tc.userYAML)
			}
			if got := SocketStrict(); got != tc.want {
				t.Errorf("SocketStrict() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Mode on, socket live: the socket.
func TestSocketTransportWith_StrictSocketLive(t *testing.T) {
	isolateStrictSocketEnv(t)
	t.Setenv(StrictSocketEnv, "1")
	probe, calls := strictStubProbe(map[string]bool{"unix|/s/dolt.sock": true, "tcp|127.0.0.1:3308": true})
	if got := SocketTransportWith(probe, "/s/dolt.sock", "127.0.0.1", 3308, time.Second); got != "/s/dolt.sock" {
		t.Errorf("transport = %q, want the socket", got)
	}
	for _, c := range *calls {
		if c.network == "tcp" {
			t.Errorf("strict mode probed TCP %s", c.addr)
		}
	}
}

// Mode on, socket down, TCP up: the socket (so the dial fails naming it), and
// TCP is never touched, not even by a probe.
func TestSocketTransportWith_StrictSocketDownTCPUpKeepsSocket(t *testing.T) {
	isolateStrictSocketEnv(t)
	t.Setenv(StrictSocketEnv, "1")
	probe, calls := strictStubProbe(map[string]bool{"tcp|127.0.0.1:3308": true})
	if got := SocketTransportWith(probe, "/s/dolt.sock", "127.0.0.1", 3308, time.Second); got != "/s/dolt.sock" {
		t.Fatalf("transport = %q, want the socket kept (no TCP fallback)", got)
	}
	for _, c := range *calls {
		if c.network == "tcp" {
			t.Errorf("strict mode probed TCP %s", c.addr)
		}
	}
}

// Mode off, socket down, TCP up: today's fallback.
func TestSocketTransportWith_ModeOffFallsBackAsBefore(t *testing.T) {
	isolateStrictSocketEnv(t)
	probe, _ := strictStubProbe(map[string]bool{"tcp|127.0.0.1:3308": true})
	if got := SocketTransportWith(probe, "/s/dolt.sock", "127.0.0.1", 3308, time.Second); got != "" {
		t.Errorf("transport = %q, want the TCP fallback (\"\")", got)
	}
}

func TestCheckStrictSocket(t *testing.T) {
	isolateStrictSocketEnv(t)
	if err := CheckStrictSocket(""); err != nil {
		t.Errorf("mode off, no socket: %v, want nil", err)
	}
	t.Setenv(StrictSocketEnv, "1")
	if err := CheckStrictSocket("/s/dolt.sock"); err != nil {
		t.Errorf("mode on, socket: %v, want nil", err)
	}
	err := CheckStrictSocket("")
	if !errors.Is(err, ErrStrictSocket) {
		t.Fatalf("mode on, no socket: %v, want ErrStrictSocket", err)
	}
	if !strings.Contains(err.Error(), "not sent") {
		t.Errorf("error does not say the credential stayed home: %v", err)
	}
}

func TestStrictTransportAndProbeTarget(t *testing.T) {
	isolateStrictSocketEnv(t)
	if got := StrictTransport("/s/dolt.sock"); got != "" {
		t.Errorf("mode off: StrictTransport = %q, want \"\" (TCP as before)", got)
	}
	if n, a, err := ProbeTarget("/s/dolt.sock", "127.0.0.1", 3308); err != nil || n != "tcp" || a != "127.0.0.1:3308" {
		t.Errorf("mode off: ProbeTarget = %s %s %v, want tcp 127.0.0.1:3308", n, a, err)
	}
	t.Setenv(StrictSocketEnv, "1")
	if got := StrictTransport("/s/dolt.sock"); got != "/s/dolt.sock" {
		t.Errorf("mode on: StrictTransport = %q, want the socket", got)
	}
	if n, a, err := ProbeTarget("/s/dolt.sock", "127.0.0.1", 3308); err != nil || n != "unix" || a != "/s/dolt.sock" {
		t.Errorf("mode on: ProbeTarget = %s %s %v, want unix /s/dolt.sock", n, a, err)
	}
	if _, _, err := ProbeTarget("", "127.0.0.1", 3308); !errors.Is(err, ErrStrictSocket) {
		t.Errorf("mode on, no socket: ProbeTarget err = %v, want ErrStrictSocket", err)
	}
}

// countingListener is a TCP listener standing in for another account's
// process on the server's port: it counts the connections it accepts.
func countingListener(t *testing.T) (addr string, accepted *atomic.Int32) {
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
	return ln.Addr().String(), accepted
}

func pingTCP(t *testing.T, addr string) error {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("mysql", doltutil.ServerDSN{Host: host, Port: port, User: "root", Password: "hunter2", Timeout: 2 * time.Second}.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return db.PingContext(ctx)
}

// The backstop: under strict mode any MySQL connection over TCP is refused
// before a packet leaves, whatever path built its connection string.
func TestStrictSocketRefusesEveryMySQLTCPDial(t *testing.T) {
	isolateStrictSocketEnv(t)
	t.Setenv(StrictSocketEnv, "1")
	addr, accepted := countingListener(t)
	err := pingTCP(t, addr)
	if !errors.Is(err, ErrStrictSocket) && (err == nil || !strings.Contains(err.Error(), "strict socket mode")) {
		t.Fatalf("ping over TCP under strict mode: %v, want a strict-socket refusal", err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := accepted.Load(); n != 0 {
		t.Errorf("the listener on the server's port accepted %d connection(s) under strict mode, want 0", n)
	}
}

// Mode off: the driver dials TCP as before (the listener sees the dial; the
// ping then fails on the handshake, which is not this test's concern).
func TestStrictSocketModeOffDialsTCPAsBefore(t *testing.T) {
	isolateStrictSocketEnv(t)
	addr, accepted := countingListener(t)
	err := pingTCP(t, addr)
	if err != nil && strings.Contains(err.Error(), "strict socket mode") {
		t.Fatalf("mode off refused the dial: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for accepted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if accepted.Load() == 0 {
		t.Error("mode off: the TCP dial never reached the listener")
	}
}

func writeSharedServerConfig(t *testing.T, body string) {
	t.Helper()
	dir := os.Getenv("BEADS_SHARED_SERVER_DIR")
	if err := os.WriteFile(filepath.Join(dir, doltServerConfigFileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSharedServerSocket_ReadsListenerSocketInSharedServerMode(t *testing.T) {
	isolateStrictSocketEnv(t)
	sock := filepath.Join(os.Getenv("BEADS_SHARED_SERVER_DIR"), "dolt.sock")
	writeSharedServerConfig(t, "listener:\n  host: 127.0.0.1\n  port: 3308\n  socket: "+sock+"\n")

	if got := SharedServerSocket("127.0.0.1", 3308); got != "" {
		t.Errorf("not in shared-server mode: SharedServerSocket() = %q, want \"\"", got)
	}
	t.Setenv("BEADS_DOLT_SHARED_SERVER", "1")
	if got := SharedServerSocket("127.0.0.1", 3308); got != sock {
		t.Errorf("SharedServerSocket(127.0.0.1:3308) = %q, want %q", got, sock)
	}
	if got := ConfiguredSocket(&configfile.Config{}, "", 3308); got != sock {
		t.Errorf("ConfiguredSocket(no env, no metadata) = %q, want the server config's %q", got, sock)
	}
	if got := ConfiguredSocket(&configfile.Config{DoltServerSocket: "/meta/dolt.sock"}, "", 3308); got != "/meta/dolt.sock" {
		t.Errorf("ConfiguredSocket(metadata.json) = %q, want metadata.json's socket first", got)
	}
	t.Setenv("BEADS_DOLT_SERVER_SOCKET", "/env/dolt.sock")
	if got := ConfiguredSocket(&configfile.Config{DoltServerSocket: "/meta/dolt.sock"}, "", 3308); got != "/env/dolt.sock" {
		t.Errorf("ConfiguredSocket(env) = %q, want the env socket first", got)
	}
	t.Setenv("BEADS_DOLT_SERVER_SOCKET", "")
	ep := endpointFor("", &configfile.Config{}, &Config{Port: 3308})
	if ep.Socket != sock {
		t.Errorf("endpoint socket = %q, want the shared server's %q", ep.Socket, sock)
	}

	// The socket belongs to the server the file describes, 127.0.0.1:3308:
	// a remote or team host, or another local port, never takes it, so it
	// cannot reroute their reads and writes to the local shared server.
	for _, tc := range []struct {
		host string
		port int
	}{
		{"team.example.com", 4406},
		{"team.example.com", 3308},
		{"127.0.0.1", 3307},
		{"::1", 3308},
	} {
		if got := SharedServerSocket(tc.host, tc.port); got != "" {
			t.Errorf("SharedServerSocket(%s, %d) = %q, want \"\" (not the shared server)", tc.host, tc.port, got)
		}
	}
	remote := endpointFor("", &configfile.Config{DoltServerHost: "team.example.com"}, &Config{Port: 4406})
	if remote.Socket != "" {
		t.Errorf("remote endpoint socket = %q, want none", remote.Socket)
	}
	if got := ep.WithHost("team.example.com").Socket; got != "" {
		t.Errorf("WithHost(team.example.com) kept the shared socket %q", got)
	}
	if got := ep.AtPort(3307, PortSourceEnv).Socket; got != "" {
		t.Errorf("AtPort(3307) kept the shared socket %q", got)
	}
	if got := remote.WithHost("127.0.0.1").AtPort(3308, PortSourceEnv).Socket; got != sock {
		t.Errorf("an endpoint moved onto 127.0.0.1:3308 has socket %q, want the shared server's %q", got, sock)
	}
	explicit := endpointFor("", &configfile.Config{DoltServerSocket: "/meta/dolt.sock"}, &Config{Port: 3308})
	if got := explicit.AtPort(3307, PortSourceEnv).Socket; got != "/meta/dolt.sock" {
		t.Errorf("AtPort dropped metadata.json's socket: %q", got)
	}
}

// An empty or relative listener.socket names no socket bd will dial: empty is
// Dolt's /tmp default, which any account can create.
func TestSharedServerSocket_IgnoresDefaultAndRelativeSockets(t *testing.T) {
	for _, body := range []string{
		"listener:\n  port: 3308\n",
		"listener:\n  port: 3308\n  socket: \"\"\n",
		"listener:\n  port: 3308\n  socket: dolt.sock\n",
		"not: [valid\n",
	} {
		isolateStrictSocketEnv(t)
		t.Setenv("BEADS_DOLT_SHARED_SERVER", "1")
		writeSharedServerConfig(t, body)
		if got := SharedServerSocket("127.0.0.1", 3308); got != "" {
			t.Errorf("config %q: SharedServerSocket() = %q, want \"\"", body, got)
		}
	}
}

// bd rewrites dolt-server-config.yaml whenever it launches a server; the
// socket the file already names survives the rewrite, beside the
// secure_file_priv confinement (GH#8606).
func TestBuildDoltServerYAMLConfigKeepsTheSocket(t *testing.T) {
	isolateStrictSocketEnv(t)
	// Absolute on every OS: serverConfigSocket keeps only an absolute socket,
	// and "/Users/..." is not one on Windows.
	sock := filepath.Join(t.TempDir(), "dolt.sock")
	priv := "/Users/someone/.beads/shared-server/dolt-server-files"
	body, err := buildDoltServerYAMLConfig("127.0.0.1", 3308, 0, false, "/tmp/.doltcfg", priv, sock)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), doltServerConfigFileName)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := serverConfigSocket(path); got != sock {
		t.Errorf("rewritten config socket = %q, want %q\n%s", got, sock, body)
	}
	if !strings.Contains(string(body), "secure_file_priv: "+priv) {
		t.Errorf("config with a socket lost secure_file_priv %q:\n%s", priv, body)
	}
	body, err = buildDoltServerYAMLConfig("127.0.0.1", 3308, 0, false, "/tmp/.doltcfg", priv, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "socket") {
		t.Errorf("config without a socket names one:\n%s", body)
	}
}

// Endpoint.DialDSN, the connection the stop flush (bd-8wuo) and the
// diagnostics make: under strict mode a down socket stays the transport, and
// a workspace with no socket is refused.
func TestEndpointDialDSN_StrictSocket(t *testing.T) {
	isolateStrictSocketEnv(t)
	t.Setenv(StrictSocketEnv, "1")
	orig := socketDialProbe
	t.Cleanup(func() { socketDialProbe = orig })
	var tcpProbes int
	socketDialProbe = func(network, _ string, _ time.Duration) error {
		if network == "tcp" {
			tcpProbes++
			return nil
		}
		return errors.New("socket down")
	}

	ep := Endpoint{Host: "127.0.0.1", Port: 3308, Socket: "/s/dolt.sock", User: "root"}
	dsn, err := ep.DialDSN(context.Background(), "beads")
	if err != nil {
		t.Fatal(err)
	}
	if dsn.Socket != "/s/dolt.sock" {
		t.Errorf("DialDSN socket = %q, want the configured socket", dsn.Socket)
	}
	if tcpProbes != 0 {
		t.Errorf("DialDSN probed TCP %d time(s) under strict mode", tcpProbes)
	}

	_, err = Endpoint{Host: "127.0.0.1", Port: 3308, User: "root"}.DialDSN(context.Background(), "beads")
	if !errors.Is(err, ErrStrictSocket) {
		t.Errorf("DialDSN with no socket under strict mode: %v, want ErrStrictSocket", err)
	}
	if err := (Endpoint{Host: "127.0.0.1", Port: 3308}).Probe(time.Second); !errors.Is(err, ErrStrictSocket) {
		t.Errorf("Probe with no socket under strict mode: %v, want ErrStrictSocket", err)
	}
	if tcpProbes != 0 {
		t.Errorf("Probe dialed TCP under strict mode")
	}
}
