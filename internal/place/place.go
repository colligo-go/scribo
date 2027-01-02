package place

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/colligo-go/scribo/internal/exitcode"
)

const (
	othersMayUse = 0o077
	syncDirs     = "COLLIGO_SYNC_DIRS"
)

var syncedFolders = []string{
	"dropbox", "google drive", "googledrive", "my drive", "onedrive", "icloud drive", "icloud~",
	"com~apple~clouddocs", "mobile documents", "cloudstorage", "sync", "nextcloud",
}

type Allowed struct {
	SyncedPath          bool
	InsecurePermissions bool
}

func CheckStudy(named, file string, allowed Allowed) ([]exitcode.Warning, error) {
	var warnings []exitcode.Warning
	if synced(named) || synced(file) {
		warning, err := refuse(allowed.SyncedPath, exitcode.CodeSyncedPath,
			exitcode.Say("this restricted study is in a folder that is copied to a cloud"), "move it out", "--allow-synced-path")
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, warning)
	}
	for _, part := range []struct {
		what exitcode.Public
		path string
	}{{"directory", filepath.Dir(file)}, {"database", file}} {
		info, err := os.Stat(part.path)
		if err != nil {
			return nil, err
		}
		if info.Mode()&othersMayUse == 0 {
			continue
		}
		warning, err := refuse(allowed.InsecurePermissions, exitcode.CodeInsecurePerms,
			exitcode.Say("others may use the %s of this restricted study", part.what), "run chmod go= on it", "--allow-insecure-permissions")
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, warning)
	}
	return warnings, nil
}

func CheckOutput(path string, allowed Allowed) ([]exitcode.Warning, error) {
	named, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	directory, err := filepath.EvalSymlinks(filepath.Dir(named))
	if err != nil {
		return nil, err
	}
	if !synced(named) && !synced(directory) {
		return nil, nil
	}
	warning, err := refuse(allowed.SyncedPath, exitcode.CodeSyncedPath,
		exitcode.Say("the file to write holds names of a restricted study, and its folder is copied to a cloud"), "write it somewhere else", "--allow-synced-path")
	if err != nil {
		return nil, err
	}
	return []exitcode.Warning{warning}, nil
}

func refuse(allowed bool, code string, message exitcode.Text, advice, flag exitcode.Public) (exitcode.Warning, error) {
	if !allowed {
		return exitcode.Warning{}, &exitcode.Error{
			Status: exitcode.System, Code: code, Message: message,
			Context: exitcode.Say("%s; %s goes on all the same, and the run records it", advice, flag),
		}
	}
	return exitcode.Warning{Code: code, Message: message, Context: exitcode.Say("allowed by %s", flag)}, nil
}

func synced(path string) bool {
	for _, part := range strings.Split(strings.ToLower(path), string(filepath.Separator)) {
		for _, folder := range syncedFolders {
			rest, begins := strings.CutPrefix(part, folder)
			if begins && (rest == "" || strings.HasSuffix(folder, "~") || strings.ContainsAny(rest[:1], " -(")) {
				return true
			}
		}
	}
	for _, folder := range filepath.SplitList(os.Getenv(syncDirs)) {
		if folder != "" && isIn(folder, path) {
			return true
		}
	}
	return false
}

func isIn(folder, path string) bool {
	folder, err := filepath.Abs(folder)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(relative)
}
