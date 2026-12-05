package transactions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sysentra/internal/runner"
	"sysentra/internal/security"
)

type reconcileRunner struct{ dracutCalls int }

func (r *reconcileRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	if name != dracut {
		return runner.Result{}, errors.New("unexpected command")
	}
	r.dracutCalls++
	return runner.Result{}, nil
}

type packageRollbackReconcileRunner struct{ calls []string }

func (r *packageRollbackReconcileRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if name == xbpsInstall || name == dracut {
		return runner.Result{}, nil
	}
	if name == xbpsQuery {
		return runner.Result{Stdout: []byte("rtl8821cu-dkms-5.12_1\n")}, nil
	}
	return runner.Result{}, errors.New("unexpected command")
}

type nvidiaVersionRunner struct{ version string }

func (r nvidiaVersionRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	if name == modinfo {
		return runner.Result{Stdout: []byte(r.version + "\n")}, nil
	}
	if name == dracut || name == xbpsInstall {
		return runner.Result{}, nil
	}
	if name == xbpsQuery {
		return runner.Result{Stdout: []byte("nvidia470-470.256.02_1\n")}, nil
	}
	return runner.Result{}, errors.New("unexpected command")
}

type successfulSwitchRunner struct{}

func (successfulSwitchRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	switch name {
	case dracut:
		return runner.Result{}, nil
	case xbpsQuery:
		return runner.Result{Stdout: []byte("/usr/src/rtl8821cu-5.12/dkms.conf\n")}, nil
	case dkms:
		return runner.Result{Stdout: []byte("rtl8821cu/5.12, 6.12, x86_64: installed\n")}, nil
	case modinfo:
		return runner.Result{Stdout: []byte("/usr/lib/modules/6.12/updates/dkms/8821cu.ko.zst\n")}, nil
	case lsinitrd:
		return runner.Result{Stdout: []byte("usr/lib/modules/6.12/updates/dkms/8821cu.ko.zst\n")}, nil
	default:
		return runner.Result{}, errors.New("unexpected command")
	}
}

type nvidiaReverseRunner struct{}

func (nvidiaReverseRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	switch name {
	case dracut:
		return runner.Result{}, nil
	case modinfo:
		return runner.Result{Stdout: []byte("/usr/lib/modules/6.12/kernel/drivers/gpu/drm/nouveau/nouveau.ko.zst\n")}, nil
	case lsinitrd:
		return runner.Result{Stdout: []byte("usr/lib/modules/6.12/kernel/drivers/gpu/drm/nouveau/nouveau.ko.zst\n")}, nil
	default:
		return runner.Result{}, errors.New("unexpected command")
	}
}

func TestApplyDriverSwitchPersistsRestartVerification(t *testing.T) {
	root := t.TempDir()
	modprobeDir, dracutDir := filepath.Join(root, "modprobe.d"), filepath.Join(root, "dracut.conf.d")
	for _, path := range []string{modprobeDir, dracutDir} {
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	statePath := filepath.Join(root, "state", "driver-switch.json")
	request := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811", SourceDriver: "rtw88_8821cu", TargetDriver: "8821cu"}

	if _, err := applyDriverSwitch(context.Background(), successfulSwitchRunner{}, request, []string{"6.12"}, modprobeDir, dracutDir, statePath, "boot-before", "", func() error { return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(statePath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("state mode=%v err=%v", info.Mode().Perm(), err)
	}
}

func TestNVIDIABranchSwitchNeverBlacklistsSharedModule(t *testing.T) {
	request := security.PackageRequest{Packages: []string{"nvidia"}, SourcePackage: "nvidia470", DriverBus: "PCI", SourceDriver: "nvidia", TargetDriver: "nvidia"}
	contents := driverSwitchContents(request)
	if len(contents) != 1 || strings.Contains(string(contents[0]), "blacklist") || !strings.Contains(string(contents[0]), "nvidia_modeset") {
		t.Fatalf("contents = %q", contents)
	}
}

func TestNVIDIAReverseSwitchStagesNouveau(t *testing.T) {
	root := t.TempDir()
	modprobeDir, dracutDir := filepath.Join(root, "modprobe.d"), filepath.Join(root, "dracut.conf.d")
	request := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"nvidia"}, DriverBus: "PCI", DriverID: "10DE:2684", SourceDriver: "nvidia", TargetDriver: "nouveau", RemoveSource: true}
	statePath := filepath.Join(root, "state", "driver-switch.json")

	if _, err := applyDriverSwitch(context.Background(), nvidiaReverseRunner{}, request, []string{"6.12"}, modprobeDir, dracutDir, statePath, "boot-before", "", func() error { return nil }, nil); err != nil {
		t.Fatal(err)
	}
	contents := driverSwitchContents(request)
	if err := validateDriverSwitchFiles(driverSwitchPathsForRequest(modprobeDir, dracutDir, request), contents); err != nil {
		t.Fatalf("nouveau policy was not staged: %v", err)
	}
}

func TestReverseRealtekSwitchRemovesOnlyForwardPolicy(t *testing.T) {
	root := t.TempDir()
	modprobeDir, dracutDir := filepath.Join(root, "modprobe.d"), filepath.Join(root, "dracut.conf.d")
	forward := security.PackageRequest{SourceDriver: "rtw88_8821cu", TargetDriver: "8821cu"}
	paths, err := stageDriverSwitch(modprobeDir, dracutDir, forward)
	if err != nil {
		t.Fatal(err)
	}
	reverse := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811", SourceDriver: "8821cu", TargetDriver: "rtw88_8821cu", RemoveSource: true}
	statePath := filepath.Join(root, "state", "driver-switch.json")

	if _, err := applyDriverSwitch(context.Background(), successfulSwitchRunner{}, reverse, []string{"6.12"}, modprobeDir, dracutDir, statePath, "boot-before", "", func() error { return nil }, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("forward policy remains: %s", path)
		}
	}
}

func TestNVIDIABranchSwitchRequiresInstalledSourcePackage(t *testing.T) {
	request := security.PackageRequest{SourcePackage: "nvidia470"}
	if err := validateDriverSwitchSourcePackage(context.Background(), verificationRunner{result: runner.Result{Stdout: []byte("nvidia470-470.256.02_1\n")}}, request); err != nil {
		t.Fatal(err)
	}
	if err := validateDriverSwitchSourcePackage(context.Background(), verificationRunner{err: exitError(2)}, request); err == nil {
		t.Fatal("missing source branch was accepted")
	}
}

func TestNVIDIAReverseSwitchRequiresMesaDRI(t *testing.T) {
	request := security.PackageRequest{DriverBus: "PCI", SourceDriver: "nvidia", TargetDriver: "nouveau", RemoveSource: true}
	if err := validateDriverSwitchPrerequisites(context.Background(), verificationRunner{result: runner.Result{Stdout: []byte("mesa-dri-26.2.7_1\n")}}, request); err != nil {
		t.Fatal(err)
	}
	if err := validateDriverSwitchPrerequisites(context.Background(), verificationRunner{err: exitError(2)}, request); err == nil {
		t.Fatal("NVIDIA reverse switch accepted without mesa-dri")
	}
}

func TestArmDriverRecoveryCreatesOnlyExactServiceLink(t *testing.T) {
	root := t.TempDir()
	definition := filepath.Join(root, "etc", "sv", "sysentra-driver-recovery")
	enabled := filepath.Join(root, "etc", "runit", "runsvdir", "default", "sysentra-driver-recovery")
	if err := os.MkdirAll(definition, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(enabled), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := armDriverRecovery(definition, enabled); err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink(enabled)
	if err != nil || target != definition {
		t.Fatalf("target=%q err=%v", target, err)
	}
	if err := armDriverRecovery(definition, enabled); err != nil {
		t.Fatalf("exact existing link rejected: %v", err)
	}
}

func TestArmDriverRecoveryRefusesForeignEntry(t *testing.T) {
	root := t.TempDir()
	definition := filepath.Join(root, "definition")
	enabled := filepath.Join(root, "enabled", "sysentra-driver-recovery")
	if err := os.MkdirAll(definition, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(enabled), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(enabled, []byte("foreign"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := armDriverRecovery(definition, enabled); err == nil {
		t.Fatal("foreign recovery entry was replaced")
	}
}

func TestDisarmDriverRecoveryRemovesOnlyExactServiceLink(t *testing.T) {
	root := t.TempDir()
	definition := filepath.Join(root, "definition")
	enabled := filepath.Join(root, "enabled", "sysentra-driver-recovery")
	if err := os.MkdirAll(definition, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(enabled), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(definition, enabled); err != nil {
		t.Fatal(err)
	}
	if err := disarmDriverRecovery(definition, enabled); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(enabled); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery entry remains: %v", err)
	}
	if err := os.WriteFile(enabled, []byte("foreign"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := disarmDriverRecovery(definition, enabled); err == nil {
		t.Fatal("foreign recovery entry was removed")
	}
}

func TestFailedRecoveryArmingRollsBackStagedSwitch(t *testing.T) {
	root := t.TempDir()
	modprobeDir, dracutDir := filepath.Join(root, "modprobe.d"), filepath.Join(root, "dracut.conf.d")
	for _, path := range []string{modprobeDir, dracutDir} {
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	statePath := filepath.Join(root, "state", "driver-switch.json")
	request := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811", SourceDriver: "rtw88_8821cu", TargetDriver: "8821cu"}

	_, err := applyDriverSwitch(context.Background(), successfulSwitchRunner{}, request, []string{"6.12"}, modprobeDir, dracutDir, statePath, "boot-before", "", func() error { return errors.New("unavailable") }, nil)

	if err == nil || !strings.Contains(err.Error(), "arm early driver recovery") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state remains after rollback: %v", err)
	}
}

func TestReconcileDriverSwitchConfirmsTargetBinding(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, request := driverSwitchFixture(t, "8821cu")
	command := &reconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "confirmed" || command.dracutCalls != 0 {
		t.Fatalf("result=%q calls=%d err=%v", result, command.dracutCalls, err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state still exists: %v", err)
	}
	for _, path := range driverSwitchPaths(modprobeDir, dracutDir, request.TargetDriver) {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("policy removed after successful activation: %v", err)
		}
	}
}

func TestReconcileDriverSwitchRollsBackOriginalBinding(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, request := driverSwitchFixture(t, "rtw88_8821cu")
	command := &reconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "rolled-back" || command.dracutCalls != 1 {
		t.Fatalf("result=%q calls=%d err=%v", result, command.dracutCalls, err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state still exists: %v", err)
	}
	for _, path := range driverSwitchPaths(modprobeDir, dracutDir, request.TargetDriver) {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("policy still exists: %v", err)
		}
	}
}

func TestReconcileDriverSwitchRestoresRemovedPackagesAfterRestart(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, request := driverSwitchFixture(t, "rtw88_8821cu")
	rollbackRepository := filepath.Join(filepath.Dir(statePath), "sysentra-driver-rollback-test")
	if err := os.Mkdir(rollbackRepository, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	rollback := driverPackageRollback{repository: rollbackRepository, packages: []string{"rtl8821cu-dkms-5.12_1"}}
	if err := writeDriverSwitchState(statePath, request, "boot-before", "", rollback); err != nil {
		t.Fatal(err)
	}
	command := &packageRollbackReconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "rolled-back" {
		t.Fatalf("result=%q err=%v", result, err)
	}
	wantInstall := xbpsInstall + " --yes --repository " + rollbackRepository + " --force rtl8821cu-dkms-5.12_1"
	if len(command.calls) != 3 || command.calls[0] != wantInstall || command.calls[1] != xbpsQuery+" --property pkgver rtl8821cu-dkms" || !strings.HasPrefix(command.calls[2], dracut+" ") {
		t.Fatalf("calls = %#v", command.calls)
	}
	if _, err := os.Stat(rollbackRepository); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback repository remains: %v", err)
	}
}

func TestReconcileReverseDriverSwitchRestoresPackageAndPolicy(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, forward := driverSwitchFixture(t, "8821cu")
	for _, path := range driverSwitchPathsForRequest(modprobeDir, dracutDir, forward) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	repository := filepath.Join(filepath.Dir(statePath), "sysentra-driver-rollback-test")
	if err := os.Mkdir(repository, 0o700); err != nil {
		t.Fatal(err)
	}
	reverse := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811", SourceDriver: "8821cu", TargetDriver: "rtw88_8821cu", RemoveSource: true}
	if err := writeDriverSwitchState(statePath, reverse, "boot-before", "", driverPackageRollback{repository: repository, packages: []string{"rtl8821cu-dkms-5.12_1"}}); err != nil {
		t.Fatal(err)
	}
	command := &packageRollbackReconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "rolled-back" {
		t.Fatalf("result=%q err=%v", result, err)
	}
	for _, path := range driverSwitchPathsForRequest(modprobeDir, dracutDir, forward) {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("forward policy was not restored: %v", err)
		}
	}
}

func TestReconcileDriverSwitchDeletesRollbackRepositoryAfterSuccess(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, request := driverSwitchFixture(t, "8821cu")
	rollbackRepository := filepath.Join(filepath.Dir(statePath), "sysentra-driver-rollback-test")
	if err := os.Mkdir(rollbackRepository, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	rollback := driverPackageRollback{repository: rollbackRepository, packages: []string{"rtl8821cu-dkms-5.12_1"}}
	if err := writeDriverSwitchState(statePath, request, "boot-before", "", rollback); err != nil {
		t.Fatal(err)
	}

	result, err := reconcileDriverSwitch(context.Background(), &reconcileRunner{}, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "confirmed" {
		t.Fatalf("result=%q err=%v", result, err)
	}
	if _, err := os.Stat(rollbackRepository); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback repository remains: %v", err)
	}
}

func TestReconcileDriverSwitchWaitsForAbsentDevice(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, _ := driverSwitchFixture(t, "")
	command := &reconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "pending" || command.dracutCalls != 0 {
		t.Fatalf("result=%q calls=%d err=%v", result, command.dracutCalls, err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("pending state removed: %v", err)
	}
}

func TestReconcileDriverSwitchWaitsForUnboundDevice(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, _ := driverSwitchFixture(t, "")
	device := filepath.Join(root, "bus", "usb", "devices", "1-2")
	if err := os.MkdirAll(device, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"idVendor": "0bda\n", "idProduct": "c811\n"} {
		if err := os.WriteFile(filepath.Join(device, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	command := &reconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "pending" || command.dracutCalls != 0 {
		t.Fatalf("result=%q calls=%d err=%v", result, command.dracutCalls, err)
	}
}

func TestReconcileDriverSwitchWaitsForActualRestart(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, _ := driverSwitchFixture(t, "rtw88_8821cu")
	command := &reconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-before")

	if err != nil || result != "pending-restart" || command.dracutCalls != 0 {
		t.Fatalf("result=%q calls=%d err=%v", result, command.dracutCalls, err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("pending state removed: %v", err)
	}
}

func TestReconcileNVIDIASwitchConfirmsPCIBinding(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, _ := nvidiaDriverSwitchFixture(t, "nvidia")

	result, err := reconcileDriverSwitch(context.Background(), &reconcileRunner{}, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "confirmed" {
		t.Fatalf("result=%q err=%v", result, err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state still exists: %v", err)
	}
}

func TestReconcileNVIDIAReverseSwitchConfirmsNouveauBinding(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, forward := nvidiaDriverSwitchFixture(t, "nouveau")
	if err := removeDriverSwitchFiles(driverSwitchPathsForRequest(modprobeDir, dracutDir, forward), driverSwitchContents(forward)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	reverse := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"nvidia"}, DriverBus: "PCI", DriverID: "10DE:2684", SourceDriver: "nvidia", TargetDriver: "nouveau", RemoveSource: true}
	if _, err := stageDriverSwitch(modprobeDir, dracutDir, reverse); err != nil {
		t.Fatal(err)
	}
	if err := writeDriverSwitchState(statePath, reverse, "boot-before", ""); err != nil {
		t.Fatal(err)
	}

	result, err := reconcileDriverSwitch(context.Background(), &reconcileRunner{}, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "confirmed" {
		t.Fatalf("result=%q err=%v", result, err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state still exists: %v", err)
	}
}

func TestReconcileNVIDIASwitchRejectsWrongLoadedBranchVersion(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, request := nvidiaDriverSwitchFixture(t, "nvidia")
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := writeDriverSwitchState(statePath, request, "boot-before", "590.48.01"); err != nil {
		t.Fatal(err)
	}

	result, err := reconcileDriverSwitch(context.Background(), nvidiaVersionRunner{version: "470.256.02"}, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "rolled-back" {
		t.Fatalf("result=%q err=%v", result, err)
	}
}

func TestReconcileNVIDIASwitchRollsBackNouveauBinding(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, request := nvidiaDriverSwitchFixture(t, "nouveau")
	command := &reconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "rolled-back" || command.dracutCalls != 1 {
		t.Fatalf("result=%q calls=%d err=%v", result, command.dracutCalls, err)
	}
	for _, path := range driverSwitchPaths(modprobeDir, dracutDir, request.TargetDriver) {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("policy still exists: %s err=%v", path, err)
		}
	}
}

func TestReconcileNVIDIASwitchRollsBackUnboundPCIDevice(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, _ := nvidiaDriverSwitchFixture(t, "")
	command := &reconcileRunner{}

	result, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after")

	if err != nil || result != "rolled-back" || command.dracutCalls != 1 {
		t.Fatalf("result=%q calls=%d err=%v", result, command.dracutCalls, err)
	}
}

func TestReconcileDriverSwitchRefusesModifiedPolicy(t *testing.T) {
	root, statePath, modprobeDir, dracutDir, request := driverSwitchFixture(t, "rtw88_8821cu")
	if err := os.WriteFile(driverSwitchPaths(modprobeDir, dracutDir, request.TargetDriver)[0], []byte("# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	command := &reconcileRunner{}

	if _, err := reconcileDriverSwitch(context.Background(), command, root, statePath, modprobeDir, dracutDir, "boot-after"); err == nil || command.dracutCalls != 0 {
		t.Fatalf("modified policy accepted: calls=%d err=%v", command.dracutCalls, err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state removed after refusal: %v", err)
	}
}

func driverSwitchFixture(t *testing.T, boundDriver string) (string, string, string, string, security.PackageRequest) {
	t.Helper()
	root := t.TempDir()
	statePath := filepath.Join(root, "var", "lib", "sysentra", "driver-switch.json")
	modprobeDir := filepath.Join(root, "etc", "modprobe.d")
	dracutDir := filepath.Join(root, "etc", "dracut.conf.d")
	if err := os.Mkdir(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	request := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811", SourceDriver: "rtw88_8821cu", TargetDriver: "8821cu"}
	if _, err := stageDriverSwitch(modprobeDir, dracutDir, request); err != nil {
		t.Fatal(err)
	}
	if err := writeDriverSwitchState(statePath, request, "boot-before", ""); err != nil {
		t.Fatal(err)
	}
	if boundDriver != "" {
		device := filepath.Join(root, "bus", "usb", "devices", "1-2")
		intf := device + ":1.0"
		driver := filepath.Join(root, "bus", "usb", "drivers", boundDriver)
		for _, path := range []string{device, intf, driver} {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for name, value := range map[string]string{"idVendor": "0bda\n", "idProduct": "c811\n"} {
			if err := os.WriteFile(filepath.Join(device, name), []byte(value), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(driver, filepath.Join(intf, "driver")); err != nil {
			t.Fatal(err)
		}
	}
	return root, statePath, modprobeDir, dracutDir, request
}

func nvidiaDriverSwitchFixture(t *testing.T, boundDriver string) (string, string, string, string, security.PackageRequest) {
	t.Helper()
	root := t.TempDir()
	statePath := filepath.Join(root, "var", "lib", "sysentra", "driver-switch.json")
	modprobeDir := filepath.Join(root, "etc", "modprobe.d")
	dracutDir := filepath.Join(root, "etc", "dracut.conf.d")
	if err := os.Mkdir(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	request := security.PackageRequest{Version: security.APIVersion, RequestID: "request-1234", Operation: security.SwitchDriver, Packages: []string{"nvidia"}, DriverBus: "PCI", DriverID: "10DE:2684", SourceDriver: "nouveau", TargetDriver: "nvidia"}
	if _, err := stageDriverSwitch(modprobeDir, dracutDir, request); err != nil {
		t.Fatal(err)
	}
	if err := writeDriverSwitchState(statePath, request, "boot-before", ""); err != nil {
		t.Fatal(err)
	}
	device := filepath.Join(root, "bus", "pci", "devices", "0000:01:00.0")
	if err := os.MkdirAll(device, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"vendor": "0x10de\n", "device": "0x2684\n"} {
		if err := os.WriteFile(filepath.Join(device, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if boundDriver != "" {
		driver := filepath.Join(root, "bus", "pci", "drivers", boundDriver)
		if err := os.MkdirAll(driver, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(driver, filepath.Join(device, "driver")); err != nil {
			t.Fatal(err)
		}
	}
	return root, statePath, modprobeDir, dracutDir, request
}
