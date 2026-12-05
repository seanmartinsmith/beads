package testutil

import (
	"os"
	"testing"
)

// strictSocketEnv is doltserver.StrictSocketEnv. testutil cannot import
// doltserver: doltserver's own tests import testutil.
const strictSocketEnv = "BEADS_DOLT_SERVER_SOCKET_STRICT"

// A developer machine may turn strict-socket mode on in its user-global
// config.yaml (the fleet's mini does, bd-rcq9), and under it bd refuses every
// TCP connection to a Dolt server. The test servers listen on TCP, so a test
// binary runs with the mode off unless its environment sets it; a test of the
// mode itself turns it on with t.Setenv.
func init() {
	if !testing.Testing() {
		return
	}
	if _, set := os.LookupEnv(strictSocketEnv); !set {
		_ = os.Setenv(strictSocketEnv, "0")
	}
}
