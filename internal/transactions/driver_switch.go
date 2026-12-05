package transactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"sysentra/internal/drivers"
	"sysentra/internal/runner"
	"sysentra/internal/security"
)

const dracut = "/usr/bin/dracut"

const systemDriverSwitchState = "/var/lib/sysentra/driver-switch.json"

const systemBootID = "/proc/sys/kernel/random/boot_id"

const systemDriverRecoveryDefinition = "/etc/sv/sysentra-driver-recovery"

const systemDriverRecoveryEnabled = "/etc/runit/runsvdir/default/sysentra-driver-recovery"

type driverSwitchState struct {
	Request            security.PackageRequest `json:"request"`
	BootID             string                  `json:"bootId"`
	RollbackRepository string                  `json:"rollbackRepository,omitempty"`
	RollbackPackages   []string                `json:"rollbackPackages,omitempty"`
	ExpectedVersion    string                  `json:"expectedDriverVersion,omitempty"`
}

func validateDriverSwitchHardware(root string, request security.PackageRequest) error {
	supported := drivers.SupportedSwitch(request.DriverBus, request.DriverID, request.SourceDriver, request.TargetDriver, request.Packages[0]) || (request.SourceDriver == "nvidia" && request.TargetDriver == "nvidia" && drivers.SupportedNVIDIABranchSwitch(request.DriverBus, request.DriverID, request.SourcePackage, request.Packages[0]))
	if !supported {
		return errors.New("driver switch is not an exact supported transition")
	}
	bound, present := exactDriverBinding(root, request.DriverBus, request.DriverID)
	if present && driverContainsModule(bound, request.SourceDriver) {
		return nil
	}
	return fmt.Errorf("%s %s is not currently bound to %s", request.DriverBus, request.DriverID, request.SourceDriver)
}

func validateDriverSwitchSourcePackage(ctx context.Context, commandRunner runner.Runner, request security.PackageRequest) error {
	if request.SourcePackage == "" {
		return nil
	}
	if err := verifyInstalledPackage(ctx, commandRunner, request.SourcePackage, ""); err != nil {
		return fmt.Errorf("verify source driver package: %w", err)
	}
	return nil
}

func validateDriverSwitchPrerequisites(ctx context.Context, commandRunner runner.Runner, request security.PackageRequest) error {
	if request.RemoveSource && request.DriverBus == "PCI" && request.SourceDriver == "nvidia" && request.TargetDriver == "nouveau" {
		if err := verifyInstalledPackage(ctx, commandRunner, "mesa-dri", ""); err != nil {
			return fmt.Errorf("switching to nouveau requires mesa-dri: %w", err)
		}
	}
	return nil
}

func stageDriverSwitch(modprobeDir, dracutDir string, request security.PackageRequest) ([]string, error) {
	for _, dir := range []string{modprobeDir, dracutDir} {
		if err := ensureConfigurationDirectory(dir); err != nil {
			return nil, err
		}
	}
	paths := driverSwitchPathsForRequest(modprobeDir, dracutDir, request)
	contents := driverSwitchContents(request)
	for index, path := range paths {
		if err := writeExclusive(path, contents[index]); err != nil {
			_ = removeDriverSwitchFiles(paths[:index], contents[:index])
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

func applyDriverSwitch(ctx context.Context, commandRunner runner.Runner, request security.PackageRequest, kernels []string, modprobeDir, dracutDir, statePath, bootID, expectedVersion string, armRecovery func() error, output func(string), rollback ...driverPackageRollback) ([]string, error) {
	removesForwardPolicy := request.RemoveSource && request.TargetDriver != "nouveau"
	policyRequest := request
	if removesForwardPolicy {
		policyRequest = driverPolicyRequest(request)
	}
	paths := driverSwitchPathsForRequest(modprobeDir, dracutDir, policyRequest)
	contents := driverSwitchContents(policyRequest)
	var err error
	if removesForwardPolicy {
		if err = removeDriverSwitchFiles(paths, contents); err != nil {
			return nil, err
		}
	} else if paths, err = stageDriverSwitch(modprobeDir, dracutDir, request); err != nil {
		return nil, err
	}
	result, rebuildErr := runCommand(ctx, commandRunner, dracut, []string{"--regenerate-all", "--force"}, output)
	diagnostics := boundedLines(result.Stdout, result.Stderr)
	if rebuildErr == nil && !request.RemoveSource {
		rebuildErr = verifyInstalledDriverPackages(ctx, commandRunner, driverVerificationPackages(request), []string{request.TargetDriver}, kernels, nil)
	}
	if rebuildErr == nil && !request.RemoveSource {
		rebuildErr = verifyDriverSwitchInitramfs(ctx, commandRunner, kernels, driverSwitchModules(request))
	}
	if rebuildErr == nil && request.RemoveSource {
		rebuildErr = verifyKernelModules(ctx, commandRunner, kernels, []string{request.TargetDriver})
	}
	if rebuildErr == nil && request.RemoveSource && !removesForwardPolicy {
		rebuildErr = verifyDriverSwitchInitramfs(ctx, commandRunner, kernels, []string{request.TargetDriver})
	}
	stateWritten := false
	if rebuildErr == nil {
		rebuildErr = writeDriverSwitchState(statePath, request, bootID, expectedVersion, rollback...)
		stateWritten = rebuildErr == nil
	}
	if rebuildErr == nil {
		if armRecovery == nil {
			rebuildErr = errors.New("early driver recovery is unavailable")
		} else if err := armRecovery(); err != nil {
			rebuildErr = fmt.Errorf("arm early driver recovery: %w", err)
		}
	}
	if rebuildErr == nil {
		return diagnostics, nil
	}
	var stateErr error
	if stateWritten {
		stateErr = removeDriverSwitchState(statePath)
	}
	var rollbackErr error
	if removesForwardPolicy {
		_, rollbackErr = stageDriverSwitch(modprobeDir, dracutDir, policyRequest)
	} else {
		rollbackErr = removeDriverSwitchFiles(paths, contents)
	}
	_, restoreErr := runCommand(ctx, commandRunner, dracut, []string{"--regenerate-all", "--force"}, output)
	if stateErr != nil || rollbackErr != nil || restoreErr != nil {
		return diagnostics, fmt.Errorf("stage driver switch: %w; remove recovery state: %v; rollback configuration: %v; restore initramfs: %v", rebuildErr, stateErr, rollbackErr, restoreErr)
	}
	return diagnostics, fmt.Errorf("stage driver switch: %w; staged configuration was rolled back", rebuildErr)
}

func driverPolicyRequest(request security.PackageRequest) security.PackageRequest {
	if !request.RemoveSource {
		return request
	}
	request.SourceDriver, request.TargetDriver = request.TargetDriver, request.SourceDriver
	request.RemoveSource = false
	return request
}

func verifyKernelModules(ctx context.Context, commandRunner runner.Runner, kernels, modules []string) error {
	for _, kernel := range kernels {
		for _, module := range modules {
			result, err := commandRunner.Run(ctx, modinfo, "-k", kernel, "-F", "filename", module)
			if err != nil || strings.TrimSpace(string(result.Stdout)) == "" {
				return fmt.Errorf("module %s is not available for kernel %s", module, kernel)
			}
		}
	}
	return nil
}

func armDriverRecovery(definition, enabled string) error {
	definitionInfo, err := os.Lstat(definition)
	if err != nil || !definitionInfo.IsDir() || definitionInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("driver recovery service definition is unavailable")
	}
	parentInfo, err := os.Lstat(filepath.Dir(enabled))
	if err != nil || !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("runit service directory is unavailable")
	}
	if target, err := os.Readlink(enabled); err == nil {
		if target == definition {
			return nil
		}
		return errors.New("driver recovery service entry has an unexpected target")
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.New("driver recovery service entry already exists")
	}
	if err := os.Symlink(definition, enabled); err != nil {
		return err
	}
	if err := syncDirectory(filepath.Dir(enabled)); err != nil {
		_ = os.Remove(enabled)
		return err
	}
	return nil
}

func disarmDriverRecovery(definition, enabled string) error {
	target, err := os.Readlink(enabled)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || target != definition {
		return errors.New("refusing to remove unexpected driver recovery service entry")
	}
	if err := os.Remove(enabled); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(enabled))
}

func removeDriverSwitchFiles(paths []string, expected [][]byte) error {
	if err := validateDriverSwitchFiles(paths, expected); err != nil {
		return fmt.Errorf("refusing to remove driver policy: %w", err)
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func driverSwitchPaths(modprobeDir, dracutDir, target string) []string {
	name := "90-sysentra-driver-" + normalizeModuleName(target) + ".conf"
	return []string{filepath.Join(modprobeDir, name), filepath.Join(dracutDir, name)}
}

func driverSwitchPathsForRequest(modprobeDir, dracutDir string, request security.PackageRequest) []string {
	paths := driverSwitchPaths(modprobeDir, dracutDir, request.TargetDriver)
	if request.SourcePackage != "" {
		return paths[1:]
	}
	return paths
}

func driverSwitchContents(request security.PackageRequest) [][]byte {
	if request.SourcePackage != "" {
		return [][]byte{[]byte("# Managed by Sysentra.\nforce_drivers+=\" " + strings.Join(driverSwitchModules(request), " ") + " \"\n")}
	}
	return [][]byte{
		[]byte("# Managed by Sysentra.\nblacklist " + request.SourceDriver + "\n"),
		[]byte("# Managed by Sysentra.\nforce_drivers+=\" " + strings.Join(driverSwitchModules(request), " ") + " \"\n"),
	}
}

func driverSwitchModules(request security.PackageRequest) []string {
	if request.DriverBus == "PCI" && request.TargetDriver == "nvidia" {
		return []string{"nvidia", "nvidia_modeset", "nvidia_drm", "nvidia_uvm"}
	}
	return []string{request.TargetDriver}
}

func driverVerificationPackages(request security.PackageRequest) []string {
	if request.DriverBus == "PCI" && request.TargetDriver == "nvidia" && len(request.Packages) == 1 {
		return []string{request.Packages[0] + "-dkms"}
	}
	return request.Packages
}

func verifyDriverSwitchInitramfs(ctx context.Context, commandRunner runner.Runner, kernels, modules []string) error {
	for _, kernel := range kernels {
		image, err := commandRunner.Run(ctx, lsinitrd, "-k", kernel)
		if err != nil {
			return fmt.Errorf("inspect initramfs for kernel %s: %w", kernel, err)
		}
		for _, module := range modules {
			if !initramfsContainsModule(image.Stdout, module) {
				return fmt.Errorf("module %s is missing from initramfs for kernel %s", module, kernel)
			}
		}
	}
	return nil
}

func writeDriverSwitchState(path string, request security.PackageRequest, bootID, expectedVersion string, rollback ...driverPackageRollback) error {
	if err := request.Validate(); err != nil || (request.SourcePackage == "" && !drivers.SupportedSwitch(request.DriverBus, request.DriverID, request.SourceDriver, request.TargetDriver, request.Packages[0])) || (request.SourcePackage != "" && !drivers.SupportedNVIDIABranchSwitch(request.DriverBus, request.DriverID, request.SourcePackage, request.Packages[0])) {
		return errors.New("refusing invalid driver switch state")
	}
	if strings.TrimSpace(bootID) == "" {
		return errors.New("refusing driver switch state without a boot ID")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return errors.New("driver switch state directory is unsafe")
	}
	stat, owned := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o022 != 0 || !owned || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("driver switch state directory is unsafe")
	}
	if !validExpectedDriverVersion(request, expectedVersion) {
		return errors.New("refusing invalid expected driver version")
	}
	state := driverSwitchState{Request: request, BootID: bootID, ExpectedVersion: expectedVersion}
	if len(rollback) > 0 {
		state.RollbackRepository = rollback[0].repository
		state.RollbackPackages = append([]string(nil), rollback[0].packages...)
		if _, err := driverRollbackFromState(path, state); err != nil {
			return err
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return closeErr
	}
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func reconcileDriverSwitch(ctx context.Context, commandRunner runner.Runner, sysRoot, statePath, modprobeDir, dracutDir, bootID string) (string, error) {
	info, statErr := os.Lstat(statePath)
	if errors.Is(statErr, os.ErrNotExist) {
		return "none", nil
	}
	if statErr != nil {
		return "", errors.New("pending driver switch state is unsafe")
	}
	stat, owned := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 || !owned || stat.Uid != uint32(os.Geteuid()) {
		return "", errors.New("pending driver switch state is unsafe")
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		return "", err
	}
	var state driverSwitchState
	if err := json.Unmarshal(data, &state); err != nil || state.Request.Validate() != nil || strings.TrimSpace(state.BootID) == "" || (state.Request.SourcePackage == "" && !drivers.SupportedSwitch(state.Request.DriverBus, state.Request.DriverID, state.Request.SourceDriver, state.Request.TargetDriver, state.Request.Packages[0])) || (state.Request.SourcePackage != "" && !drivers.SupportedNVIDIABranchSwitch(state.Request.DriverBus, state.Request.DriverID, state.Request.SourcePackage, state.Request.Packages[0])) || !validExpectedDriverVersion(state.Request, state.ExpectedVersion) {
		return "", errors.New("invalid pending driver switch state")
	}
	rollback, err := driverRollbackFromState(statePath, state)
	if err != nil {
		return "", err
	}
	if state.BootID == bootID {
		return "pending-restart", nil
	}
	request := state.Request
	bound, present := exactDriverBinding(sysRoot, request.DriverBus, request.DriverID)
	if !present || (bound == "" && request.DriverBus == "USB") {
		return "pending", nil
	}
	removesForwardPolicy := request.RemoveSource && request.TargetDriver != "nouveau"
	policyRequest := request
	if removesForwardPolicy {
		policyRequest = driverPolicyRequest(request)
	}
	paths := driverSwitchPathsForRequest(modprobeDir, dracutDir, policyRequest)
	contents := driverSwitchContents(policyRequest)
	if !removesForwardPolicy {
		if err := validateDriverSwitchFiles(paths, contents); err != nil {
			return "", err
		}
	} else {
		for _, path := range paths {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return "", errors.New("removed driver policy unexpectedly exists")
			}
		}
	}
	targetActive := driverContainsModule(bound, request.TargetDriver)
	if targetActive && state.ExpectedVersion != "" {
		result, err := commandRunner.Run(ctx, modinfo, "-F", "version", request.TargetDriver)
		if err != nil {
			return "", fmt.Errorf("read loaded target driver version: %w", err)
		}
		targetActive = strings.TrimSpace(string(result.Stdout)) == state.ExpectedVersion
	}
	if targetActive {
		if err := removeDriverPackageRollback(statePath, rollback); err != nil {
			return "", err
		}
		if err := removeDriverSwitchState(statePath); err != nil {
			return "", err
		}
		return "confirmed", nil
	}
	if err := rollback.Restore(ctx, commandRunner, nil); err != nil {
		return "", err
	}
	if removesForwardPolicy {
		if _, err := stageDriverSwitch(modprobeDir, dracutDir, policyRequest); err != nil {
			return "", err
		}
	} else if err := removeDriverSwitchFiles(paths, contents); err != nil {
		return "", err
	}
	if _, err := runCommand(ctx, commandRunner, dracut, []string{"--regenerate-all", "--force"}, nil); err != nil {
		var restoreErr error
		if !request.RemoveSource {
			_, restoreErr = stageDriverSwitch(modprobeDir, dracutDir, request)
		}
		return "", fmt.Errorf("restore previous driver initramfs: %w; restore staged policy: %v", err, restoreErr)
	}
	if err := removeDriverPackageRollback(statePath, rollback); err != nil {
		return "", err
	}
	if err := removeDriverSwitchState(statePath); err != nil {
		return "", err
	}
	return "rolled-back", nil
}

func validExpectedDriverVersion(request security.PackageRequest, version string) bool {
	if version == "" {
		return true
	}
	return request.TargetDriver == "nvidia" && len(version) <= 128 && !strings.ContainsAny(version, " /\\\t\r\n")
}

func driverRollbackFromState(statePath string, state driverSwitchState) (driverPackageRollback, error) {
	if state.RollbackRepository == "" && len(state.RollbackPackages) == 0 {
		return driverPackageRollback{}, nil
	}
	clean := filepath.Clean(state.RollbackRepository)
	if len(state.RollbackPackages) == 0 || filepath.Dir(clean) != filepath.Clean(filepath.Dir(statePath)) || !strings.HasPrefix(filepath.Base(clean), "sysentra-driver-rollback-") {
		return driverPackageRollback{}, errors.New("invalid driver rollback state")
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return driverPackageRollback{}, errors.New("driver rollback repository is unavailable")
	}
	stat, owned := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 || !owned || stat.Uid != uint32(os.Geteuid()) {
		return driverPackageRollback{}, errors.New("driver rollback repository is unsafe")
	}
	seen := map[string]bool{}
	for _, pkgver := range state.RollbackPackages {
		if _, _, ok := splitPackageVersion(pkgver); !ok || seen[pkgver] {
			return driverPackageRollback{}, errors.New("invalid driver rollback package")
		}
		seen[pkgver] = true
	}
	return driverPackageRollback{repository: clean, packages: append([]string(nil), state.RollbackPackages...)}, nil
}

func removeDriverPackageRollback(statePath string, rollback driverPackageRollback) error {
	if rollback.repository == "" {
		return nil
	}
	if err := os.RemoveAll(rollback.repository); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(statePath))
}

func removeDriverSwitchState(path string) error {
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	err = directory.Sync()
	closeErr := directory.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func validateDriverSwitchFiles(paths []string, expected [][]byte) error {
	if len(paths) != len(expected) {
		return errors.New("invalid driver policy validation request")
	}
	for index, path := range paths {
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(contents) != string(expected[index]) {
			return fmt.Errorf("driver switch configuration %s was modified", path)
		}
	}
	return nil
}

func exactUSBDriverBinding(root, id string) (string, bool) {
	devices, _ := filepath.Glob(filepath.Join(root, "bus", "usb", "devices", "*"))
	for _, device := range devices {
		vendor, vendorErr := os.ReadFile(filepath.Join(device, "idVendor"))
		product, productErr := os.ReadFile(filepath.Join(device, "idProduct"))
		if vendorErr != nil || productErr != nil || strings.ToUpper(strings.TrimSpace(string(vendor))+":"+strings.TrimSpace(string(product))) != id {
			continue
		}
		var modules []string
		interfaces, _ := filepath.Glob(device + ":*")
		for _, intf := range interfaces {
			if target, err := filepath.EvalSymlinks(filepath.Join(intf, "driver")); err == nil {
				modules = append(modules, filepath.Base(target))
			}
		}
		return strings.Join(modules, ","), true
	}
	return "", false
}

func exactPCIDriverBinding(root, id string) (string, bool) {
	devices, _ := filepath.Glob(filepath.Join(root, "bus", "pci", "devices", "*"))
	for _, device := range devices {
		vendor, vendorErr := os.ReadFile(filepath.Join(device, "vendor"))
		product, productErr := os.ReadFile(filepath.Join(device, "device"))
		detected := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(string(vendor)), "0x") + ":" + strings.TrimPrefix(strings.TrimSpace(string(product)), "0x"))
		if vendorErr != nil || productErr != nil || detected != id {
			continue
		}
		target, err := filepath.EvalSymlinks(filepath.Join(device, "driver"))
		if err != nil {
			return "", true
		}
		return filepath.Base(target), true
	}
	return "", false
}

func exactDriverBinding(root, bus, id string) (string, bool) {
	if bus == "PCI" {
		return exactPCIDriverBinding(root, id)
	}
	return exactUSBDriverBinding(root, id)
}

func driverContainsModule(drivers, module string) bool {
	wanted := normalizeModuleName(module)
	for _, current := range strings.Split(drivers, ",") {
		if normalizeModuleName(current) == wanted {
			return true
		}
	}
	return false
}

func ReconcileSystemDriverSwitch(ctx context.Context, commandRunner runner.Runner) (string, error) {
	bootID, err := os.ReadFile(systemBootID)
	if err != nil {
		return "", fmt.Errorf("read boot ID: %w", err)
	}
	return reconcileDriverSwitch(ctx, commandRunner, "/sys", systemDriverSwitchState, "/etc/modprobe.d", "/etc/dracut.conf.d", strings.TrimSpace(string(bootID)))
}

func RecoverSystemDriverSwitch(ctx context.Context, commandRunner runner.Runner) (string, error) {
	status, err := ReconcileSystemDriverSwitch(ctx, commandRunner)
	if err != nil {
		return status, err
	}
	if status == "none" || status == "confirmed" || status == "rolled-back" {
		if err := disarmDriverRecovery(systemDriverRecoveryDefinition, systemDriverRecoveryEnabled); err != nil {
			return status, fmt.Errorf("disarm early driver recovery: %w", err)
		}
	}
	return status, nil
}
