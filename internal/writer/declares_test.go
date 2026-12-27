package writer

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
)

func TestARunRecordsWhatItSaidOfEveryValue(t *testing.T) {
	bam := filepath.Join(t.TempDir(), "S1.bam")
	if err := os.WriteFile(bam, []byte("reads"), 0o644); err != nil {
		t.Fatal(err)
	}
	record := func(sample string, values db.Values, inputs ...Input) Record {
		return Record{Key: db.Key{"sample": {Raw: sample}}, Values: values, Inputs: inputs}
	}
	reads := db.Values{"reads": {Raw: "10"}}
	both := db.Values{"reads": {Raw: "10"}, "rate": {Raw: "0.9"}}
	versioned := db.Values{"reads": {Raw: "10"}, "tool_version": {Raw: "2.7.11b"}}
	unversioned := db.Values{"reads": {Raw: "10"}, "tool_version": {IsNull: true}}
	whole := Input{Path: bam}
	of := func(field string) Input { return Input{Path: bam, Field: field} }

	for name, tt := range map[string]struct {
		records []Record
		want    string
	}{
		"nothing":                               {[]Record{record("S1", reads)}, "nothing"},
		"an input for the record":               {[]Record{record("S1", both, whole)}, `["inputs"]`},
		"an input for each value":               {[]Record{record("S1", both, of("reads"), of("rate"))}, `["inputs"]`},
		"an input for one value of two":         {[]Record{record("S1", both, of("rate"))}, "nothing"},
		"an input for the first of two":         {[]Record{record("S1", reads, whole), record("S2", reads)}, "nothing"},
		"an input for the second of two":        {[]Record{record("S1", reads), record("S2", reads, whole)}, "nothing"},
		"a version":                             {[]Record{record("S1", versioned)}, `["tool_version"]`},
		"a version for the first of two":        {[]Record{record("S1", versioned), record("S2", reads)}, "nothing"},
		"a version for the second of two":       {[]Record{record("S1", reads), record("S2", versioned)}, "nothing"},
		"an input and that there is no version": {[]Record{record("S1", unversioned, whole)}, `["inputs","tool_version"]`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "study.db")
			execute(t, path, "CREATE TABLE qc (sample TEXT UNIQUE, reads INTEGER, rate REAL, tool_version TEXT)")

			err := UpsertMany(context.Background(), sqlite.New(), Batch{DB: path, Table: "qc", Records: tt.records}, ignore)

			if err != nil {
				t.Fatal(err)
			}
			if got := dump(t, path, "SELECT ifnull(json_extract(argv_shape, '$.declares'), 'nothing') FROM tool_runs"); got != tt.want+"\n" {
				t.Errorf("declares = %q, want %q", got, tt.want)
			}
		})
	}
}
