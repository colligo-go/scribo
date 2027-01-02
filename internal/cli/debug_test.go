package cli

import (
	"bytes"
	"testing"
	"time"
)

func TestAStatementIsOneLineOfTheDebugLog(t *testing.T) {
	var stderr bytes.Buffer
	tell := statementsTo(&stderr)

	tell("SELECT a,\n\t\t\"b  c\"\n\tFROM t", 1500*time.Microsecond)
	tell("COMMIT", 2*time.Second)

	if want := "DEBUG 1.500 ms: SELECT a, \"b  c\" FROM t\nDEBUG 2000.000 ms: COMMIT\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}
