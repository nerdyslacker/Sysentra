package transactions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sysentra/internal/drivers"
	"sysentra/internal/runner"
	"sysentra/internal/security"
)

const dracut = "/usr/bin/dracut"

func validateDriverSwitchHardware(root string, request security.PackageRequest) error {
	if !drivers.SupportedSwitch(request.DriverBus, request.DriverID, request.SourceDriver, request.TargetDriver, request.Packages[0]) {
		return errors.New("driver switch is not an exact supported transition")
	}
	devices, _ := filepath.Glob(filepath.Join(root, "bus", "usb", "devices", "*"))
	for _, device := range devices {
		vendor, vendorErr := os.ReadFile(filepath.Join(device, "idVendor"))
		product, productErr := os.ReadFile(filepath.Join(device, "idProduct"))
		if vendorErr != nil || productErr != nil || strings.ToUpper(strings.TrimSpace(string(vendor))+":"+strings.TrimSpace(string(product))) != request.DriverID {
			continue
		}
		interfaces, _ := filepath.Glob(device + ":*")
		for _, intf := range interfaces {
			target, err := filepath.EvalSymlinks(filepath.Join(intf, "driver"))
			if err == nil && normalizeModuleName(filepath.Base(target)) == normalizeModuleName(request.SourceDriver) {
				return nil
			}
		}
	}
	return fmt.Errorf("%s %s is not currently bound to %s", request.DriverBus, request.DriverID, request.SourceDriver)
}

func stageDriverSwitch(modprobeDir, dracutDir string, request security.PackageRequest) ([]string, error) {
	for _, dir := range []string{modprobeDir, dracutDir} {
		if err := ensureConfigurationDirectory(dir); err != nil {
			return nil, err
		}
	}
	name := "90-sysentra-driver-" + normalizeModuleName(request.TargetDriver) + ".conf"
	paths := []string{filepath.Join(modprobeDir, name), filepath.Join(dracutDir, name)}
	contents := [][]byte{
		[]byte("# Managed by Sysentra.\nblacklist " + request.SourceDriver + "\n"),
		[]byte("# Managed by Sysentra.\nforce_drivers+=\" " + request.TargetDriver + " \"\n"),
	}
	for index, path := range paths {
		if err := writeExclusive(path, contents[index]); err != nil {
			_ = removeDriverSwitchFiles(paths[:index])
			return nil, fmt.Errorf("stage driver configuration: %w", err)
		}
	}
	return paths, nil
}

func ensureConfigurationDirectory(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return os.Mkdir(path, 0o755)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("configuration path %s is not a directory", path)
	}
	return nil
}

func writeExclusive(path string, contents []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".sysentra-driver-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o644); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(contents); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Link(temporaryPath, path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	err = directory.Sync()
	_ = directory.Close()
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func applyDriverSwitch(ctx context.Context, commandRunner runner.Runner, request security.PackageRequest, kernels []string, modprobeDir, dracutDir string, output func(string)) ([]string, error) {
	paths, err := stageDriverSwitch(modprobeDir, dracutDir, request)
	if err != nil {
		return nil, err
	}
	result, rebuildErr := runCommand(ctx, commandRunner, dracut, []string{"--regenerate-all", "--force"}, output)
	diagnostics := boundedLines(result.Stdout, result.Stderr)
	if rebuildErr == nil {
		rebuildErr = verifyInstalledDriverPackages(ctx, commandRunner, request.Packages, []string{request.TargetDriver}, kernels, map[string]bool{normalizeModuleName(request.TargetDriver): true})
	}
	if rebuildErr == nil {
		return diagnostics, nil
	}
	rollbackErr := removeDriverSwitchFiles(paths)
	_, restoreErr := runCommand(ctx, commandRunner, dracut, []string{"--regenerate-all", "--force"}, output)
	if rollbackErr != nil || restoreErr != nil {
		return diagnostics, fmt.Errorf("stage driver switch: %w; rollback configuration: %v; restore initramfs: %v", rebuildErr, rollbackErr, restoreErr)
	}
	return diagnostics, fmt.Errorf("stage driver switch: %w; staged configuration was rolled back", rebuildErr)
}

func removeDriverSwitchFiles(paths []string) error {
	for _, path := range paths {
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(contents), "# Managed by Sysentra.\n") {
			return fmt.Errorf("refusing to remove modified configuration %s", path)
		}
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}
