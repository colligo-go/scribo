package sqlite

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/colligo-go/scribo/internal/exitcode"
)

const (
	writeAccess        = 2
	writeVersionOffset = 18
	writeVersionWAL    = 2
)

func storedJournalMode(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return "", errors.New("it is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	header := make([]byte, writeVersionOffset+1)
	_, err = io.ReadFull(file, header)
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "delete", nil
	case err != nil:
		return "", err
	case header[writeVersionOffset] == writeVersionWAL:
		return "wal", nil
	}
	return "delete", nil
}

func cannotBeWritten(path string) bool {
	return syscall.Access(path, writeAccess) != nil || syscall.Access(filepath.Dir(path), writeAccess) != nil
}

func hasPendingWAL(path string) bool {
	info, err := os.Stat(path + "-wal")
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || info.Size() > 0
}

type archive struct {
	path string
	info fs.FileInfo
}

func (a *archive) unchanged() error {
	now, err := os.Stat(a.path)
	if err != nil {
		return classifyFileError(err, a.path)
	}
	if now.Size() != a.info.Size() || !now.ModTime().Equal(a.info.ModTime()) {
		return &exitcode.Error{
			Status: exitcode.System, Code: exitcode.CodeDBBusy,
			Message: exitcode.Say("the database changed while it was being read"),
			Context: exitcode.Say("%s was read without locks, because you cannot write to it or to its directory; run the command again", a.path),
		}
	}
	return nil
}
