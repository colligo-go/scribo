package reader

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/writer"
)

type madeRun struct {
	reads string
	input string
}

func madeOf(t *testing.T, runs ...madeRun) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "study.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	change(t, path, "CREATE TABLE qc (sample TEXT UNIQUE, reads INTEGER, tool_version TEXT)")
	for _, run := range runs {
		saveRun(t, path, run)
	}
	return path
}

func saveRun(t *testing.T, path string, run madeRun) {
	t.Helper()
	request := writer.Request{
		DB: path, Table: "qc", Key: db.Key{"sample": {Raw: "S1"}},
		Values: db.Values{"reads": {Raw: run.reads}, "tool_version": {Raw: "1.0"}},
	}
	if run.input != "" {
		file := filepath.Join(filepath.Dir(path), run.input)
		if err := os.WriteFile(file, []byte(run.input), 0o600); err != nil {
			t.Fatal(err)
		}
		request.Inputs = []writer.Input{{Path: file}}
	}
	if err := writer.Upsert(context.Background(), sqlite.New(), request, ignore); err != nil {
		t.Fatal(err)
	}
}

func change(t *testing.T, path, statement string) {
	t.Helper()
	handle, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, err := handle.Exec(statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func TestEveryBackendFailureOfADiffIsReturned(t *testing.T) {
	path := madeOf(t, madeRun{"10", "a.bam"}, madeRun{"20", "a.bam"}, madeRun{"20", "a.bam"})
	for name, to := range map[string]int64{"a run that wrote": 2, "a run that changed nothing": 3} {
		t.Run(name, func(t *testing.T) {
			sweepReads(t, func(backend db.Backend) (int, error) {
				changes, err := Diff(context.Background(), backend, DiffRequest{DB: path, Table: "qc", From: 1, To: to}, ignore)
				return len(changes), err
			})
		})
	}
}

func TestDiffIsNotMixedWithAWriteThatLandsMidway(t *testing.T) {
	path := madeOf(t, madeRun{"10", "a.bam"}, madeRun{"20", "a.bam"})
	backend := &interleaved{Backend: sqlite.New(), write: func() { saveRun(t, path, madeRun{"30", "b.bam"}) }}

	changes, err := Diff(context.Background(), backend, DiffRequest{DB: path, Table: "qc", From: 1, To: 2}, ignore)

	if err != nil || backend.write != nil {
		t.Fatalf("error %v, write landed %v", err, backend.write == nil)
	}
	if len(changes) != 1 || changes[0].New.Raw != "20" || changes[0].Cause != "none" {
		t.Errorf("changes = %+v, want 10 to 20 without a cause", changes)
	}
}

func TestDiffPlacesARunThatOnlyChangedTheInputs(t *testing.T) {
	const (
		early          = "'2000-01-01T00:00:00.000Z'"
		late           = "'2999-01-01T00:00:00.000Z'"
		ofTheFirstRun  = "(SELECT max(changed_at) FROM qc_history WHERE run_id = 1)"
		ordered        = "SELECT 1"
		recordedByRun2 = "UPDATE result_inputs SET recorded_at = %s WHERE run_id = 2"
		recordedByRun3 = "UPDATE result_inputs SET recorded_at = %s WHERE run_id = 3"
	)
	for _, tt := range []struct {
		name     string
		runs     []madeRun
		from, to int64
		clock    string
		cause    string
		detail   string
	}{
		{"before the second value", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"20", "b.bam"}}, 1, 3, ordered, "input", ""},
		{"after the first value, and not part of it", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"20", "a.bam"}}, 1, 3, ordered, "none", ""},
		{"part of what it left", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"20", "a.bam"}}, 2, 3, ordered, "input", ""},
		{"followed by another one", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"10", "c.bam"}, {"20", "c.bam"}}, 2, 4, ordered, "input", ""},
		{"with a clock behind the first value", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"20", "a.bam"}}, 1, 3, fmt.Sprintf(recordedByRun2, early),
			"unknown", "the order of runs 2 and 1 is not known"},
		{"with a clock ahead of the second value", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"20", ""}}, 1, 3, fmt.Sprintf(recordedByRun2, late),
			"unknown", "the order of runs 2 and 3 is not known"},
		{"at the same instant as the first value", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"20", "a.bam"}}, 1, 3, fmt.Sprintf(recordedByRun2, ofTheFirstRun),
			"unknown", "the order of runs 2 and 1 is not known"},
		{"with a wrong clock, before inputs that are known", []madeRun{{"10", "a.bam"}, {"10", "b.bam"}, {"20", "c.bam"}, {"30", "c.bam"}}, 3, 4, fmt.Sprintf(recordedByRun2, late),
			"none", ""},
		{"with a clock behind a value without inputs", []madeRun{{"10", "a.bam"}, {"20", ""}, {"20", "b.bam"}}, 1, 3, fmt.Sprintf(recordedByRun3, early),
			"unknown", "run 2 recorded no input"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := madeOf(t, tt.runs...)
			change(t, path, tt.clock)

			changes, err := Diff(context.Background(), sqlite.New(), DiffRequest{DB: path, Table: "qc", From: tt.from, To: tt.to}, ignore)

			if err != nil || len(changes) != 1 || changes[0].Cause != tt.cause || !strings.Contains(changes[0].Detail, tt.detail) {
				t.Errorf("changes = %+v, %v, want cause %s and %q", changes, err, tt.cause, tt.detail)
			}
		})
	}
}

func TestDiffKnowsTheInputsAddedByTheRunOfTheValue(t *testing.T) {
	path := madeOf(t, madeRun{"10", "a.bam"}, madeRun{"20", "b.bam"})
	change(t, path, "UPDATE tool_runs SET argv_shape = json_remove(argv_shape, '$.declares')")

	changes, err := Diff(context.Background(), sqlite.New(), DiffRequest{DB: path, Table: "qc", From: 1, To: 2}, ignore)

	if err != nil || len(changes) != 1 || changes[0].Cause != "input" || !strings.HasSuffix(changes[0].Detail, "; run 2 recorded no tool_version") {
		t.Errorf("changes = %+v, %v, want the cause input, and no version for run 2", changes, err)
	}
}

func TestDiffWithoutHistoryFindsNothing(t *testing.T) {
	path := madeOf(t, madeRun{"10", ""}, madeRun{"20", ""})
	change(t, path, "CREATE TABLE other_qc (sample TEXT UNIQUE, reads INTEGER)")
	var warnings []string

	changes, err := Diff(context.Background(), sqlite.New(), DiffRequest{DB: path, Table: "other_qc", From: 1, To: 2},
		func(warning exitcode.Warning) { warnings = append(warnings, warning.Message.Shown()) })

	if err != nil || len(changes) != 0 || strings.Join(warnings, "; ") != "run 1 changed nothing in other_qc; run 2 changed nothing in other_qc" {
		t.Errorf("changes %+v, error %v, warnings %q", changes, err, warnings)
	}
}

func TestMeasure(t *testing.T) {
	for _, tt := range []struct{ older, newer, difference, percent string }{
		{"10", "20", "10", "100"},
		{"20", "10", "-10", "-50"},
		{"-10", "-5", "5", "50"},
		{"0.3", "0.1", "-0.2", "-66.67"},
		{"1", "3.5", "2.5", "250"},
		{"3", "100000", "99997", "3333000"},
		{"1", "9007199254740994", "9007199254740993", "900700000000000000"},
		{"0", "5", "5", "NULL"},
		{"9223372036854775807", "-9223372036854775808", "-18446744073709552000", "-200"},
		{"-1.7e308", "1.7e308", "NULL", "200"},
		{"1e-320", "1", "1", "NULL"},
	} {
		older, _ := db.Number(db.Value{Raw: tt.older})
		newer, _ := db.Number(db.Value{Raw: tt.newer})
		text := func(value db.Value) string {
			if value.IsNull {
				return "NULL"
			}
			return value.Raw
		}

		difference, percent := measure(older, newer)

		if text(difference) != tt.difference || text(percent) != tt.percent {
			t.Errorf("%s to %s: %s, %s%%, want %s, %s%%", tt.older, tt.newer, text(difference), text(percent), tt.difference, tt.percent)
		}
	}
}
