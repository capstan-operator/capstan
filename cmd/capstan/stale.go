package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/mod/modfile"
)

var errNewer = errors.New("newer source")

func upToDate(root, binary string) bool {
	built, err := os.Stat(binary)
	if err != nil || inWorkspace(root) {
		return false
	}
	for _, dir := range append([]string{root}, localReplaces(root)...) {
		if newerThan(dir, built.ModTime(), binary) {
			return false
		}
	}

	return true
}

func newerThan(dir string, built time.Time, binary string) bool {
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != dir && (entry.Name() == ".git" || filepath.Join(path, "app") == binary) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(built) {
			return errNewer
		}
		return nil
	})

	return err != nil
}

func localReplaces(root string) []string {
	gomod := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(gomod)
	if err != nil {
		return nil
	}
	file, err := modfile.Parse(gomod, data, nil)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, r := range file.Replace {
		if r.New.Version != "" {
			continue
		}
		dir := r.New.Path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		dirs = append(dirs, dir)
	}

	return dirs
}
