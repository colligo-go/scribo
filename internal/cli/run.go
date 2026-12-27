package cli

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"slices"

	"github.com/colligo-go/scribo/internal/db"
)

const unknown = "unknown"

func runMeta(shape db.CommandShape, step string) db.RunMeta {
	host, err := os.Hostname()
	if err != nil {
		host = ""
	}
	toolVersion, gitSHA := buildDetails()
	return db.RunMeta{
		ToolVersion: toolVersion,
		GitSHA:      gitSHA,
		GoVersion:   runtime.Version(),
		ArgvShape:   shape,
		Step:        step,
		Host:        host,
	}
}

func versionText() string {
	toolVersion, gitSHA := buildDetails()
	return fmt.Sprintf("%s (commit %s, %s)", toolVersion, gitSHA, runtime.Version())
}

func buildDetails() (toolVersion, gitSHA string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return unknown, unknown
	}
	toolVersion = info.Main.Version
	if toolVersion == "" {
		toolVersion = unknown
	}

	gitSHA = unknown
	modified := false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			if setting.Value != "" {
				gitSHA = setting.Value
			}
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if gitSHA != unknown && modified {
		gitSHA += "-dirty"
	}
	return toolVersion, gitSHA
}

func shapeOf(commandPath string, flagNames []string, positional int) db.CommandShape {
	flags := slices.Clone(flagNames)
	slices.Sort(flags)
	flags = slices.Compact(flags)
	if flags == nil {
		flags = []string{}
	}
	return db.CommandShape{Command: commandPath, Flags: flags, Args: positional}
}
