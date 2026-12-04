package security

import "testing"

func TestValidatePackageRequestAcceptsFiniteOperation(t *testing.T) {
	request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: Install, Packages: []string{"firefox", "linux6.12-headers"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePackageRequestAcceptsRecursivePurge(t *testing.T) {
	request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: Purge, Packages: []string{"firefox"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePackageRequestAcceptsDriverRemoval(t *testing.T) {
	request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: RemoveDriver, Packages: []string{"rtl8821cu-dkms"}, DriverModules: []string{"8821cu"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePackageRequestAcceptsDriverInstallEvidence(t *testing.T) {
	request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: Install, Packages: []string{"rtl8821cu-dkms"}, DriverModules: []string{"8821cu"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request.Packages = append(request.Packages, "unrelated")
	if err := request.Validate(); err == nil {
		t.Fatal("driver install accepted mismatched package and module evidence")
	}
}

func TestValidatePackageRequestAcceptsExactDriverSwitch(t *testing.T) {
	request := PackageRequest{
		Version: APIVersion, RequestID: "request-1234", Operation: SwitchDriver,
		Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811",
		SourceDriver: "rtw88_8821cu", TargetDriver: "8821cu",
	}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request.DriverID = "0BDA:C811;reboot"
	if err := request.Validate(); err == nil {
		t.Fatal("driver switch accepted invalid hardware ID")
	}
}

func TestValidatePackageRequestAcceptsExactPCIDriverSwitch(t *testing.T) {
	request := PackageRequest{
		Version: APIVersion, RequestID: "request-1234", Operation: SwitchDriver,
		Packages: []string{"nvidia"}, DriverBus: "PCI", DriverID: "10DE:2684",
		SourceDriver: "nouveau", TargetDriver: "nvidia",
	}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePackageRequestAcceptsNVIDIABranchSwitch(t *testing.T) {
	request := PackageRequest{
		Version: APIVersion, RequestID: "request-1234", Operation: SwitchDriver,
		Packages: []string{"nvidia"}, SourcePackage: "nvidia470", DriverBus: "PCI", DriverID: "10DE:2684",
		SourceDriver: "nvidia", TargetDriver: "nvidia",
	}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePackageRequestAcceptsDriverRemovalSwitch(t *testing.T) {
	request := PackageRequest{
		Version: APIVersion, RequestID: "request-1234", Operation: SwitchDriver,
		Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811",
		SourceDriver: "8821cu", TargetDriver: "rtw88_8821cu", RemoveSource: true,
	}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePackageRequestRejectsIncompleteDriverSwitch(t *testing.T) {
	base := PackageRequest{
		Version: APIVersion, RequestID: "request-1234", Operation: SwitchDriver,
		Packages: []string{"rtl8821cu-dkms"}, DriverBus: "USB", DriverID: "0BDA:C811",
		SourceDriver: "rtw88_8821cu", TargetDriver: "8821cu",
	}
	requests := []PackageRequest{base, base, base, base}
	requests[0].Packages = append(requests[0].Packages, "unrelated")
	requests[1].SourceDriver = ""
	requests[2].TargetDriver = requests[2].SourceDriver
	requests[3].DriverBus = "Thunderbolt"
	for _, request := range requests {
		if err := request.Validate(); err == nil {
			t.Fatalf("accepted invalid driver switch: %#v", request)
		}
	}
}

func TestValidatePackageRequestAcceptsReconfigure(t *testing.T) {
	request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: Reconfigure, Packages: []string{"linux7.3"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePackageRequestRejectsUntrustedShapes(t *testing.T) {
	tests := []PackageRequest{
		{Version: 99, RequestID: "request-1234", Operation: Install, Packages: []string{"firefox"}},
		{Version: APIVersion, RequestID: "bad", Operation: Install, Packages: []string{"firefox"}},
		{Version: APIVersion, RequestID: "request-1234", Operation: Operation("shell"), Packages: []string{"firefox"}},
		{Version: APIVersion, RequestID: "request-1234", Operation: Install, Packages: []string{"firefox;reboot"}},
		{Version: APIVersion, RequestID: "request-1234", Operation: Install},
		{Version: APIVersion, RequestID: "request-1234", Operation: Install, Packages: []string{"firefox", "firefox"}},
	}
	for _, request := range tests {
		if err := request.Validate(); err == nil {
			t.Fatalf("accepted invalid request: %#v", request)
		}
	}
}

func TestValidateSystemUpgradeRequiresNoPackageArguments(t *testing.T) {
	valid := PackageRequest{Version: APIVersion, RequestID: "upgrade-1234", Operation: SystemUpgrade}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	valid.Packages = []string{"firefox"}
	if err := valid.Validate(); err == nil {
		t.Fatal("system upgrade accepted package arguments")
	}
}

func TestValidateDatabaseSyncRequiresNoPackageArguments(t *testing.T) {
	request := PackageRequest{Version: APIVersion, RequestID: "sync-db-1234", Operation: SyncDatabase}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request.Packages = []string{"firefox"}
	if err := request.Validate(); err == nil {
		t.Fatal("database sync accepted package arguments")
	}
}

func TestValidateMaintenanceOperationShapes(t *testing.T) {
	for _, operation := range []Operation{RemoveOrphans, CleanCache, VerifyDatabase, ReconfigureAll} {
		request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: operation}
		if err := request.Validate(); err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
		request.Packages = []string{"firefox"}
		if err := request.Validate(); err == nil {
			t.Fatalf("%s accepted package arguments", operation)
		}
	}
	request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: ForceRemove, Packages: []string{"firefox"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request = PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: PurgeKernels, Packages: []string{"6.12.10_1"}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateDowngradeRequiresOnePackageAndTargetVersion(t *testing.T) {
	request := PackageRequest{Version: APIVersion, RequestID: "request-1234", Operation: Downgrade, Packages: []string{"firefox"}, TargetVersion: "130.0_1"}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request.TargetVersion = ""
	if err := request.Validate(); err == nil {
		t.Fatal("downgrade without target version was accepted")
	}
}
