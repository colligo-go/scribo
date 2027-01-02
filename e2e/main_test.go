package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/exitcode"
)

var binaryPath string

type result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "scribo-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)

	binaryPath = filepath.Join(dir, "scribo")
	args := []string{"build", "-race", "-o", binaryPath}
	if os.Getenv("SCRIBO_COVERDIR") != "" {
		args = append(args, "-cover", "-coverpkg=github.com/colligo-go/scribo/...")
	}
	build := exec.Command("go", append(args, "..")...)
	if output, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build failed: %v\n%s", err, output)
		return 1
	}
	return m.Run()
}

func runScribo(t *testing.T, args ...string) result {
	t.Helper()
	got := runScriboNoFatal(args...)
	if got.ExitCode < 0 {
		t.Fatalf("running scribo: %s", got.Stderr)
	}
	return got
}

func runScriboNoFatal(args ...string) result {
	return runScriboWith("", args...)
}

func runScriboWith(variable string, args ...string) result {
	command := exec.Command(binaryPath, args...)
	command.Env = append(os.Environ(), variable)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()

	exitCode := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		exitCode = exitErr.ExitCode()
	} else if err != nil {
		return result{Stderr: err.Error(), ExitCode: -1}
	}
	return result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: exitCode}
}

func TestExitCodesAndStreams(t *testing.T) {
	t.Parallel()
	usageHint := "→ run 'scribo --help' for usage\n"
	tests := []struct {
		name       string
		args       []string
		wantExit   int
		wantStderr string
		wantStdout bool
	}{
		{name: "no arguments prints help", args: nil, wantExit: 0, wantStdout: true},
		{name: "help flag", args: []string{"--help"}, wantExit: 0, wantStdout: true},
		{name: "a group of commands prints help", args: []string{"ingest"}, wantExit: 0, wantStdout: true},
		{
			name:       "unknown flag",
			args:       []string{"--no-such-flag"},
			wantExit:   1,
			wantStderr: "ERROR [usage]: unknown flag: --no-such-flag\n" + usageHint,
		},
		{
			name:       "unknown command",
			args:       []string{"bogus"},
			wantExit:   1,
			wantStderr: "ERROR [usage]: unknown command \"bogus\" for \"scribo\"\n" + usageHint,
		},
		{
			name:       "an argument a terminal would obey",
			args:       []string{"--no\x1b[2J\nERROR"},
			wantExit:   1,
			wantStderr: "ERROR [usage]: unknown flag: --no\\x1b[2J\\nERROR\n" + usageHint,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := runScribo(t, tt.args...)
			if got.ExitCode != tt.wantExit {
				t.Errorf("exit code = %d, want %d", got.ExitCode, tt.wantExit)
			}
			if got.Stderr != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", got.Stderr, tt.wantStderr)
			}
			if tt.wantStdout && !strings.Contains(got.Stdout, "scribo") {
				t.Errorf("stdout = %q, want the help text", got.Stdout)
			}
			if !tt.wantStdout && got.Stdout != "" {
				t.Errorf("stdout = %q, want empty", got.Stdout)
			}
		})
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	got := runScribo(t, "--version")

	if got.ExitCode != 0 || got.Stderr != "" {
		t.Errorf("exit %d, stderr %q, want 0 and empty", got.ExitCode, got.Stderr)
	}
	if !regexp.MustCompile(`^scribo \S+ \(commit \S+, go\S+\)\n$`).MatchString(got.Stdout) {
		t.Errorf("stdout = %q", got.Stdout)
	}
}

func TestHelpExitCodes(t *testing.T) {
	t.Parallel()
	got := runScribo(t, "help", "exit-codes")

	if got.ExitCode != 0 || got.Stderr != "" {
		t.Errorf("exit %d, stderr %q, want 0 and empty", got.ExitCode, got.Stderr)
	}
	for _, info := range exitcode.Codes {
		if !strings.Contains(got.Stdout, info.Code) {
			t.Errorf("help exit-codes does not mention %s", info.Code)
		}
	}
	for status := 0; status <= 5; status++ {
		if !regexp.MustCompile(fmt.Sprintf(`(?m)^  %d  \S`, status)).MatchString(got.Stdout) {
			t.Errorf("help exit-codes has no line for status %d", status)
		}
	}
}
