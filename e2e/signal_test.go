package e2e

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func holdWriteLock(t *testing.T, path string) (release func()) {
	t.Helper()
	handle, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := handle.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() {
		conn.ExecContext(context.Background(), "ROLLBACK")
		conn.Close()
		handle.Close()
	})
	t.Cleanup(release)
	return release
}

func TestSignalInTheMiddleOfAWriteClosesTheRun(t *testing.T) {
	t.Parallel()
	report := syntheticReport(t, 400, 10, 1)
	path := syntheticDB(t, report)
	command := exec.Command(binaryPath, ingestTool(path, report)...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	writing := waitForWrite(path)
	signalled := command.Process.Signal(syscall.SIGTERM)
	command.Wait()
	if writing != nil || signalled != nil {
		t.Fatal(writing, signalled)
	}

	want := "ERROR [interrupted]: interrupted by a signal\n→ the transaction was rolled back; nothing was written\n"
	if command.ProcessState.ExitCode() != 5 || stderr.String() != want {
		t.Errorf("exit %d, stderr %q, want 5 and %q", command.ProcessState.ExitCode(), stderr.String(), want)
	}
	if left := count(t, path, "big") + count(t, path, "big_history"); left != "00" {
		t.Errorf("%s records and history rows after the signal", left)
	}
	runs := query(t, path, "SELECT ended_at IS NOT NULL, exit_code FROM tool_runs")
	if fmt.Sprint(runs) != "[[1 5]]" {
		t.Errorf("tool_runs = %v, want one closed run with exit 5", runs)
	}
}

func TestSignalEndsAWaitingUpsertCleanly(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		signal  os.Signal
		journal string
	}{
		{"SIGINT", os.Interrupt, "WAL"},
		{"SIGTERM", syscall.SIGTERM, "WAL"},
		{"SIGTERM while the database opens", syscall.SIGTERM, "DELETE"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := seeded(t)
			query(t, path, "PRAGMA journal_mode = "+tt.journal)
			before := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "tool_runs")
			holdWriteLock(t, path)

			command := exec.Command(binaryPath, "upsert", "--db", path, "--table", "rnaseq_qc",
				"--key", "sample=S1", "--key", "replicate=1", "--busy-timeout", "30000", "note=waiting")
			var stdout, stderr bytes.Buffer
			command.Stdout = &stdout
			command.Stderr = &stderr
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- command.Wait() }()

			time.Sleep(300 * time.Millisecond)
			signalled := time.Now()
			if err := command.Process.Signal(tt.signal); err != nil {
				t.Fatal(err)
			}

			select {
			case err := <-done:
				exitCode := command.ProcessState.ExitCode()
				if exitCode != 5 {
					t.Errorf("exit %d (%v), stderr %q, want 5", exitCode, err, stderr.String())
				}
			case <-time.After(3 * time.Second):
				command.Process.Kill()
				<-done
				t.Fatalf("still running 3s after the signal, stderr %q", stderr.String())
			}
			if elapsed := time.Since(signalled); elapsed > 3*time.Second {
				t.Errorf("took %v to end", elapsed)
			}
			if !strings.Contains(stderr.String(), "ERROR [interrupted]") {
				t.Errorf("stderr = %q, want ERROR [interrupted]", stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}

			if after := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "tool_runs"); after != before {
				t.Errorf("state changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}
