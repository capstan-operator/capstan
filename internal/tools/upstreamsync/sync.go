package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func localModulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			return strings.TrimSpace(rest), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod has no module line", root)
}

func git(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

func fetchCommit(repository, commit, dir string) error {
	steps := [][]string{
		{"init", "-q"},
		{"fetch", "-q", "--depth", "1", "--filter=blob:none", repository, commit},
		{"checkout", "-q", "FETCH_HEAD"},
	}
	for _, args := range steps {
		if err := git(dir, args...); err != nil {
			return err
		}
	}
	return nil
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func fetchLatest(repository, branch, dir string) (commit, version, date string, err error) {
	steps := [][]string{
		{"init", "-q"},
		{"fetch", "-q", "--filter=blob:none", "--tags", repository, branch},
		{"checkout", "-q", "FETCH_HEAD"},
	}
	for _, args := range steps {
		if err = git(dir, args...); err != nil {
			return
		}
	}
	if commit, err = gitOutput(dir, "rev-parse", "HEAD"); err != nil {
		return
	}
	if version, err = gitOutput(dir, "describe", "--tags", "HEAD"); err != nil {
		return
	}
	date, err = gitOutput(dir, "show", "-s", "--format=%cI", "HEAD", "--")
	return
}

type usage struct{ excluded, rewritten, dropped map[string]bool }

func (u usage) unmatched(exclude map[string]string, rules []rewriteRule, drops map[string][]string) error {
	var missing []string
	for path := range exclude {
		if !u.excluded[path] {
			missing = append(missing, "exclude "+path)
		}
	}
	for _, r := range rules {
		if !u.rewritten[r.From] {
			missing = append(missing, "rewrite "+r.From)
		}
	}
	for path, names := range drops {
		for _, name := range names {
			if !u.dropped[path+" "+name] {
				missing = append(missing, "drop "+path+" "+name)
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("UPSTREAM entries match nothing upstream: %s", strings.Join(missing, ", "))
	}
	return nil
}

func copyPath(srcRoot, dstRoot, path, localModule string, u upstream, used usage) error {
	src := filepath.Join(srcRoot, filepath.FromSlash(path))
	dst := filepath.Join(dstRoot, filepath.FromSlash(path))
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("path %s is missing upstream: %w", path, err)
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(filepath.Join(path, rel))
		if _, skipped := u.Exclude[key]; skipped {
			used.excluded[key] = true
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, ".go") {
			if data, err = patchSource(data, p, key, localModule, u, used); err != nil {
				return err
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, info.Mode().Perm())
	})
}

func patchSource(data []byte, p, key, localModule string, u upstream, used usage) ([]byte, error) {
	data, err := rewriteSource(data, p, localModule, u.Rewrite, used.rewritten)
	if err != nil {
		return nil, err
	}
	return dropDecls(data, p, key, u.Drop[key], used.dropped)
}

func computeChecksums(root string, paths []string) (map[string]string, error) {
	sums := map[string]string{}
	for _, p := range paths {
		sum, err := checksumTree(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			return nil, err
		}
		sums[p] = sum
	}
	return sums, nil
}

func runSync(root, source, branch string) error {
	file := filepath.Join(root, "UPSTREAM")
	u, err := readUpstream(file)
	if err != nil {
		return err
	}
	module, err := localModulePath(root)
	if err != nil {
		return err
	}
	if source == "" {
		source = u.Repository
	}
	tmp, err := os.MkdirTemp("", "upstreamsync-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if branch != "" {
		if u.Commit, u.Version, u.Date, err = fetchLatest(source, branch, tmp); err != nil {
			return err
		}
	} else if err := fetchCommit(source, u.Commit, tmp); err != nil {
		return err
	}
	used := usage{excluded: map[string]bool{}, rewritten: map[string]bool{}, dropped: map[string]bool{}}
	for _, p := range u.Paths {
		if err := copyPath(tmp, root, p, module, u, used); err != nil {
			return err
		}
	}
	if err := used.unmatched(u.Exclude, u.Rewrite, u.Drop); err != nil {
		return err
	}
	if err := writeUpstream(file, u); err != nil {
		return err
	}
	return record(root)
}

func record(root string) error {
	file := filepath.Join(root, "UPSTREAM")
	u, err := readUpstream(file)
	if err != nil {
		return err
	}
	if u.Checksums, err = computeChecksums(root, u.Paths); err != nil {
		return err
	}
	return writeUpstream(file, u)
}

func check(root string) ([]string, error) {
	u, err := readUpstream(filepath.Join(root, "UPSTREAM"))
	if err != nil {
		return nil, err
	}
	sums, err := computeChecksums(root, u.Paths)
	if err != nil {
		return nil, err
	}
	var differing []string
	for _, p := range u.Paths {
		if u.Checksums[p] != sums[p] {
			differing = append(differing, p)
		}
	}
	return differing, nil
}
