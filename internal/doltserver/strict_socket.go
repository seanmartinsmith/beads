package doltserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/dolthub/dolt/go/libraries/doltcore/servercfg"
	"github.com/dolthub/dolt/go/libraries/utils/filesys"
	"github.com/go-sql-driver/mysql"

	"github.com/steveyegge/beads/internal/config"
	"github.com/steveyegge/beads/internal/configfile"
	"github.com/steveyegge/beads/internal/remedy"
	"github.com/steveyegge/beads/internal/storage/doltutil"
)

// Strict-socket mode (fork, bd-rcq9). A configured unix socket is otherwise a
// preference: when it does not answer and host:port does, every dial falls
// back to TCP (SocketTransportWith). On a machine where another local account
// can bind the server's port while the socket is down, that fallback hands
// the account bd's MySQL authentication exchange, password included. Under
// strict-socket mode bd never dials the Dolt server over TCP:
//
//   - The transport policy (SocketTransportWith) keeps a configured socket
//     and probes nothing, so a dead socket fails at the dial, naming it.
//   - A dial with no socket configured is refused (CheckStrictSocket).
//   - As a backstop, the MySQL driver's "tcp" network refuses every dial
//     (strictSocketTCPDial), so a path that builds a host:port connection
//     string without consulting the socket sends nothing either.
//
// It is off unless BEADS_DOLT_SERVER_SOCKET_STRICT or the user-global
// config.yaml's dolt.socket-strict turns it on. A repository can set
// neither: project config.yaml is not read, and a .env file's value is not
// honored (config.PrivateGetenv).
const (
	StrictSocketEnv       = "BEADS_DOLT_SERVER_SOCKET_STRICT"
	StrictSocketConfigKey = "dolt.socket-strict"
)

// ErrStrictSocket marks a dial strict-socket mode refused.
var ErrStrictSocket = errors.New("strict socket mode")

// SocketStrict reports whether strict-socket mode is on:
// BEADS_DOLT_SERVER_SOCKET_STRICT when set, else dolt.socket-strict in the
// user-global config.yaml. Any value other than a false one ("0", "false",
// "off", "no", ...) turns it on, so a mistyped value fails closed, and so does
// a user config.yaml that cannot be read or parsed: the file may well say
// true, and a broken line elsewhere in it must not drop the mode silently.
func SocketStrict() bool {
	if raw := strings.TrimSpace(config.PrivateGetenv(StrictSocketEnv)); raw != "" {
		return !strictSocketFalse(raw)
	}
	raw, present, err := config.UserYamlSetting(StrictSocketConfigKey)
	if err != nil {
		return true
	}
	return present && raw != "" && !strictSocketFalse(raw)
}

// strictSocketFalse reports whether raw is a value that turns the mode off.
func strictSocketFalse(raw string) bool {
	return isFalsyBool(raw) || strings.EqualFold(strings.TrimSpace(raw), "no")
}

// CheckStrictSocket refuses, under strict-socket mode, a dial that has no
// unix socket to take: socket is the transport a caller is about to dial
// ("" for TCP). It is nil when strict mode is off or socket is set.
func CheckStrictSocket(socket string) error {
	if socket != "" || !SocketStrict() {
		return nil
	}
	return fmt.Errorf("%w (%s) is on, but no Dolt server socket is configured, so bd will not dial the server over TCP; your Dolt credential was not sent. %s",
		ErrStrictSocket, strictSocketSettingNames, strictSocketRemedy)
}

// StrictTransport is the socket a dial outside the store's transport policy
// takes: socket under strict-socket mode, else "" (TCP, as before). The sites
// that call it build a host:port connection of their own; strict mode moves
// them onto the configured socket and leaves them unchanged otherwise.
func StrictTransport(socket string) string {
	if SocketStrict() {
		return socket
	}
	return ""
}

// ProbeTarget is the network and address a reachability check of the server
// at host:port probes: socket under strict-socket mode (StrictTransport),
// else TCP, as before. Under strict mode with no socket it is
// CheckStrictSocket's error, so the check does not report a server bd will
// refuse to dial as reachable.
func ProbeTarget(socket, host string, port int) (network, addr string, err error) {
	if s := StrictTransport(socket); s != "" {
		return "unix", s, nil
	}
	if err := CheckStrictSocket(""); err != nil {
		return "", "", err
	}
	return "tcp", doltutil.ServerAddr(host, port), nil
}

const strictSocketSettingNames = StrictSocketEnv + " / " + StrictSocketConfigKey

const strictSocketRemedy = "Configure the socket with BEADS_DOLT_SERVER_SOCKET, or listener.socket in the shared server's dolt-server-config.yaml, or turn strict mode off (" + StrictSocketEnv + "=false)."

// strictSocketTCPDial is the MySQL driver's dialer for its "tcp" network: a
// plain dial, as the driver's own default, unless strict-socket mode is on,
// when it refuses before any packet leaves the machine.
func strictSocketTCPDial(ctx context.Context, addr string) (net.Conn, error) {
	if SocketStrict() {
		return nil, fmt.Errorf("%w (%s) refuses a TCP connection to the Dolt server at %s; bd dials the server only over its unix socket, and your Dolt credential was not sent. %s",
			ErrStrictSocket, strictSocketSettingNames, remedy.PrintedValue(addr), strictSocketRemedy)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

func init() {
	mysql.RegisterDialContext("tcp", strictSocketTCPDial)
}

// ConfiguredSocket is the unix socket fileCfg's workspace dials for its
// server at host:port, before the transport policy (SocketTransport) weighs
// it: BEADS_DOLT_SERVER_SOCKET, else metadata.json's dolt_server_socket, else
// the shared server's own listener.socket when host:port is that server
// (SharedServerSocket). "" means TCP.
func ConfiguredSocket(fileCfg *configfile.Config, host string, port int) string {
	if fileCfg != nil {
		if s := fileCfg.GetDoltServerSocket(); s != "" {
			return s
		}
	} else if s := os.Getenv("BEADS_DOLT_SERVER_SOCKET"); s != "" {
		return s
	}
	return SharedServerSocket(host, port)
}

// SharedServerSocket is the unix socket the shared server's own config names,
// listener.socket in <shared-server>/dolt-server-config.yaml, for a dial of
// host:port that is that server: the workspace is in shared-server mode, bd
// runs its server at host (configfile.BdRunsServerAt) and port is the file's
// listener.port. Any other endpoint (a remote or team server, another local
// port) gets "", so the shared socket never reroutes it. That file lives in
// the user's private shared-server directory, so one machine's socket never
// rides in a repository's metadata.json. Only an absolute path counts: an
// empty listener.socket means Dolt's /tmp default, which any local account
// can create, and a relative one resolves against Dolt's working directory,
// not bd's.
func SharedServerSocket(host string, port int) string {
	if port <= 0 || !IsSharedServerMode() || !configfile.BdRunsServerAt(host) {
		return ""
	}
	dir, err := SharedServerPath()
	if err != nil {
		return ""
	}
	socket, listenerPort := serverConfigListener(doltServerConfigPath(dir))
	if listenerPort != port {
		return ""
	}
	return socket
}

// serverConfigSocket is the absolute listener.socket of the Dolt server
// config at path, or "" when the file is absent, does not parse, or names
// no absolute socket.
func serverConfigSocket(path string) string {
	socket, _ := serverConfigListener(path)
	return socket
}

// serverConfigListener is serverConfigSocket's socket and the file's
// listener.port (0 when it names none).
func serverConfigListener(path string) (socket string, port int) {
	if _, err := os.Stat(path); err != nil {
		return "", 0
	}
	cfg, err := servercfg.YamlConfigFromFile(filesys.LocalFS, path)
	if err != nil {
		return "", 0
	}
	yc, ok := cfg.(*servercfg.YAMLConfig)
	if !ok {
		return "", 0
	}
	if yc.ListenerConfig.PortNumber != nil {
		port = *yc.ListenerConfig.PortNumber
	}
	if yc.ListenerConfig.Socket == nil {
		return "", port
	}
	socket = strings.TrimSpace(*yc.ListenerConfig.Socket)
	if !filepath.IsAbs(socket) {
		return "", port
	}
	return socket, port
}
