package place

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/exitcode"
)

func TestTheSyncedFoldersAreThoseOfTheContract(t *testing.T) {
	contract, err := os.ReadFile(filepath.Join("..", "..", "docs", "CONTRACT.md"))
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile("(?s)\\*\\*Synced folders\\.\\*\\*.*?```\n(.*?)```").FindSubmatch(contract)
	if list == nil {
		t.Fatal("CONTRACT.md §2 has no list of synced folders")
	}
	if listed := strings.Split(strings.Join(strings.Fields(string(list[1])), " "), ", "); !slices.Equal(listed, syncedFolders) {
		t.Errorf("the contract lists %q\nScribo refuses    %q", listed, syncedFolders)
	}
}

func TestAPathInAFolderThatIsCopiedToACloud(t *testing.T) {
	t.Setenv(syncDirs, "")
	for path, want := range map[string]bool{
		"/home/ana/Dropbox/trial/study.db":             true,
		"/home/ana/Dropbox (Personal)/study.db":        true,
		"/home/ana/OneDrive - Hospital/study.db":       true,
		"/home/ana/GoogleDrive/study.db":               true,
		"/Users/ana/Library/Mobile Documents/study.db": true,
		"/Users/ana/Library/iCloud~org~lab/study.db":   true,
		"/Users/ana/Library/CloudStorage/Box/study.db": true,
		"/data/SYNC/study.db":                          true,
		"/data/sync-of-the-lab/study.db":               true,
		"/data/synchrotron/study.db":                   false,
		"/data/syncope-trial/study.db":                 false,
		"/data/my-dropbox-notes/study.db":              false,
		"/data/dropbox.old/study.db":                   false,
		"/data/icloud/study.db":                        false,
		"/data/trial/sync.db":                          false,
	} {
		if got := synced(path); got != want {
			t.Errorf("synced(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestTheFoldersThatTheUserNamesAreCopiedToo(t *testing.T) {
	work, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(syncDirs, strings.Join([]string{"", "/data/shared", "testdata", ""}, string(filepath.ListSeparator)))
	for path, want := range map[string]bool{
		"/data/shared/trial/study.db":               true,
		"/data/shared":                              true,
		"/data/shared-by-nobody/study.db":           false,
		"/data/study.db":                            false,
		filepath.Join(work, "testdata", "study.db"): true,
		filepath.Join(work, "study.db"):             false,
		"/data/shared/../private/study.db":          false,
	} {
		if got := synced(filepath.Clean(path)); got != want {
			t.Errorf("synced(%q) = %v, want %v", path, got, want)
		}
	}
}

func study(t *testing.T, folders ...string) string {
	t.Helper()
	dir := filepath.Join(append([]string{t.TempDir()}, folders...)...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	chmod(t, dir, 0o700)
	path := filepath.Join(dir, "patient-7.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func chmod(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func requireRefusal(t *testing.T, err error, code, want string) {
	t.Helper()
	var domain *exitcode.Error
	if !errors.As(err, &domain) {
		t.Fatalf("error = %v, want an *exitcode.Error", err)
	}
	said := domain.Message.Shown() + "\n" + domain.Context.Shown()
	if domain.Status != exitcode.System || domain.Code != code || !strings.Contains(said, want) {
		t.Errorf("status %d, %s: %s, want 5, %s and %q", domain.Status, domain.Code, said, code, want)
	}
	if strings.Contains(said, "patient") || strings.Contains(said, "/") {
		t.Errorf("the error names the place: %s", said)
	}
}

func TestAnyPermissionOfOthersIsRefused(t *testing.T) {
	t.Setenv(syncDirs, "")
	file := study(t)
	directory := filepath.Dir(file)
	if warnings, err := CheckStudy(file, file, Allowed{}); err != nil || warnings != nil {
		t.Fatalf("a private study: %v, %v, want nothing to say", warnings, err)
	}
	for _, part := range []struct {
		what, path string
		own        fs.FileMode
	}{{"directory", directory, 0o700}, {"database", file, 0o600}} {
		for bit := fs.FileMode(0o001); bit <= 0o040; bit <<= 1 {
			t.Run(fmt.Sprintf("%s %04o", part.what, part.own|bit), func(t *testing.T) {
				chmod(t, part.path, part.own|bit)
				defer chmod(t, part.path, part.own)
				_, err := CheckStudy(file, file, Allowed{SyncedPath: true})
				requireRefusal(t, err, "insecure_permissions", "others may use the "+part.what+" of this restricted study\nrun chmod go= on it; --allow-insecure-permissions")
			})
		}
	}
}

func TestAStudyIsRefusedByTheNameThatWasGivenAndByTheOneBehindIt(t *testing.T) {
	t.Setenv(syncDirs, "")
	inside, outside := study(t, "Dropbox"), study(t)
	for name, paths := range map[string][2]string{
		"no link":            {inside, inside},
		"a link that enters": {outside, inside},
		"a link that leaves": {inside, outside},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := CheckStudy(paths[0], paths[1], Allowed{InsecurePermissions: true})
			requireRefusal(t, err, "synced_path", "copied to a cloud\nmove it out; --allow-synced-path")
		})
	}
}

func TestWhatIsAllowedIsSaidOnce(t *testing.T) {
	t.Setenv(syncDirs, "")
	file := study(t, "Nextcloud")
	chmod(t, file, 0o604)
	chmod(t, filepath.Dir(file), 0o750)

	warnings, err := CheckStudy(file, file, Allowed{SyncedPath: true, InsecurePermissions: true})

	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, warning := range warnings {
		said = append(said, warning.Code+": "+warning.Message.Shown()+", "+warning.Context.Shown())
	}
	want := []string{
		"synced_path: this restricted study is in a folder that is copied to a cloud, allowed by --allow-synced-path",
		"insecure_permissions: others may use the directory of this restricted study, allowed by --allow-insecure-permissions",
		"insecure_permissions: others may use the database of this restricted study, allowed by --allow-insecure-permissions",
	}
	if !slices.Equal(said, want) {
		t.Errorf("warnings %q\nwant     %q", said, want)
	}
}

func TestAStudyThatIsGoneIsAnErrorOfTheFile(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone", "study.db")
	if _, err := CheckStudy(gone, gone, Allowed{}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want that it does not exist", err)
	}
}

func TestAFileToWriteIsRefusedInAFolderThatIsCopied(t *testing.T) {
	t.Setenv(syncDirs, "")
	copied, private := filepath.Dir(study(t, "Dropbox")), filepath.Dir(study(t))
	link := filepath.Join(private, "out")
	if err := os.Symlink(copied, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(copied, "patient-7.tsv"), filepath.Join(link, "patient-7.tsv")} {
		_, err := CheckOutput(path, Allowed{})
		requireRefusal(t, err, "synced_path", "copied to a cloud\nwrite it somewhere else; --allow-synced-path")
		if warnings, err := CheckOutput(path, Allowed{SyncedPath: true}); err != nil || len(warnings) != 1 || warnings[0].Code != "synced_path" {
			t.Errorf("allowed: %v, %v, want one synced_path warning", warnings, err)
		}
	}
	chmod(t, private, 0o755)
	if warnings, err := CheckOutput(filepath.Join(private, "patient-7.tsv"), Allowed{}); err != nil || warnings != nil {
		t.Errorf("another folder: %v, %v, want nothing to say", warnings, err)
	}
	if _, err := CheckOutput(filepath.Join(private, "gone", "patient-7.tsv"), Allowed{}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a folder that is not there: %v, want that it does not exist", err)
	}
}
