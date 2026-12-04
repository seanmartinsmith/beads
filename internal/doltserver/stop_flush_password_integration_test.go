//go:build integration && !windows

package doltserver_test

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/steveyegge/beads/internal/doltserver"
	"github.com/steveyegge/beads/internal/storage/doltutil"
	"github.com/steveyegge/beads/internal/testutil/integration"
)

// TestLifecycle_StopFlushesPasswordProtectedServer pins bd-8wuo: when the
// server's root user has a password, kept in the credentials file the store
// reads, Stop's pre-stop flush still records a pending working-set write as
// Dolt history. Before the fix FlushWorkingSet dialed root with no password,
// so the server refused it (Error 1045) and Stop warned "could not flush
// working set before stop" and went on.
func TestLifecycle_StopFlushesPasswordProtectedServer(t *testing.T) {
	beadsDir := setupLifecycleTestDir(t)
	reg := integration.NewProcessRegistry(t)
	diag := integration.NewDiagnostics(t, beadsDir)
	diag.CaptureOnFailure()

	// The credentials file decides the password, as on a sealed shared server.
	t.Setenv("BEADS_DOLT_PASSWORD", "")
	credFile := filepath.Join(t.TempDir(), "credentials")
	t.Setenv("BEADS_CREDENTIALS_FILE", credFile)

	state, err := doltserver.Start(beadsDir)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if p, err := os.FindProcess(state.PID); err == nil {
		reg.Register(p)
	}

	const password = "flush-probe-pw"
	root := connectMySQL(t, state.Port)
	for _, stmt := range []string{
		"CREATE TABLE flush_probe (id INT PRIMARY KEY)",
		"CALL DOLT_COMMIT('-Am', 'create flush_probe')",
		"INSERT INTO flush_probe VALUES (1)",
	} {
		if _, err := root.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if n := countRows(t, root, "SELECT COUNT(*) FROM dolt_status"); n == 0 {
		t.Fatal("setup: the INSERT is not pending in dolt_status")
	}
	sealRoot(t, root, password)
	_ = root.Close()

	cred := fmt.Sprintf("[127.0.0.1:%d]\npassword=%s\n", state.Port, password)
	if err := os.WriteFile(credFile, []byte(cred), 0o600); err != nil {
		t.Fatalf("write credentials file: %v", err)
	}

	stderr := captureProcessStderr(t, func() {
		err = doltserver.Stop(beadsDir)
	})
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	reg.Deregister(state.PID)
	if strings.Contains(stderr, "could not flush working set") {
		t.Fatalf("Stop did not flush the password-protected server:\n%s", stderr)
	}

	// Restart and confirm the pending write landed in Dolt history.
	second, err := doltserver.Start(beadsDir)
	if err != nil {
		t.Fatalf("Start (after stop): %v", err)
	}
	if p, err := os.FindProcess(second.PID); err == nil {
		reg.Register(p)
	}
	db := openWithPassword(t, second.Port, password)
	if n := countRows(t, db, "SELECT COUNT(*) FROM dolt_status"); n != 0 {
		t.Errorf("after stop: %d table(s) still pending in dolt_status; want the flush to have committed them", n)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM flush_probe"); n != 1 {
		t.Errorf("after stop: flush_probe has %d rows, want 1", n)
	}
	_ = db.Close()

	if err := doltserver.Stop(beadsDir); err != nil {
		t.Fatalf("Stop (cleanup): %v", err)
	}
	reg.Deregister(second.PID)
}

// sealRoot gives every root account the password, as the mini's shared
// server was sealed (dotfiles-015y.70).
func sealRoot(t *testing.T, db *sql.DB, password string) {
	t.Helper()
	rows, err := db.Query("SELECT host FROM mysql.user WHERE user = 'root'")
	if err != nil {
		t.Fatalf("list root accounts: %v", err)
	}
	var hosts []string
	for rows.Next() {
		var host string
		if err := rows.Scan(&host); err != nil {
			t.Fatalf("scan root host: %v", err)
		}
		hosts = append(hosts, host)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("root accounts: %v", err)
	}
	_ = rows.Close()
	if len(hosts) == 0 {
		t.Fatal("no root account to seal")
	}
	for _, host := range hosts {
		stmt := fmt.Sprintf("ALTER USER 'root'@'%s' IDENTIFIED BY '%s'", host, password)
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seal root@%s: %v", host, err)
		}
	}
}

func openWithPassword(t *testing.T, port int, password string) *sql.DB {
	t.Helper()
	dsn := doltutil.ServerDSN{Host: "127.0.0.1", Port: port, User: "root", Password: password, Database: "dolt"}.String()
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	return db
}

func countRows(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// captureProcessStderr returns what fn writes to os.Stderr.
func captureProcessStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	orig := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	defer func() { os.Stderr = orig }()
	fn()
	_ = w.Close()
	os.Stderr = orig
	return <-done
}
