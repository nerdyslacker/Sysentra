package drivers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sysentra/internal/runner"
)

type evidenceRunner map[string]runner.Result

func (r evidenceRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	result, ok := r[strings.Join(append([]string{name}, args...), " ")]
	if !ok {
		return runner.Result{}, errors.New("not found")
	}
	return result, nil
}

func TestRecommendationsRequireExactIDAndEnabledVoidPackage(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtl8821cu\trtl8821cu-dkms\tRealtek RTL8821CU USB Wi-Fi driver\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -R -p pkgver rtl8821cu-dkms": {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Driver: "", Category: "Wi-Fi"}, {Bus: "USB", ID: "0BDA:FFFF", Category: "Wi-Fi"}}
	enrichRecommendations(context.Background(), command, rules, devices)
	if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != "rtl8821cu-dkms" || !devices[0].Candidates[0].Available || !devices[0].Candidates[0].CanInstall || devices[0].Candidates[0].Evidence != "Exact USB ID 0BDA:C811; package found in an enabled XBPS repository" {
		t.Fatalf("candidate = %#v", devices[0].Candidates)
	}
	if len(devices[1].Candidates) != 0 {
		t.Fatalf("unmatched device candidates = %#v", devices[1].Candidates)
	}
}

func TestDuplicateHardwareAliasesPreferBoundModule(t *testing.T) {
	rules, err := parseRules("USB\t13B1:0043\trtw88_8822bu\tlinux-firmware-network\tRealtek RTL8822BU USB Wi-Fi\nUSB\t13B1:0043\trtw88_8822cu\tlinux-firmware-network\tRealtek RTL8822CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{"xbps-query -R -p pkgver linux-firmware-network": {Stdout: []byte("linux-firmware-network-20260810_1\n")}}
	devices := []Device{{Bus: "USB", ID: "13B1:0043", Driver: "rtw88_8822cu", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Module != "rtw88_8822cu" || devices[0].Candidates[0].Reason != "" {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestDefaultRulesRecommendSDIOEthernetAndBluetoothFirmware(t *testing.T) {
	rules, err := parseRules(defaultRules)
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -R -p pkgver linux-firmware-broadcom": {Stdout: []byte("linux-firmware-broadcom-20260810_1\n")},
		"xbps-query -R -p pkgver linux-firmware-network":  {Stdout: []byte("linux-firmware-network-20260810_1\n")},
	}
	devices := []Device{
		{Bus: "SDIO", ID: "02D0:A9A6", Category: "Wi-Fi"},
		{Bus: "PCI", ID: "10EC:8168", Category: "Ethernet"},
		{Bus: "USB", ID: "8087:0A5A", Category: "Bluetooth"},
	}

	enrichRecommendations(context.Background(), command, rules, devices)

	wanted := []string{"linux-firmware-broadcom", "linux-firmware-network", "linux-firmware-network"}
	for index := range devices {
		if len(devices[index].Candidates) != 1 || devices[index].Candidates[0].Package != wanted[index] || !devices[index].Candidates[0].CanInstall {
			t.Fatalf("device %d candidates = %#v", index, devices[index].Candidates)
		}
	}
}

func TestActiveDriverPackageCannotBeRemoved(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtl8821cu\trtl8821cu-dkms\tRealtek RTL8821CU USB Wi-Fi driver\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -p pkgver rtl8821cu-dkms":    {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
		"xbps-query -R -p pkgver rtl8821cu-dkms": {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Driver: "rtl8821cu", Category: "Wi-Fi"}}
	enrichRecommendations(context.Background(), command, rules, devices)
	candidate := devices[0].Candidates[0]
	if !candidate.Installed || !candidate.Active || candidate.CanInstall || candidate.CanRemove {
		t.Fatalf("candidate = %#v", candidate)
	}
}

func TestLoadedUnboundDriverPackageCannotBeRemoved(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\t8821cu\trtl8821cu-dkms\tRealtek RTL8821CU USB Wi-Fi driver\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"lsmod":                                  {Stdout: []byte("Module Size Used by\n8821cu 123 0\n")},
		"xbps-query -p pkgver rtl8821cu-dkms":    {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
		"xbps-query -R -p pkgver rtl8821cu-dkms": {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	candidate := devices[0].Candidates[0]
	if !candidate.Active || candidate.CanRemove {
		t.Fatalf("candidate = %#v", candidate)
	}
}

func TestSharedFirmwarePackageCannotBeRemovedWhenDeviceIsUnbound(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtw88_8821cu\tlinux-firmware-network\tRealtek RTL8821CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -p pkgver linux-firmware-network":    {Stdout: []byte("linux-firmware-network-20260101_1\n")},
		"xbps-query -R -p pkgver linux-firmware-network": {Stdout: []byte("linux-firmware-network-20260101_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].CanRemove {
		t.Fatalf("candidate = %#v", devices[0].Candidates)
	}
}

func TestDoesNotOfferUnmodelledDriverSwitch(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\t8821cu\trtl8821cu-dkms\tRealtek RTL8821CU USB Wi-Fi driver\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{"xbps-query -R -p pkgver rtl8821cu-dkms": {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")}}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Driver: "rtw88_8821cu", Category: "Wi-Fi"}}
	enrichRecommendations(context.Background(), command, rules, devices)
	if devices[0].Candidates[0].CanInstall || devices[0].Candidates[0].Reason == "" {
		t.Fatalf("candidate = %#v", devices[0].Candidates[0])
	}
}

func TestRecommendsVerifiedVoidDKMSAlternativeForUnboundDevice(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtw88_8821cu\tlinux-firmware-network\tRealtek RTL8821CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -R -p pkgver linux-firmware-network": {Stdout: []byte("linux-firmware-network-20260101_1\n")},
		"xbps-query -R -p pkgver rtl8821cu-dkms":         {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	if len(devices[0].Candidates) != 2 {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
	candidate := devices[0].Candidates[1]
	if candidate.Package != "rtl8821cu-dkms" || candidate.Module != "8821cu" || !candidate.CanInstall || candidate.Reason != "" {
		t.Fatalf("DKMS candidate = %#v", candidate)
	}
}

func TestRecommendsDKMSAlternativeWithoutBaseFirmwarePackage(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtw88_8821cu\tlinux-firmware-network\tRealtek RTL8821CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -R -p pkgver rtl8821cu-dkms": {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != "rtl8821cu-dkms" || !devices[0].Candidates[0].CanInstall {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestRequiresSwitchTransactionWhileAnotherDriverIsActive(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtw88_8821cu\tlinux-firmware-network\tRealtek RTL8821CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -R -p pkgver linux-firmware-network": {Stdout: []byte("linux-firmware-network-20260101_1\n")},
		"xbps-query -R -p pkgver rtl8821cu-dkms":         {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Driver: "rtw88_8821cu", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	candidate := devices[0].Candidates[1]
	if candidate.CanInstall || !candidate.CanSwitch || candidate.SourceModule != "rtw88_8821cu" || candidate.Reason != "" {
		t.Fatalf("DKMS candidate = %#v", candidate)
	}
}

func TestOffersOnlyExplicitlyModelledDriverSwitch(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtw88_8821cu\tlinux-firmware-network\tRealtek RTL8821CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -R -p pkgver linux-firmware-network": {Stdout: []byte("linux-firmware-network-20260101_1\n")},
		"xbps-query -R -p pkgver rtl8821cu-dkms":         {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Driver: "rtw88_8821cu", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	candidate := devices[0].Candidates[1]
	if !candidate.CanSwitch || candidate.SourceModule != "rtw88_8821cu" || candidate.CanInstall {
		t.Fatalf("candidate = %#v", candidate)
	}
	if !SupportedSwitch("USB", "0BDA:C811", "rtw88_8821cu", "8821cu", "rtl8821cu-dkms") {
		t.Fatal("known exact transition was rejected")
	}
	if SupportedSwitch("USB", "0BDA:C811", "rtw88_8821cu", "evil", "rtl8821cu-dkms") {
		t.Fatal("unmodelled transition was accepted")
	}
}

func TestOffersReverseSwitchFromInstalledDKMSToInTreeDriver(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtw88_8821cu\tlinux-firmware-network\tRealtek RTL8821CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{
		"xbps-query -p pkgver rtl8821cu-dkms":    {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
		"xbps-query -R -p pkgver rtl8821cu-dkms": {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Driver: "8821cu", Category: "Wi-Fi"}}

	enrichRecommendations(context.Background(), command, rules, devices)

	var reverse *Candidate
	for index := range devices[0].Candidates {
		if devices[0].Candidates[index].RemoveSource {
			reverse = &devices[0].Candidates[index]
		}
	}
	if reverse == nil || !reverse.CanSwitch || reverse.SourceModule != "8821cu" || reverse.Module != "rtw88_8821cu" || reverse.Package != "rtl8821cu-dkms" {
		t.Fatalf("reverse candidate = %#v", reverse)
	}
}

func TestReportsExactStagedDriverSwitchAsPending(t *testing.T) {
	rules, err := parseRules("USB\t0BDA:C811\trtw88_8821cu\tlinux-firmware-network\tRealtek RTL8821CU USB Wi-Fi\n")
	if err != nil {
		t.Fatal(err)
	}
	command := evidenceRunner{"xbps-query -R -p pkgver rtl8821cu-dkms": {Stdout: []byte("rtl8821cu-dkms-20210916+1_1\n")}}
	root := t.TempDir()
	modprobeDir, dracutDir := filepath.Join(root, "modprobe.d"), filepath.Join(root, "dracut.conf.d")
	for _, path := range []string{modprobeDir, dracutDir} {
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	name := "90-sysentra-driver-8821cu.conf"
	if err := os.WriteFile(filepath.Join(modprobeDir, name), []byte("# Managed by Sysentra.\nblacklist rtw88_8821cu\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dracutDir, name), []byte("# Managed by Sysentra.\nforce_drivers+=\" 8821cu \"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Driver: "rtw88_8821cu", Category: "Wi-Fi"}}

	enrichRecommendationsAt(context.Background(), command, rules, devices, modprobeDir, dracutDir)

	candidate := devices[0].Candidates[0]
	if !candidate.SwitchPending || candidate.CanSwitch || candidate.Reason != "Switch staged; restart required" {
		t.Fatalf("candidate = %#v", candidate)
	}
}

func TestAddsVoidFirmwareForDetectedGPUVendor(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -R -p pkgver linux-firmware-nvidia": {Stdout: []byte("linux-firmware-nvidia-20260810_1\n")},
	}
	devices := []Device{{Bus: "PCI", ID: "10DE:2684", Category: "Video", Name: "NVIDIA graphics", Driver: "nouveau"}}

	enrichVendorFirmware(context.Background(), command, devices)
	if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != "linux-firmware-nvidia" || !devices[0].Candidates[0].CanInstall || devices[0].Candidates[0].CanRemove || devices[0].Candidates[0].Module != "" || devices[0].Candidates[0].Reason != "" {
		t.Fatalf("candidate = %#v", devices[0].Candidates)
	}
}

func TestAddsExactNVIDIACompatibleVoidDriver(t *testing.T) {
	tests := []struct {
		id, packageName string
		canSwitch       bool
	}{
		{"10DE:2684", "nvidia", true},
		{"10DE:1B80", "nvidia580", true},
		{"10DE:1180", "nvidia470", true},
		{"10DE:0DE1", "nvidia390", true},
	}
	for _, test := range tests {
		t.Run(test.packageName, func(t *testing.T) {
			command := evidenceRunner{"xbps-query -R -p pkgver " + test.packageName: {Stdout: []byte(test.packageName + "-1_1\n")}}
			devices := []Device{{Bus: "PCI", ID: test.id, Category: "Video", Driver: "nouveau"}}

			enrichNVIDIACompatibility(context.Background(), command, devices)

			if len(devices[0].Candidates) != 1 {
				t.Fatalf("candidates = %#v", devices[0].Candidates)
			}
			candidate := devices[0].Candidates[0]
			if candidate.Package != test.packageName || candidate.CanInstall || candidate.CanSwitch != test.canSwitch || (test.canSwitch && candidate.SourceModule != "nouveau") || (test.canSwitch && candidate.Reason != "") || (!test.canSwitch && candidate.Reason == "") || !strings.Contains(candidate.Evidence, "NVIDIA supported-gpus") {
				t.Fatalf("candidate = %#v", candidate)
			}
		})
	}
}

func TestNVIDIARecommendationIdentifiesInstalledAlternativeBranch(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -R -p pkgver nvidia": {Stdout: []byte("nvidia-590.48.01_1\n")},
		"xbps-query -p pkgver nvidia470": {Stdout: []byte("nvidia470-470.256.02_1\n")},
	}
	devices := []Device{{Bus: "PCI", ID: "10DE:2684", Category: "Video", Driver: "nvidia"}}

	enrichNVIDIACompatibility(context.Background(), command, devices)

	if len(devices[0].Candidates) != 2 || devices[0].Candidates[0].SourcePackage != "nvidia470" || !devices[0].Candidates[0].CanSwitch || devices[0].Candidates[0].SourceModule != "nvidia" {
		t.Fatalf("candidate = %#v", devices[0].Candidates)
	}
}

func TestOffersInstalledNVIDIABranchSwitchToNouveau(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -p pkgver nvidia":      {Stdout: []byte("nvidia-590.48.01_1\n")},
		"xbps-query -R -p pkgver nvidia":   {Stdout: []byte("nvidia-590.48.01_1\n")},
		"xbps-query -p pkgver mesa-dri":    {Stdout: []byte("mesa-dri-26.2.7_1\n")},
		"xbps-query -R -p pkgver mesa-dri": {Stdout: []byte("mesa-dri-26.2.7_1\n")},
	}
	devices := []Device{{Bus: "PCI", ID: "10DE:2684", Category: "Video", Driver: "nvidia"}}

	enrichNVIDIACompatibility(context.Background(), command, devices)

	if len(devices[0].Candidates) != 3 {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
	reverse := devices[0].Candidates[2]
	if !reverse.CanSwitch || !reverse.RemoveSource || reverse.Package != "nvidia" || reverse.SourceModule != "nvidia" || reverse.Module != "nouveau" {
		t.Fatalf("reverse candidate = %#v", reverse)
	}
}

func TestNVIDIAReverseSwitchRequiresMesaUserspace(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -p pkgver nvidia":      {Stdout: []byte("nvidia-590.48.01_1\n")},
		"xbps-query -R -p pkgver nvidia":   {Stdout: []byte("nvidia-590.48.01_1\n")},
		"xbps-query -R -p pkgver mesa-dri": {Stdout: []byte("mesa-dri-26.2.7_1\n")},
	}
	devices := []Device{{Bus: "PCI", ID: "10DE:2684", Category: "Video", Driver: "nvidia"}}

	enrichNVIDIACompatibility(context.Background(), command, devices)

	if len(devices[0].Candidates) != 3 || !devices[0].Candidates[1].CanInstall || devices[0].Candidates[2].CanSwitch || devices[0].Candidates[2].Reason == "" {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestSupportsExactNVIDIANouveauSwitches(t *testing.T) {
	for _, request := range [][5]string{
		{"PCI", "10DE:2684", "nouveau", "nvidia", "nvidia"},
		{"PCI", "10DE:1B80", "nouveau", "nvidia", "nvidia580"},
		{"PCI", "10DE:1180", "nouveau", "nvidia", "nvidia470"},
		{"PCI", "10DE:0DE1", "nouveau", "nvidia", "nvidia390"},
		{"PCI", "10DE:2684", "nvidia", "nouveau", "nvidia"},
		{"PCI", "10DE:1B80", "nvidia", "nouveau", "nvidia580"},
	} {
		if !SupportedSwitch(request[0], request[1], request[2], request[3], request[4]) {
			t.Fatalf("supported NVIDIA switch rejected: %#v", request)
		}
	}
	for _, request := range [][5]string{
		{"PCI", "10DE:FFFF", "nouveau", "nvidia", "nvidia"},
		{"PCI", "10DE:2684", "nouveau", "nvidia", "nvidia580"},
		{"PCI", "10DE:1B80", "nouveau", "nvidia", "nvidia470"},
		{"PCI", "10DE:2684", "i915", "nvidia", "nvidia"},
		{"USB", "10DE:2684", "nouveau", "nvidia", "nvidia"},
	} {
		if SupportedSwitch(request[0], request[1], request[2], request[3], request[4]) {
			t.Fatalf("unsupported NVIDIA switch accepted: %#v", request)
		}
	}
}

func TestDoesNotGuessNVIDIADriverForUnknownGPU(t *testing.T) {
	command := evidenceRunner{"xbps-query -R -p pkgver nvidia": {Stdout: []byte("nvidia-1_1\n")}}
	devices := []Device{{Bus: "PCI", ID: "10DE:FFFF", Category: "Video", Driver: "nouveau"}}

	enrichNVIDIACompatibility(context.Background(), command, devices)

	if len(devices[0].Candidates) != 0 {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestAddsVoidFirmwareForDetectedWiFiVendor(t *testing.T) {
	tests := []struct {
		id, packageName string
	}{
		{"02D0:A9A6", "linux-firmware-broadcom"},
		{"0A5C:BD27", "linux-firmware-broadcom"},
		{"14C3:7922", "linux-firmware-network"},
		{"0E8D:7961", "linux-firmware-network"},
		{"168C:003E", "linux-firmware-network"},
		{"17CB:1103", "linux-firmware-network"},
		{"0CF3:9271", "linux-firmware-network"},
	}
	for _, test := range tests {
		t.Run(test.id, func(t *testing.T) {
			command := evidenceRunner{"xbps-query -R -p pkgver " + test.packageName: {Stdout: []byte(test.packageName + "-20260810_1\n")}}
			devices := []Device{{Bus: "PCI", ID: test.id, Category: "Wi-Fi"}}

			enrichVendorFirmware(context.Background(), command, devices)

			if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != test.packageName || !devices[0].Candidates[0].CanInstall || devices[0].Candidates[0].CanRemove {
				t.Fatalf("candidate = %#v", devices[0].Candidates)
			}
		})
	}
}

func TestAddsVoidFirmwareForDetectedBluetoothVendor(t *testing.T) {
	tests := []struct {
		id, packageName string
	}{
		{"8087:0AAA", "linux-firmware-network"},
		{"0BDA:8771", "linux-firmware-network"},
		{"0E8D:0608", "linux-firmware-network"},
		{"0CF3:E300", "linux-firmware-network"},
		{"0A5C:21E8", "linux-firmware-broadcom"},
	}
	for _, test := range tests {
		t.Run(test.id, func(t *testing.T) {
			command := evidenceRunner{"xbps-query -R -p pkgver " + test.packageName: {Stdout: []byte(test.packageName + "-20260810_1\n")}}
			devices := []Device{{Bus: "USB", ID: test.id, Category: "Bluetooth", Driver: "btusb"}}

			enrichVendorFirmware(context.Background(), command, devices)

			if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != test.packageName || !devices[0].Candidates[0].CanInstall || devices[0].Candidates[0].CanRemove {
				t.Fatalf("candidate = %#v", devices[0].Candidates)
			}
		})
	}
}

func TestDoesNotGuessFirmwareForUnknownBluetoothVendor(t *testing.T) {
	command := evidenceRunner{"xbps-query -R -p pkgver linux-firmware-network": {Stdout: []byte("linux-firmware-network-20260810_1\n")}}
	devices := []Device{{Bus: "USB", ID: "FFFF:0001", Category: "Bluetooth", Driver: "btusb"}}

	enrichVendorFirmware(context.Background(), command, devices)

	if len(devices[0].Candidates) != 0 {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestAddsSOFFirmwareForBoundAudioDriver(t *testing.T) {
	command := evidenceRunner{"xbps-query -R -p pkgver sof-firmware": {Stdout: []byte("sof-firmware-2025.12.2_1\n")}}
	devices := []Device{{Bus: "PCI", ID: "8086:51CA", Category: "Audio", Driver: "snd_sof_pci_intel_tgl"}}

	enrichVendorFirmware(context.Background(), command, devices)

	if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != "sof-firmware" || !devices[0].Candidates[0].CanInstall || devices[0].Candidates[0].CanRemove || !strings.Contains(devices[0].Candidates[0].Evidence, "snd_sof") {
		t.Fatalf("candidate = %#v", devices[0].Candidates)
	}
}

func TestDoesNotGuessFirmwareForGenericAudioDriver(t *testing.T) {
	command := evidenceRunner{"xbps-query -R -p pkgver sof-firmware": {Stdout: []byte("sof-firmware-2025.12.2_1\n")}}
	devices := []Device{{Bus: "PCI", ID: "8086:2668", Category: "Audio", Driver: "snd_hda_intel"}}

	enrichVendorFirmware(context.Background(), command, devices)

	if len(devices[0].Candidates) != 0 {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestVendorFirmwareDoesNotDuplicateExactRecommendation(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -R -p pkgver linux-firmware-network": {Stdout: []byte("linux-firmware-network-20260810_1\n")},
	}
	devices := []Device{{Bus: "USB", ID: "0BDA:C811", Category: "Wi-Fi", Candidates: []Candidate{{Package: "linux-firmware-network"}}}}

	enrichVendorFirmware(context.Background(), command, devices)

	if len(devices[0].Candidates) != 1 {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestAddsRepositoryVerifiedPrinterAndScannerSupport(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -R -p pkgver cups":         {Stdout: []byte("cups-2.4.20_1\n")},
		"xbps-query -R -p pkgver cups-filters": {Stdout: []byte("cups-filters-2.0.1_1\n")},
		"xbps-query -R -p pkgver sane":         {Stdout: []byte("sane-1.4.0_1\n")},
	}
	devices := []Device{
		{Bus: "USB", ID: "04F9:0001", Category: "Printers", Evidence: "USB sysfs device and interface binding"},
		{Bus: "USB", ID: "04B8:0123", Category: "Scanners", Evidence: "USB device description"},
	}

	enrichPeripheralSupport(context.Background(), command, devices)

	if len(devices[0].Candidates) != 2 || devices[0].Candidates[0].Package != "cups" || devices[0].Candidates[1].Package != "cups-filters" {
		t.Fatalf("printer candidates = %#v", devices[0].Candidates)
	}
	if len(devices[1].Candidates) != 1 || devices[1].Candidates[0].Package != "sane" {
		t.Fatalf("scanner candidates = %#v", devices[1].Candidates)
	}
	for _, device := range devices {
		for _, candidate := range device.Candidates {
			if !candidate.CanInstall || candidate.CanRemove || candidate.Module != "" {
				t.Fatalf("candidate = %#v", candidate)
			}
		}
	}
}

func TestAddsRepositoryVerifiedVendorPrinterSupport(t *testing.T) {
	tests := []struct{ name, packageName string }{
		{"HP LaserJet Pro", "hplip"},
		{"EPSON L3150", "epson-inkjet-printer-escpr"},
		{"Canon PIXMA G3410", "cnijfilter2"},
	}
	for _, test := range tests {
		t.Run(test.packageName, func(t *testing.T) {
			command := evidenceRunner{
				"xbps-query -R -p pkgver " + test.packageName: {Stdout: []byte(test.packageName + "-1_1\n")},
			}
			devices := []Device{{Bus: "Network", ID: "printer.local:631", Category: "Printers", Name: test.name}}

			enrichPeripheralSupport(context.Background(), command, devices)

			if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != test.packageName || !devices[0].Candidates[0].CanInstall || !strings.Contains(devices[0].Candidates[0].Evidence, test.name) {
				t.Fatalf("candidates = %#v", devices[0].Candidates)
			}
		})
	}
}

func TestIdentifiesUSBPrinterVendorWithoutVendorName(t *testing.T) {
	tests := []struct{ id, packageName string }{
		{"03F0:1234", "hplip"},
		{"04B8:1234", "epson-inkjet-printer-escpr"},
		{"04A9:1234", "cnijfilter2"},
	}
	for _, test := range tests {
		t.Run(test.packageName, func(t *testing.T) {
			command := evidenceRunner{
				"xbps-query -R -p pkgver " + test.packageName: {Stdout: []byte(test.packageName + "-1_1\n")},
			}
			devices := []Device{{Bus: "USB", ID: test.id, Category: "Printers", Name: "USB Printer"}}

			enrichPeripheralSupport(context.Background(), command, devices)

			if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != test.packageName {
				t.Fatalf("candidates = %#v", devices[0].Candidates)
			}
		})
	}
}

func TestDoesNotGuessVendorPrinterPackage(t *testing.T) {
	command := evidenceRunner{"xbps-query -R -p pkgver hplip": {Stdout: []byte("hplip-1_1\n")}}
	devices := []Device{{Bus: "Network", ID: "printer.local:631", Category: "Printers", Name: "Office Printer"}}

	enrichPeripheralSupport(context.Background(), command, devices)

	if len(devices[0].Candidates) != 0 {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestAddsAirScanSupportForNetworkScanner(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -R -p pkgver sane":         {Stdout: []byte("sane-1.4.0_1\n")},
		"xbps-query -R -p pkgver sane-airscan": {Stdout: []byte("sane-airscan-0.99.35_1\n")},
	}
	devices := []Device{{Bus: "Network", ID: "192.0.2.11:8080", Category: "Scanners"}}

	enrichPeripheralSupport(context.Background(), command, devices)

	if len(devices[0].Candidates) != 2 || devices[0].Candidates[1].Package != "sane-airscan" || !devices[0].Candidates[1].CanInstall {
		t.Fatalf("candidates = %#v", devices[0].Candidates)
	}
}

func TestAddsIPPUSBOnlyForMatchingPrinterInterface(t *testing.T) {
	command := evidenceRunner{
		"xbps-query -R -p pkgver ipp-usb": {Stdout: []byte("ipp-usb-0.9.23_5\n")},
	}
	devices := []Device{
		{Bus: "USB", ID: "04F9:0001", Category: "Printers", Modalias: "usb:v04F9p0001d0100dc00dsc00dp00ic07isc01ip04in00"},
		{Bus: "USB", ID: "04F9:0002", Category: "Printers", Modalias: "usb:v04F9p0002d0100dc00dsc00dp00ic07isc01ip02in00"},
	}

	enrichPeripheralSupport(context.Background(), command, devices)

	if len(devices[0].Candidates) != 1 || devices[0].Candidates[0].Package != "ipp-usb" || !devices[0].Candidates[0].CanInstall {
		t.Fatalf("IPP-over-USB candidates = %#v", devices[0].Candidates)
	}
	if len(devices[1].Candidates) != 0 {
		t.Fatalf("non-IPP candidates = %#v", devices[1].Candidates)
	}
}
