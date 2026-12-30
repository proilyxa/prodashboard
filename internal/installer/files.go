package installer

import (
	"bytes"
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/proilyxa/prodashboard/internal/atomicfile"
)

type savedFile struct {
	path string
	data []byte
	mode fs.FileMode
}

func saveFiles(paths ...string) ([]savedFile, error) {
	var out []savedFile
	for _, p := range paths {
		info, err := os.Stat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, savedFile{p, data, info.Mode().Perm()})
	}
	return out, nil
}

func restoreFiles(files []savedFile) error {
	var errs []error
	for _, f := range files {
		errs = append(errs, atomicfile.Write(f.path, bytes.NewReader(f.data), f.mode))
	}
	return errors.Join(errs...)
}

func removeFiles(paths ...string) error {
	var errs []error
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func databasePath(dir, dbPath string) (path string, inside bool) {
	path = filepath.Clean(cmp.Or(dbPath, "metrics.db"))
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return path, strings.HasPrefix(path, dir+"/")
}
