package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/multiqc"
)

func completeVersions(table multiqc.Table, report, module, given string) (*exitcode.Warning, error) {
	beside, unread := versionsBeside(report, module)
	if given != "" && len(beside) > 0 && !slices.Contains(beside, given) {
		return nil, usageFor("ingest multiqc", "%s has %s %s, not the %s of --tool-version",
			exitcode.Public(multiqc.SoftwareVersionsFile), module, strings.Join(beside, ", "), given)
	}
	version := given
	if version == "" && len(beside) == 1 {
		version = beside[0]
	}
	samples := table.Samples()
	var without []string
	for _, sample := range samples {
		recorded := table.Versions[sample]
		if given != "" && recorded != "" && recorded != given {
			return nil, usageFor("ingest multiqc", "the report has %s %s for %s, not the %s of --tool-version", module, recorded, exitcode.Name(sample), given)
		}
		if recorded == "" {
			table.Versions[sample] = version
		}
		if table.Versions[sample] == "" {
			without = append(without, sample)
		}
	}
	if len(without) == 0 {
		return nil, nil
	}

	warning := exitcode.Warning{
		Code:    exitcode.CodeToolVersionUnknown,
		Message: exitcode.Say("the report records no version of %s; tool_version is NULL", module),
		Context: exitcode.Say("give it with --tool-version"),
	}
	if len(without) < len(samples) {
		warning.Message = exitcode.Say("the report records no version of %s for %s; their tool_version is NULL", module, exitcode.List[exitcode.Name](without))
	}
	switch {
	case unread != nil:
		warning.Context = exitcode.Say("%v; give it with --tool-version", unread)
	case len(beside) > 1:
		warning.Context = exitcode.Say("%s has %s; give the one that made these values with --tool-version", exitcode.Public(multiqc.SoftwareVersionsFile), strings.Join(beside, ", "))
	}
	return &warning, nil
}

func versionsBeside(report, module string) ([]string, error) {
	if filepath.Base(report) != "multiqc_data.json" {
		return nil, nil
	}
	file, err := os.Open(filepath.Join(filepath.Dir(report), multiqc.SoftwareVersionsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	versions, err := multiqc.ReadSoftwareVersions(file)
	return versions.Of(module), err
}
