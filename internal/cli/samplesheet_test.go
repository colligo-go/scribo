package cli

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/colligo-go/scribo/internal/reader"
)

func TestWriteRnaseqQuotesWhatACommaWouldSplit(t *testing.T) {
	var out bytes.Buffer
	directory := filepath.FromSlash("/data, new")
	if err := writeRnaseq(&out, directory, []reader.SheetLine{{Sample: "S", Fastq1: "e/S_1.fq", Fastq2: "e/S_2.fq"}, {Sample: "T", Fastq1: "T.fq"}}); err != nil {
		t.Fatal(err)
	}
	want := "sample,fastq_1,fastq_2,strandedness\n" + `S,"/data, new/e/S_1.fq","/data, new/e/S_2.fq",auto` + "\n" + `T,"/data, new/T.fq",,auto` + "\n"
	if out.String() != want {
		t.Errorf("samplesheet:\n%s\nwant:\n%s", out.String(), want)
	}
}
