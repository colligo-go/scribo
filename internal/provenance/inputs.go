package provenance

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"lukechampine.com/blake3"
)

const (
	rootSize       = 32
	readBufferSize = 1 << 20
	baselineLayout = "2006-01-02T15:04:05.000000000Z"
)

type File struct {
	Root       string
	Unverified exitcode.Public
}

func ResolveFile(ctx context.Context, backend db.Backend, database, path string) (File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return File{}, fileError(path, err)
	}
	if !info.Mode().IsRegular() {
		return File{}, exitcode.New(exitcode.File, exitcode.CodeInputNotFound,
			exitcode.Say("input %s is not a regular file", exitcode.Path(path)), "an input is one file: name each file of a directory")
	}
	root, unverified, err := custody(ctx, backend, database, path, info)
	if err != nil {
		return File{}, err
	}
	if unverified != "" {
		if root, err = hash(ctx, path); err != nil {
			return File{}, err
		}
	}
	return File{Root: root, Unverified: unverified}, nil
}

func custody(ctx context.Context, backend db.Backend, database, path string, info fs.FileInfo) (string, exitcode.Public, error) {
	for _, relative := range RelativePaths(database, path) {
		file, found, err := backend.FileAt(ctx, relative)
		if err != nil {
			return "", "", err
		}
		if !found {
			continue
		}
		recorded, err := os.Stat(filepath.Join(filepath.Dir(database), filepath.FromSlash(relative)))
		if err != nil || !os.SameFile(recorded, info) {
			continue
		}
		return file.Root, whyUnverified(file, info), nil
	}
	return "", "Colligo has no file at this path", nil
}

func whyUnverified(file db.File, info fs.FileInfo) exitcode.Public {
	switch {
	case !db.UnderCustody(file.Status):
		return exitcode.Public("its status in Colligo is " + file.Status)
	case file.Root == "" || file.Verified == nil:
		return "Colligo has not verified it"
	case !unchanged(*file.Verified, info):
		return "it changed after Colligo verified it"
	}
	return ""
}

func unchanged(baseline db.Baseline, info fs.FileInfo) bool {
	if info.Size() != baseline.Size || info.ModTime().UTC().Format(baselineLayout) != baseline.ModTime {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return baseline.Inode == 0 || ok && int64(stat.Ino) == baseline.Inode
}

func RelativePaths(database, path string) []string {
	var paths []string
	add := func(directory, file string) {
		relative, err := filepath.Rel(directory, file)
		if err == nil && filepath.IsLocal(relative) {
			paths = append(paths, filepath.ToSlash(relative))
		}
	}
	directory, dirErr := filepath.Abs(filepath.Dir(database))
	file, fileErr := filepath.Abs(path)
	if dirErr != nil || fileErr != nil {
		return nil
	}
	add(directory, file)
	realDirectory, dirErr := filepath.EvalSymlinks(directory)
	realFile, fileErr := filepath.EvalSymlinks(file)
	if dirErr == nil && fileErr == nil {
		add(realDirectory, realFile)
	}
	return paths
}

func hash(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fileError(path, err)
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return "", fileError(path, err)
	}
	hasher := blake3.New(rootSize, nil)
	buffer := make([]byte, readBufferSize)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buffer)
		hasher.Write(buffer[:n])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fileError(path, err)
		}
	}
	after, err := file.Stat()
	if err != nil {
		return "", fileError(path, err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", exitcode.New(exitcode.System, exitcode.CodeIOError,
			exitcode.Say("input %s changed while it was read", exitcode.Path(path)), "wait for the step that writes it to end")
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func fileError(path string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return exitcode.New(exitcode.File, exitcode.CodeInputNotFound, exitcode.Say("input %s does not exist", exitcode.Path(path)), "")
	case errors.Is(err, fs.ErrPermission):
		return exitcode.New(exitcode.System, exitcode.CodePermissionDenied, exitcode.Say("input %s cannot be read", exitcode.Path(path)), "")
	}
	return exitcode.New(exitcode.System, exitcode.CodeIOError, exitcode.Say("cannot read input %s: %v", exitcode.Path(path), err), "")
}
