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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/capstan-operator/capstan/internal/diag"
)

const maxBinarySize = 256 << 20

const homebrewCask = "capstan-operator/tap/capstan"

var downloadTimeout = 2 * time.Minute

func selfUpdate(args []string) int {
	if len(args) != 0 {
		fail(diag.Usage("self-update takes no argument", "capstan self-update"))
		return 1
	}
	if err := runSelfUpdate(os.Stdout, os.Stderr); err != nil {
		fail(err)
		return 1
	}

	return 0
}

func runSelfUpdate(stdout, stderr io.Writer) error {
	if version == "dev" && buildInfoVersion() != "" {
		return goInstallLatest(stdout, stderr)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if command := packageManagerUpgrade(exe); command != nil {
		cmd := exec.Command(command[0], command[1:]...)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s failed: %w", strings.Join(command, " "), err)
		}

		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()

	return replaceBinary(ctx, stdout, exe, releasesURL, installedVersion(), runtime.GOOS, runtime.GOARCH)
}

func packageManagerUpgrade(exe string) []string {
	if strings.Contains(filepath.ToSlash(exe), "/Caskroom/capstan/") {
		return []string{"brew", "upgrade", "--cask", homebrewCask}
	}

	return nil
}

func goInstallLatest(stdout, stderr io.Writer) error {
	cmd := exec.Command("go", "install", frameworkModule+"/cmd/capstan@latest")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go install failed: %w", err)
	}

	return nil
}

func replaceBinary(ctx context.Context, stdout io.Writer, exe, base, current, goos, goarch string) error {
	tag, err := latestTag(ctx, base)
	if err != nil {
		return fmt.Errorf("cannot find the latest release: %w", err)
	}
	if semver.IsValid(current) && semver.Compare(current, tag) >= 0 {
		_, _ = fmt.Fprintf(stdout, "capstan %s is already up to date.\n", current)
		return nil
	}

	archive := fmt.Sprintf("capstan_%s_%s_%s.tar.gz", tag, goos, goarch)
	download := base + "/download/" + tag + "/"
	sums, err := fetch(ctx, download+"checksums.txt")
	if err != nil {
		return err
	}
	want, err := checksumFor(string(sums), archive)
	if err != nil {
		return err
	}
	data, err := fetch(ctx, download+archive)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("checksum mismatch for %s: the download is corrupt and the binary was not replaced", archive)
	}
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
	_, _ = fmt.Fprintf(stdout, "Updated capstan from %s to %s.\n", current, tag)

	return nil
}

func fetch(ctx context.Context, url string) ([]byte, error) {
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

	return io.ReadAll(io.LimitReader(resp.Body, maxBinarySize))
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
			return io.ReadAll(io.LimitReader(reader, maxBinarySize))
		}
	}
}

func writeAtomically(target string, content []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".capstan-update-*")
	if err != nil {
		return fmt.Errorf("cannot write to %s: %w. Run self-update with a user that can write there, or reinstall capstan", dir, err)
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
