package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/process"
)

var maxBinarySize int64 = 256 << 20

const homebrewCask = "capstan-operator/tap/capstan"

var downloadTimeout = 2 * time.Minute

const commandTimeout = 10 * time.Minute

func selfUpdate(args []string) int {
	if len(args) != 0 {
		fail(diag.Usage("self-update takes no argument", "capstan self-update"))
		return 1
	}
	if err := runSelfUpdate(stdio(), process.New(process.Options{}).Timeout(commandTimeout)); err != nil {
		fail(err)
		return 1
	}

	return 0
}

var updateNow = func() int { return selfUpdate(nil) }

func runSelfUpdate(out *console.Console, runner *process.Runner) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if version == "dev" && buildInfoVersion() != "" {
		return goInstallLatest(context.Background(), out, runner, exe)
	}
	if command := packageManagerUpgrade(exe); command != nil {
		return runPackageManager(context.Background(), out, runner, command)
	}

	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()

	return replaceBinary(ctx, out, exe, releasesURL, installedVersion(), runtime.GOOS, runtime.GOARCH)
}

func packageManagerUpgrade(exe string) []string {
	if strings.Contains(filepath.ToSlash(exe), "/Caskroom/capstan/") {
		return []string{"brew", "upgrade", "--cask", homebrewCask}
	}

	return nil
}

func streaming(out *console.Console, runner *process.Runner) *process.Runner {
	return runner.Stdout(out.Stdout()).Stderr(out.Stderr())
}

func runPackageManager(ctx context.Context, out *console.Console, runner *process.Runner, command []string) error {
	out.Linef("Running %s", strings.Join(command, " "))
	res, err := streaming(out, runner).Run(ctx, command[0], command[1:]...)
	if err == nil {
		err = res.EnsureSuccessful()
	}
	if err != nil {
		return fmt.Errorf("%s failed: %w", strings.Join(command, " "), err)
	}
	if strings.TrimSpace(res.Output) == "" {
		out.Line("capstan is already up to date.")
	}

	return nil
}

func goInstallLatest(ctx context.Context, out *console.Console, runner *process.Runner, exe string) error {
	target := frameworkModule + "/cmd/capstan@latest"
	out.Linef("Running go install %s", target)
	res, err := streaming(out, runner).Run(ctx, "go", "install", target)
	if err == nil {
		err = res.EnsureSuccessful()
	}
	if err != nil {
		return fmt.Errorf("go install failed: %w", err)
	}
	if installed := installedVersionOf(ctx, runner, exe); installed != "" {
		out.Linef("Updated capstan to %s", installed)
	} else {
		out.Line("Done.")
	}

	return nil
}

func installedVersionOf(ctx context.Context, runner *process.Runner, exe string) string {
	res, err := runner.Run(ctx, exe, "version")
	if err != nil || res.Failed() {
		return ""
	}

	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(res.Output), "capstan "))
}

func replaceBinary(ctx context.Context, out *console.Console, exe, base, current, goos, goarch string) error {
	out.Line("Checking the latest release...")
	tag, err := latestTag(ctx, base)
	if err != nil {
		return fmt.Errorf("cannot find the latest release: %w", err)
	}
	out.Line("Latest release: " + tag)
	if semver.IsValid(current) && semver.Compare(current, tag) >= 0 {
		out.Linef("capstan %s is already up to date.", current)
		return nil
	}

	archive := fmt.Sprintf("capstan_%s_%s_%s.tar.gz", tag, goos, goarch)
	download := base + "/download/" + tag + "/"
	sums, err := fetch(ctx, download+"checksums.txt", nil)
	if err != nil {
		return err
	}
	want, err := checksumFor(string(sums), archive)
	if err != nil {
		return err
	}
	label := "Downloading capstan " + tag
	var progress *meter
	data, err := fetch(ctx, download+archive, func(total int64) io.Writer {
		progress = newMeter(out, label, total)
		return progress
	})
	if progress != nil {
		progress.end(err)
	}
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("checksum mismatch for %s: the download is corrupt and the binary was not replaced", archive)
	}
	out.Line("Verifying the checksum... ok")
	binary, err := extractBinary(data)
	if err != nil {
		return err
	}
	if err := writeAtomically(exe, binary); err != nil {
		return err
	}
	if current == "" {
		current = "dev"
	}
	out.Linef("Updated capstan from %s to %s.", current, tag)

	return nil
}

type meter struct {
	bar     *console.Progress
	label   string
	total   int64
	read    int64
	percent int
	shown   int64
}

func newMeter(out *console.Console, label string, total int64) *meter {
	if total > 0 {
		return &meter{bar: out.Progress(100, label), label: label, total: total}
	}

	return &meter{bar: out.Spinner(label), label: label}
}

func (m *meter) Write(p []byte) (int, error) {
	m.read += int64(len(p))
	if m.total <= 0 {
		if m.read-m.shown >= 1e5 {
			m.shown = m.read
			m.bar.Message(fmt.Sprintf("%s (%s)", m.label, formatSize(m.read)))
		}
		return len(p), nil
	}
	if percent := int(min(m.read, m.total) * 100 / m.total); percent > m.percent {
		m.bar.Advance(percent - m.percent)
		m.percent = percent
		m.bar.Message(fmt.Sprintf("%s (%s / %s)", m.label, formatSize(m.read), formatSize(m.total)))
	}

	return len(p), nil
}

func formatSize(bytes int64) string {
	switch {
	case bytes >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
	case bytes >= 1e3:
		return fmt.Sprintf("%.1f kB", float64(bytes)/1e3)
	}

	return fmt.Sprintf("%d B", bytes)
}

func (m *meter) end(err error) {
	if err != nil {
		m.bar.Fail(m.label)
		return
	}
	m.bar.Finish(m.label)
}

func fetch(ctx context.Context, url string, watch func(total int64) io.Writer) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s failed: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s failed: %s", url, resp.Status)
	}
	var body io.Reader = resp.Body
	if watch != nil {
		body = io.TeeReader(body, watch(resp.ContentLength))
	}

	return io.ReadAll(io.LimitReader(body, maxBinarySize))
}

func checksumFor(sums, archive string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(sums))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == archive {
			return fields[0], nil
		}
	}

	return "", fmt.Errorf("checksums.txt has no entry for %s", archive)
}

func extractBinary(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the archive has no capstan binary")
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag == tar.TypeReg && filepath.Base(header.Name) == "capstan" {
			binary, err := io.ReadAll(io.LimitReader(reader, maxBinarySize+1))
			if err == nil && int64(len(binary)) > maxBinarySize {
				return nil, fmt.Errorf("the binary in the archive is larger than %d MiB", maxBinarySize>>20)
			}

			return binary, err
		}
	}
}

func writeAtomically(target string, content []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".capstan-update-*")
	if err != nil {
		return &diag.Diagnostic{
			Message: "cannot write to " + dir,
			Cause:   err,
			Helps:   []string{"run capstan self-update with a user that can write there", "or reinstall capstan"},
		}
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), target)
}
