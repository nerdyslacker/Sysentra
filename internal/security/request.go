package security

import (
	"errors"
	"fmt"
	"regexp"
)

const (
	APIVersion       = 1
	HelperAPIVersion = 30
)

type Operation string

const (
	Install        Operation = "install"
	Remove         Operation = "remove"
	Purge          Operation = "purge"
	RemoveDriver   Operation = "remove-driver"
	SwitchDriver   Operation = "switch-driver"
	Reinstall      Operation = "reinstall"
	Reconfigure    Operation = "reconfigure"
	Update         Operation = "update"
	Downgrade      Operation = "downgrade"
	SystemUpgrade  Operation = "system-upgrade"
	SyncDatabase   Operation = "sync-database"
	Hold           Operation = "hold"
	Unhold         Operation = "unhold"
	RepoLock       Operation = "repo-lock"
	RepoUnlock     Operation = "repo-unlock"
	RemoveOrphans  Operation = "remove-orphans"
	ForceRemove    Operation = "force-remove"
	CleanCache     Operation = "clean-cache"
	VerifyDatabase Operation = "verify-database"
	ReconfigureAll Operation = "reconfigure-all"
	PurgeKernels   Operation = "purge-kernels"
)

var (
	requestIDPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{7,63}$`)
	packagePattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+_.-]{0,127}$`)
	modulePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	hardwareIDPattern = regexp.MustCompile(`^[0-9A-F]{4}:[0-9A-F]{4}$`)
)

type PackageRequest struct {
	Version       int       `json:"version"`
	RequestID     string    `json:"requestId"`
	Operation     Operation `json:"operation"`
	Packages      []string  `json:"packages"`
	TargetVersion string    `json:"targetVersion,omitempty"`
	DriverModules []string  `json:"driverModules,omitempty"`
	DriverBus     string    `json:"driverBus,omitempty"`
	DriverID      string    `json:"driverId,omitempty"`
	SourceDriver  string    `json:"sourceDriver,omitempty"`
	TargetDriver  string    `json:"targetDriver,omitempty"`
	SourcePackage string    `json:"sourcePackage,omitempty"`
	RemoveSource  bool      `json:"removeSource,omitempty"`
}

func (r PackageRequest) Validate() error {
	if r.Version != APIVersion {
		return fmt.Errorf("unsupported API version %d", r.Version)
	}
	if !requestIDPattern.MatchString(r.RequestID) {
		return errors.New("invalid request ID")
	}
	if !validOperation(r.Operation) {
		return errors.New("unsupported package operation")
	}
	if r.Operation == SystemUpgrade || r.Operation == SyncDatabase || r.Operation == RemoveOrphans || r.Operation == CleanCache || r.Operation == VerifyDatabase || r.Operation == ReconfigureAll {
		if len(r.Packages) != 0 {
			return fmt.Errorf("%s does not accept package names", r.Operation)
		}
		return nil
	}
	if r.Operation == Downgrade && (len(r.Packages) != 1 || !packagePattern.MatchString(r.TargetVersion)) {
		return errors.New("downgrade requires one package and a valid target version")
	}
	if r.Operation != Downgrade && r.TargetVersion != "" {
		return errors.New("target version is only valid for downgrade")
	}
	if r.Operation == SwitchDriver {
		branchSwitch := len(r.Packages) == 1 && r.SourcePackage != "" && packagePattern.MatchString(r.SourcePackage) && r.SourcePackage != r.Packages[0]
		if len(r.Packages) != 1 || (r.DriverBus != "USB" && r.DriverBus != "PCI") || !hardwareIDPattern.MatchString(r.DriverID) || !modulePattern.MatchString(r.SourceDriver) || !modulePattern.MatchString(r.TargetDriver) || (r.SourceDriver == r.TargetDriver && !branchSwitch) || len(r.DriverModules) != 0 {
			return errors.New("driver switch requires one package and an exact USB or PCI source and target")
		}
	} else if r.DriverBus != "" || r.DriverID != "" || r.SourceDriver != "" || r.TargetDriver != "" || r.SourcePackage != "" || r.RemoveSource {
		return errors.New("driver hardware fields are only valid for driver switching")
	}
	if r.Operation == RemoveDriver || len(r.DriverModules) != 0 {
		if r.Operation != RemoveDriver && r.Operation != Install && r.Operation != Update {
			return errors.New("driver modules are only valid for driver installation, update, or removal")
		}
		if len(r.DriverModules) != len(r.Packages) {
			return errors.New("driver transaction requires one module for each package")
		}
		for _, module := range r.DriverModules {
			if !modulePattern.MatchString(module) {
				return fmt.Errorf("invalid driver module %q", module)
			}
		}
	}
	if len(r.Packages) == 0 || len(r.Packages) > 128 {
		return errors.New("package operation requires 1 to 128 packages")
	}
	seen := make(map[string]bool, len(r.Packages))
	for _, name := range r.Packages {
		if !packagePattern.MatchString(name) || seen[name] {
			return fmt.Errorf("invalid or duplicate package %q", name)
		}
		seen[name] = true
	}
	return nil
}

func validOperation(operation Operation) bool {
	switch operation {
	case Install, Remove, Purge, RemoveDriver, SwitchDriver, Reinstall, Reconfigure, Update, Downgrade, SystemUpgrade, SyncDatabase, Hold, Unhold, RepoLock, RepoUnlock, RemoveOrphans, ForceRemove, CleanCache, VerifyDatabase, ReconfigureAll, PurgeKernels:
		return true
	default:
		return false
	}
}
