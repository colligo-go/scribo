package multiqc

import (
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/colligo-go/scribo/internal/exitcode"
)

const SoftwareVersionsFile = "multiqc_software_versions.txt"

type SoftwareVersions map[string][]string

func ReadSoftwareVersions(r io.Reader) (SoftwareVersions, error) {
	content, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(content) {
		return nil, invalidVersions(exitcode.Say("it is not UTF-8 text"))
	}
	var header []string
	versions := SoftwareVersions{}
	number := 0
	for line := range strings.Lines(string(content)) {
		number++
		cells := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if number == 1 {
			for _, name := range cells {
				header = append(header, softwareName(name))
			}
			continue
		}
		if len(cells) != len(header) {
			return nil, invalidVersions(exitcode.Say("line %d has %d cells and the header has %d", number, len(cells), len(header)))
		}
		for i := 1; i < len(cells); i++ {
			versions.add(header[i], cells[i])
		}
	}
	if len(header) == 0 || header[0] != "sample" {
		return nil, invalidVersions(exitcode.Say("its header does not start with Sample"))
	}
	return versions, nil
}

func (v SoftwareVersions) add(software, cell string) {
	for version := range strings.SplitSeq(cell, ",") {
		version = strings.TrimSpace(version)
		if version == "" || slices.Contains(v[software], version) {
			continue
		}
		v[software] = append(v[software], version)
		slices.Sort(v[software])
	}
}

func (v SoftwareVersions) Of(module string) []string {
	tool, _, _ := strings.Cut(module, ":")
	tool, _, _ = strings.Cut(tool, "(")
	return v[softwareName(tool)]
}

var nameSeparators = strings.NewReplacer(" ", "", "-", "", "_", "")

func softwareName(name string) string {
	return nameSeparators.Replace(strings.ToLower(name))
}

func invalidVersions(message exitcode.Text) *exitcode.Error {
	return exitcode.New(exitcode.File, exitcode.CodeInvalidFormat, exitcode.Say("%s: %s", exitcode.Public(SoftwareVersionsFile), message), "")
}
