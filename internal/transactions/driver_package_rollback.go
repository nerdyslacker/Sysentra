package transactions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sysentra/internal/runner"
)

type driverPackageRollback struct {
	repository string
	packages   []string
}

func prepareDriverPackageRollback(ctx context.Context, command runner.Runner, cacheDir, rollbackRoot string, changes []Change, output func(string)) (driverPackageRollback, error) {
	var packages []string
	for _, change := range changes {
		if change.Action != "remove" {
			continue
		}
		if change.Package == "" || change.FromVersion == "" {
			return driverPackageRollback{}, errors.New("driver rollback package is missing its reviewed version")
		}
		packages = append(packages, change.Package+"-"+change.FromVersion)
	}
	if len(packages) == 0 {
		return driverPackageRollback{}, nil
	}
	info, err := os.Lstat(rollbackRoot)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return driverPackageRollback{}, errors.New("driver rollback directory is unsafe")
	}
	repository, err := os.MkdirTemp(rollbackRoot, "sysentra-driver-rollback-")
	if err != nil {
		return driverPackageRollback{}, err
	}
	rollback := driverPackageRollback{repository: repository, packages: packages}
	fail := func(err error) (driverPackageRollback, error) {
		rollback.Cleanup()
		return driverPackageRollback{}, err
	}
	archives := make([]string, 0, len(packages))
	for _, pkgver := range packages {
		result, err := runCommand(ctx, command, xbpsInstall, []string{"--download-only", "--yes", pkgver}, output)
		if err != nil {
			return fail(fmt.Errorf("cache rollback package %s: %w: %s", pkgver, err, strings.TrimSpace(string(result.Stderr))))
		}
		name, version, ok := splitPackageVersion(pkgver)
		if !ok {
			return fail(fmt.Errorf("invalid rollback package %s", pkgver))
		}
		archive, _, err := cachedArchive(cacheDir, name, version)
		if err != nil {
			return fail(fmt.Errorf("verify rollback package %s: %w", pkgver, err))
		}
		staged := filepath.Join(repository, filepath.Base(archive))
		if err := os.Symlink(archive, staged); err != nil {
			return fail(err)
		}
		if err := os.Symlink(archive+".sig2", staged+".sig2"); err != nil {
			return fail(err)
		}
		archives = append(archives, staged)
	}
	result, err := runCommand(ctx, command, xbpsRindex, append([]string{"--add"}, archives...), output)
	if err != nil {
		return fail(fmt.Errorf("index driver rollback packages: %w: %s", err, strings.TrimSpace(string(result.Stderr))))
	}
	return rollback, nil
}

func (r driverPackageRollback) Restore(ctx context.Context, command runner.Runner, output func(string)) error {
	if r.repository == "" {
		return nil
	}
	result, err := runCommand(ctx, command, xbpsInstall, append([]string{"--yes", "--repository", r.repository, "--force"}, r.packages...), output)
	if err != nil {
		return fmt.Errorf("restore previous driver packages: %w: %s", err, strings.TrimSpace(string(result.Stderr)))
	}
	for _, pkgver := range r.packages {
		name, version, ok := splitPackageVersion(pkgver)
		if !ok {
			return fmt.Errorf("invalid rollback package %s", pkgver)
		}
		if err := verifyInstalledPackage(ctx, command, name, version); err != nil {
			return fmt.Errorf("verify restored driver package: %w", err)
		}
	}
	return nil
}

func restoreDriverPackages(ctx context.Context, command runner.Runner, rollback driverPackageRollback, cause error, output func(string)) error {
	if err := rollback.Restore(ctx, command, output); err != nil {
		return fmt.Errorf("%w; rollback failed: %v", cause, err)
	}
	return cause
}

func (r driverPackageRollback) Cleanup() {
	if r.repository != "" {
		_ = os.RemoveAll(r.repository)
	}
}
