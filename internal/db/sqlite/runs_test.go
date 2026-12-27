package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"regexp"
	"slices"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func newRunBackend(t *testing.T) *Backend {
	t.Helper()
	backend := openBackend(t, newDatabaseFile(t), localFS, db.OpenOptions{})
	if err := backend.EnsureContractTables(context.Background()); err != nil {
		t.Fatal(err)
	}
	return backend
}

func fixedNow(t *testing.T, stamp string) {
	t.Helper()
	original := now
	now = func() string { return stamp }
	t.Cleanup(func() { now = original })
}

type runRow struct {
	contractVersion int
	tool            string
	argvShape       string
	startedAt       string
	endedAt         sql.NullString
	exitCode        sql.NullInt64
	step            sql.NullString
	host            sql.NullString
}

func readRun(t *testing.T, backend *Backend, id int64) runRow {
	t.Helper()
	var row runRow
	err := backend.db.QueryRow(
		`SELECT contract_version, tool, argv_shape, started_at, ended_at, exit_code, step, host FROM tool_runs WHERE id = ?`, id).
		Scan(&row.contractVersion, &row.tool, &row.argvShape, &row.startedAt, &row.endedAt, &row.exitCode, &row.step, &row.host)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestBeginRun(t *testing.T) {
	backend := newRunBackend(t)
	fixedNow(t, "2026-11-06T12:00:00.123Z")

	id, err := backend.BeginRun(context.Background(), db.RunMeta{
		ToolVersion: "v0.1.0", GitSHA: "abc", GoVersion: "go1.26.3", ArgvShape: db.CommandShape{Command: "scribo x", Flags: []string{}},
	})
	if err != nil {
		t.Fatal(err)
	}

	row := readRun(t, backend, id)
	if row.contractVersion != db.ContractVersion || row.tool != "scribo" {
		t.Errorf("contract_version/tool = %d/%q, want %d/scribo", row.contractVersion, row.tool, db.ContractVersion)
	}
	if want := `{"command":"scribo x","flags":[],"args":0}`; row.argvShape != want {
		t.Errorf("argv_shape = %s, want %s", row.argvShape, want)
	}
	if row.startedAt != "2026-11-06T12:00:00.123Z" {
		t.Errorf("started_at = %q", row.startedAt)
	}
	if row.endedAt.Valid || row.exitCode.Valid {
		t.Errorf("ended_at/exit_code = %v/%v, want NULL", row.endedAt, row.exitCode)
	}
	if row.step.Valid || row.host.Valid {
		t.Errorf("step/host = %v/%v, want NULL for empty strings", row.step, row.host)
	}
}

func TestBeginRunStoresNonEmptyOptionalFields(t *testing.T) {
	backend := newRunBackend(t)

	id, err := backend.BeginRun(context.Background(), db.RunMeta{
		ToolVersion: "v", GitSHA: "g", GoVersion: "go", Step: "align", Host: "node1",
	})
	if err != nil {
		t.Fatal(err)
	}

	row := readRun(t, backend, id)
	if row.step.String != "align" || row.host.String != "node1" {
		t.Errorf("step/host = %v/%v", row.step, row.host)
	}
}

func TestRunsReadBackWhatARunDeclared(t *testing.T) {
	backend := newRunBackend(t)
	ctx := context.Background()
	begin := func(shape db.CommandShape) int64 {
		t.Helper()
		id, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "v", GitSHA: "g", GoVersion: "go", ArgvShape: shape})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	both := begin(db.CommandShape{Command: "scribo <x> & y", Flags: []string{"db"}, Args: 2, Declares: []string{db.DeclaresInputs, db.DeclaresVersion}})
	none := begin(db.CommandShape{Command: "scribo x"})
	shapes := map[int64]string{}
	for _, shape := range []string{"verify", "", "[]", `{"args":"2","declares":["inputs"]}`, `{"declares":"inputs"}`} {
		id := begin(db.CommandShape{})
		shapes[id] = shape
		if _, err := backend.db.Exec("UPDATE tool_runs SET argv_shape = ? WHERE id = ?", shape, id); err != nil {
			t.Fatal(err)
		}
	}

	if got, want := readRun(t, backend, both).argvShape, `{"command":"scribo <x> & y","flags":["db"],"args":2,"declares":["inputs","tool_version"]}`; got != want {
		t.Errorf("argv_shape = %s, want %s", got, want)
	}
	runs, err := backend.Runs(ctx, append(slices.Collect(maps.Keys(shapes)), both, none))
	if err != nil {
		t.Fatal(err)
	}
	if got := runs[both].Declares; !slices.Equal(got, []string{"inputs", "tool_version"}) {
		t.Errorf("run %d declares %q", both, got)
	}
	if got := runs[none].Declares; len(got) != 0 {
		t.Errorf("run %d declares %q, want nothing", none, got)
	}
	for id, shape := range shapes {
		if got, ok := runs[id]; !ok || len(got.Declares) != 0 {
			t.Errorf("argv_shape %q: run %+v, found %v, want it to declare nothing", shape, got, ok)
		}
	}
}

func TestTimestampFormat(t *testing.T) {
	backend := newRunBackend(t)

	id, err := backend.BeginRun(context.Background(), db.RunMeta{ToolVersion: "v", GitSHA: "g", GoVersion: "go"})
	if err != nil {
		t.Fatal(err)
	}

	pattern := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)
	if started := readRun(t, backend, id).startedAt; !pattern.MatchString(started) {
		t.Errorf("started_at = %q, want RFC 3339 UTC with milliseconds", started)
	}
}

func TestEndRun(t *testing.T) {
	backend := newRunBackend(t)
	ctx := context.Background()
	id, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "v", GitSHA: "g", GoVersion: "go"})
	if err != nil {
		t.Fatal(err)
	}
	fixedNow(t, "2026-11-06T12:00:05.500Z")

	if err := backend.EndRun(ctx, id, 3); err != nil {
		t.Fatal(err)
	}

	row := readRun(t, backend, id)
	if row.endedAt.String != "2026-11-06T12:00:05.500Z" || row.exitCode.Int64 != 3 {
		t.Errorf("ended_at/exit_code = %v/%v", row.endedAt, row.exitCode)
	}
}

func requireInternal(t *testing.T, err error) {
	t.Helper()
	var domain *exitcode.Error
	if !errors.As(err, &domain) {
		t.Fatalf("error = %v, want an *exitcode.Error", err)
	}
	if domain.Code != "internal" || domain.Status != exitcode.System {
		t.Errorf("got status %d code %q, want %d internal", domain.Status, domain.Code, exitcode.System)
	}
}

func TestEndRunTwice(t *testing.T) {
	backend := newRunBackend(t)
	ctx := context.Background()
	id, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "v", GitSHA: "g", GoVersion: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.EndRun(ctx, id, 0); err != nil {
		t.Fatal(err)
	}

	requireInternal(t, backend.EndRun(ctx, id, 1))

	if row := readRun(t, backend, id); row.exitCode.Int64 != 0 {
		t.Errorf("second EndRun overwrote exit_code: %v", row.exitCode)
	}
}

func TestEndRunRefusesColligoRow(t *testing.T) {
	path, handle := rawDatabase(t)
	if _, err := handle.Exec(db.ToolRunsDDL); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Exec(`INSERT INTO tool_runs
		(contract_version, tool, tool_version, git_sha, go_version, argv_shape, started_at)
		VALUES (1, 'colligo', 'v0.3.0', 'abc', 'go1.26.3', '{}', '2026-11-06T10:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	backend := openBackend(t, path, localFS, db.OpenOptions{})

	requireInternal(t, backend.EndRun(context.Background(), 1, 0))

	row := readRun(t, backend, 1)
	if row.endedAt.Valid || row.exitCode.Valid {
		t.Errorf("Colligo's row was closed by Scribo: %v/%v", row.endedAt, row.exitCode)
	}
}
