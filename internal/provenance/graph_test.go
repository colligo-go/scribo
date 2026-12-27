package provenance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

type ledger struct {
	db.Backend
	edges  []db.InputEdge
	files  []db.InvalidFile
	latest map[string]int64
}

func (l ledger) InvalidatedFiles(context.Context) ([]db.InvalidFile, error) { return l.files, nil }
func (l ledger) Edges(context.Context) ([]db.InputEdge, error)              { return l.edges, nil }
func (l ledger) Columns(context.Context, string) ([]db.Column, error)       { return nil, nil }
func (l ledger) ChangedSince(_ context.Context, _ []db.Column, table, recordKey string, historyID int64) (bool, error) {
	return l.latest[recordKey] > historyID, nil
}

func keyOf(name string) string { return `[["k","` + name + `"]]` }

func onFile(name, field, root string) db.InputEdge {
	return db.InputEdge{Table: "t", RecordKey: keyOf(name), Field: field, Input: db.Input{Kind: db.InputFile, Root: root}}
}

func onResult(name, field, used string, id int) db.InputEdge {
	root := fmt.Sprintf(`["t",%s,%d]`, keyOf(used), id)
	return db.InputEdge{Table: "t", RecordKey: keyOf(name), Field: field, Input: db.Input{Kind: db.InputResult, Root: root}}
}

func superseded(root string) db.InvalidFile {
	return db.InvalidFile{Root: root, Reason: db.ReasonFileSuperseded, Path: root + ".fastq", Accession: "sample of " + root}
}

func describe(graph *Graph, name string) string {
	var parts []string
	for _, finding := range graph.Findings(Record{Table: "t", Key: keyOf(name)}) {
		text := strings.Join(finding.Fields, "+") + ":" + finding.Reason
		for _, used := range finding.Via {
			text += ">" + strings.NewReplacer(`[["k","`, "", `"]]`, "").Replace(used.Key)
		}
		parts = append(parts, text+">"+finding.File.Root)
	}
	return strings.Join(parts, " ")
}

func TestStalenessIsReachability(t *testing.T) {
	bad := []db.InvalidFile{superseded("bad"), {Root: "bad", Reason: db.ReasonSampleWithdrawn}}
	tests := []struct {
		name   string
		edges  []db.InputEdge
		latest map[string]int64
		want   map[string]string
	}{
		{"its own file", []db.InputEdge{onFile("a", "x", "bad"), onFile("b", "x", "good")}, nil,
			map[string]string{"a": "x:file_superseded>bad", "b": ""}},
		{"one of two files", []db.InputEdge{onFile("a", "x", "good"), onFile("a", "x", "bad")}, nil,
			map[string]string{"a": "x:file_superseded>bad"}},
		{"fields with the same cause are one finding", []db.InputEdge{onFile("a", "y", "bad"), onFile("a", "x", "bad"), onFile("a", "z", "good")}, nil,
			map[string]string{"a": "x+y:file_superseded>bad"}},
		{"an edge of the whole record has no field", []db.InputEdge{onFile("a", "", "bad")}, nil,
			map[string]string{"a": ":file_superseded>bad"}},
		{"a chain, whatever the order of the edges", []db.InputEdge{onResult("c", "x", "b", 1), onResult("b", "x", "a", 1), onFile("a", "x", "bad")}, nil,
			map[string]string{"a": "x:file_superseded>bad", "b": "x:file_superseded>a>bad", "c": "x:file_superseded>b>a>bad"}},
		{"a result that changed after it was used", []db.InputEdge{onResult("b", "x", "a", 4), onResult("c", "x", "b", 1)}, map[string]int64{keyOf("a"): 5},
			map[string]string{"b": "x:result_changed>a>", "c": "x:result_changed>b>a>"}},
		{"a result as it was used", []db.InputEdge{onResult("b", "x", "a", 5)}, map[string]int64{keyOf("a"): 5},
			map[string]string{"b": ""}},
		{"a result used before and after it changed", []db.InputEdge{onResult("b", "x", "a", 4), onResult("c", "x", "a", 5)}, map[string]int64{keyOf("a"): 5},
			map[string]string{"b": "x:result_changed>a>", "c": ""}},
		{"what changed comes before what is stale behind it", []db.InputEdge{onResult("b", "x", "a", 1), onFile("b", "x", "bad"), onFile("a", "x", "bad")}, nil,
			map[string]string{"b": "x:file_superseded>bad"}},
		{"the first of two causes", []db.InputEdge{onFile("a", "x", "bad"), onResult("a", "x", "z", 1)}, map[string]int64{keyOf("z"): 2},
			map[string]string{"a": "x:file_superseded>bad"}},
		{"a cycle nothing invalidates", []db.InputEdge{onResult("a", "x", "b", 1), onResult("b", "x", "a", 1)}, nil,
			map[string]string{"a": "", "b": ""}},
		{"a cycle with a stale record in it", []db.InputEdge{onResult("a", "x", "b", 1), onResult("b", "x", "a", 1), onFile("a", "y", "bad")}, nil,
			map[string]string{"a": "x:file_superseded>b>a>bad y:file_superseded>bad", "b": "x:file_superseded>a>bad"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			graph, err := LoadGraph(context.Background(), ledger{edges: tt.edges, files: bad, latest: tt.latest})
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range tt.want {
				if got := describe(graph, name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
				if got := graph.IsStale(Record{Table: "t", Key: keyOf(name)}); got != (want != "") {
					t.Errorf("IsStale(%s) = %v", name, got)
				}
			}
		})
	}
}

func TestInvalidatedSamplesAreEveryOneBehindTheRecords(t *testing.T) {
	noSample := db.InvalidFile{Root: "bam", Reason: db.ReasonIdentityMismatch}
	graph, err := LoadGraph(context.Background(), ledger{
		files: []db.InvalidFile{superseded("2"), superseded("1"), superseded("3"), noSample},
		edges: []db.InputEdge{
			onResult("all", "x", "a", 1), onResult("all", "y", "b", 1), onResult("a", "x", "all", 1), onFile("all", "x", "bam"),
			onFile("a", "x", "2"), onFile("a", "x", "good"), onFile("b", "x", "1"), onFile("other", "x", "3"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"all": "[sample of 1 sample of 2]", "b": "[sample of 1]", "other": "[sample of 3]", "none": "[]"} {
		if got := fmt.Sprint(graph.InvalidatedSamples([]Record{{Table: "t", Key: keyOf(name)}})); got != want {
			t.Errorf("samples behind %s = %s, want %s", name, got, want)
		}
	}
}

func TestAnInputThatIsNotOfTheContractIsRefused(t *testing.T) {
	edge := onFile("a", "x", `["t"]`)
	edge.Input.Kind = db.InputResult
	_, err := LoadGraph(context.Background(), ledger{edges: []db.InputEdge{edge}})
	var domain *exitcode.Error
	if !errors.As(err, &domain) || domain.Code != "contract_mismatch" {
		t.Errorf("err = %v, want contract_mismatch", err)
	}
}

func TestAFindingAboutTheWholeRecordNamesNoField(t *testing.T) {
	graph, err := LoadGraph(context.Background(), ledger{files: []db.InvalidFile{superseded("bad")}, edges: []db.InputEdge{onFile("a", "", "bad")}})
	if err != nil {
		t.Fatal(err)
	}
	findings := graph.Findings(Record{Table: "t", Key: keyOf("a")})
	if len(findings) != 1 || len(findings[0].Fields) != 0 {
		t.Errorf("findings = %+v, want one with no field", findings)
	}
}

func TestFilesOfAreTheOnesBehindOneField(t *testing.T) {
	graph, err := LoadGraph(context.Background(), ledger{edges: []db.InputEdge{
		onFile("star", "rate", "one"), onFile("star", "reads", "of another field"), onFile("star", "", "of the whole record"),
		onResult("star", "rate", "trimmed", 5), onResult("star", "rate", "changed", 1),
		onFile("trimmed", "kept", "two"), onFile("trimmed", "cut", "one"), onResult("trimmed", "kept", "raw", 5),
		onResult("raw", "x", "trimmed", 5),
		onFile("changed", "x", "before it changed"),
	}, latest: map[string]int64{keyOf("changed"): 2}})
	if err != nil {
		t.Fatal(err)
	}

	got := graph.FilesOf(Record{Table: "t", Key: keyOf("star")}, "rate")

	if want := []string{"one", "of the whole record", "two"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
	if got := graph.FilesOf(Record{Table: "t", Key: keyOf("nobody")}, "rate"); len(got) != 0 {
		t.Errorf("files of a record without inputs = %q", got)
	}
}
