package cli

import (
	"io"
	"path/filepath"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/format"
	"github.com/colligo-go/scribo/internal/reader"
)

const rnaseq = "nfcore-rnaseq"

func writeRnaseq(w io.Writer, directory string, lines []reader.SheetLine) error {
	rows := make([][]db.Value, len(lines))
	for i, line := range lines {
		second := db.Value{IsNull: true}
		if line.Fastq2 != "" {
			second = db.Value{Raw: filepath.Join(directory, filepath.FromSlash(line.Fastq2))}
		}
		rows[i] = []db.Value{
			{Raw: line.Sample}, {Raw: filepath.Join(directory, filepath.FromSlash(line.Fastq1))}, second, {Raw: "auto"},
		}
	}
	return format.CSV(w, []string{"sample", "fastq_1", "fastq_2", "strandedness"}, rows)
}
