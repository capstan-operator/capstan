package main

import (
	"bufio"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

type upstream struct {
	Repository string
	Version    string
	Commit     string
	Date       string
	Paths      []string
	Exclude    map[string]string
	Rewrite    []rewriteRule
	Drop       map[string][]string
	Checksums  map[string]string
}

func readUpstream(file string) (upstream, error) {
	f, err := os.Open(file)
	if err != nil {
		return upstream{}, err
	}
	defer func() { _ = f.Close() }()

	u := upstream{Checksums: map[string]string{}, Exclude: map[string]string{}, Drop: map[string][]string{}}
	section := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if err := u.addEntry(section, file, line); err != nil {
				return upstream{}, err
			}
			continue
		}
		key, value, _ := strings.Cut(line, ":")
		var err error
		if section, err = u.setKey(key, strings.TrimSpace(value), file); err != nil {
			return upstream{}, err
		}
	}
	if err := scanner.Err(); err != nil {
		return upstream{}, err
	}
	if u.Repository == "" || u.Commit == "" || len(u.Paths) == 0 {
		return upstream{}, fmt.Errorf("%s: repository, commit and paths are required", file)
	}
	return u, nil
}

func (u *upstream) addEntry(section, file, line string) error {
	fields := strings.Fields(line)
	switch section {
	case "paths":
		u.Paths = append(u.Paths, fields[0])
	case "exclude":
		name, reason, _ := strings.Cut(strings.TrimSpace(line), " ")
		u.Exclude[name] = strings.TrimSpace(reason)
	case "rewrite":
		from, to, ok := strings.Cut(strings.TrimSpace(line), " => ")
		if !ok {
			return fmt.Errorf("%s: malformed rewrite line %q", file, line)
		}
		u.Rewrite = append(u.Rewrite, rewriteRule{from, to})
	case "drop":
		if len(fields) != 2 {
			return fmt.Errorf("%s: malformed drop line %q", file, line)
		}
		u.Drop[fields[0]] = append(u.Drop[fields[0]], fields[1])
	case "checksums":
		if len(fields) != 2 {
			return fmt.Errorf("%s: malformed checksum line %q", file, line)
		}
		u.Checksums[fields[0]] = fields[1]
	default:
		return fmt.Errorf("%s: unexpected indented line %q", file, line)
	}
	return nil
}

func (u *upstream) setKey(key, value, file string) (string, error) {
	switch key {
	case "repository":
		u.Repository = value
	case "version":
		u.Version = value
	case "commit":
		u.Commit = value
	case "date":
		u.Date = value
	case "paths", "exclude", "rewrite", "drop", "checksums":
		return key, nil
	default:
		return "", fmt.Errorf("%s: unknown key %q", file, key)
	}
	return "", nil
}

func (u upstream) render() string {
	var b strings.Builder
	fmt.Fprintf(&b, "repository: %s\n", u.Repository)
	fmt.Fprintf(&b, "version: %s\n", u.Version)
	fmt.Fprintf(&b, "commit: %s\n", u.Commit)
	fmt.Fprintf(&b, "date: %s\n", u.Date)
	b.WriteString("paths:\n")
	for _, p := range u.Paths {
		fmt.Fprintf(&b, "  %s\n", p)
	}
	if len(u.Exclude) > 0 {
		b.WriteString("exclude:\n")
		for _, f := range slices.Sorted(maps.Keys(u.Exclude)) {
			fmt.Fprintf(&b, "  %s %s\n", f, u.Exclude[f])
		}
	}
	if len(u.Rewrite) > 0 {
		b.WriteString("rewrite:\n")
		for _, r := range u.Rewrite {
			fmt.Fprintf(&b, "  %s => %s\n", r.From, r.To)
		}
	}
	if len(u.Drop) > 0 {
		b.WriteString("drop:\n")
		for _, f := range slices.Sorted(maps.Keys(u.Drop)) {
			for _, name := range u.Drop[f] {
				fmt.Fprintf(&b, "  %s %s\n", f, name)
			}
		}
	}
	if len(u.Checksums) > 0 {
		b.WriteString("checksums:\n")
		for _, p := range u.Paths {
			if sum, ok := u.Checksums[p]; ok {
				fmt.Fprintf(&b, "  %s %s\n", p, sum)
			}
		}
	}
	return b.String()
}

func writeUpstream(file string, u upstream) error {
	return os.WriteFile(file, []byte(u.render()), 0o644)
}
