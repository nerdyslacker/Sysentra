package drivers

import (
	"bufio"
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sysentra/internal/runner"
)

//go:embed driver_rules.tsv
var defaultRules string

type Candidate struct {
	Module         string
	Package        string
	Version        string
	NewVersion     string
	Description    string
	Evidence       string
	Reason         string
	Available      bool
	Installed      bool
	Active         bool
	CanInstall     bool
	CanUpdate      bool
	CanRemove      bool
	CanSwitch      bool
	SwitchPending  bool
	SourceModule   string
	SourcePackage  string
	RemoveSource   bool
	Service        string
	ServiceEnabled bool
	ServiceRunning bool
	CanEnable      bool
}

type rule struct {
	bus, id, module, packageName, description string
}

var dkmsAlternatives = map[string]struct{ module, packageName string }{
	"rtw88_8812au": {"8812au", "rtl8812au-dkms"},
	"rtw88_8821au": {"8821au", "rtl8821au-dkms"},
	"rtw88_8821cu": {"8821cu", "rtl8821cu-dkms"},
	"rtw88_8822bu": {"88x2bu", "rtl8822bu-dkms"},
}

func parseRules(input string) ([]rule, error) {
	var rules []rule
	scanner := bufio.NewScanner(strings.NewReader(input))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 5 {
			return nil, fmt.Errorf("invalid driver rule %q", line)
		}
		rules = append(rules, rule{bus: strings.ToUpper(fields[0]), id: strings.ToUpper(fields[1]), module: fields[2], packageName: fields[3], description: fields[4]})
	}
	return rules, scanner.Err()
}

func enrichRecommendations(ctx context.Context, command runner.Runner, rules []rule, devices []Device) {
	enrichRecommendationsAt(ctx, command, rules, devices, "/etc/modprobe.d", "/etc/dracut.conf.d")
}

func enrichRecommendationsAt(ctx context.Context, command runner.Runner, rules []rule, devices []Device, modprobeDir, dracutDir string) {
	activeModules := map[string]bool{}
	if result, err := command.Run(ctx, "lsmod"); err == nil {
		for _, line := range strings.Split(string(result.Stdout), "\n") {
			fields := strings.Fields(line)
			if len(fields) > 0 && fields[0] != "Module" {
				activeModules[fields[0]] = true
			}
		}
	}
	for _, device := range devices {
		for _, module := range strings.Split(device.Driver, ",") {
			activeModules[strings.TrimSpace(module)] = true
		}
	}
	for index := range devices {
		for _, rule := range rules {
			if devices[index].Bus != rule.bus || devices[index].ID != rule.id {
				continue
			}
			if rule.packageName != "-" {
				installedVersion, installed := packageVersion(ctx, command, false, rule.packageName)
				repositoryVersion, available := packageVersion(ctx, command, true, rule.packageName)
				if installed || available {
					active := activeModules[rule.module]
					reason := ""
					if devices[index].Driver != "" && !driverContains(devices[index].Driver, rule.module) {
						reason = "Another kernel driver is active; automatic switching is not supported"
					}
					candidate := Candidate{
						Module: rule.module, Package: rule.packageName, Version: installedVersion, NewVersion: repositoryVersion, Description: rule.description,
						Evidence: fmt.Sprintf("Exact %s ID %s; package found in an enabled XBPS repository", rule.bus, rule.id), Reason: reason,
						Available: available, Installed: installed, Active: active,
						CanInstall: available && !installed && reason == "", CanUpdate: installed && available && installedVersion != repositoryVersion, CanRemove: installed && !active && !strings.HasPrefix(rule.packageName, "linux-firmware-"),
					}
					duplicate := -1
					for candidateIndex := range devices[index].Candidates {
						if devices[index].Candidates[candidateIndex].Package == candidate.Package {
							duplicate = candidateIndex
							break
						}
					}
					if duplicate == -1 {
						devices[index].Candidates = append(devices[index].Candidates, candidate)
					} else if candidate.Active || (devices[index].Candidates[duplicate].Reason != "" && candidate.Reason == "") {
						devices[index].Candidates[duplicate] = candidate
					}
				}
			}
			alternative, ok := dkmsAlternatives[rule.module]
			if !ok {
				continue
			}
			installedVersion, installed := packageVersion(ctx, command, false, alternative.packageName)
			repositoryVersion, available := packageVersion(ctx, command, true, alternative.packageName)
			if !installed && !available {
				continue
			}
			active := activeModules[alternative.module]
			sourceModule := ""
			if driverContains(devices[index].Driver, rule.module) && !active {
				sourceModule = rule.module
			}
			pending := sourceModule != "" && driverSwitchPending(modprobeDir, dracutDir, sourceModule, alternative.module)
			canSwitch := !pending && available && sourceModule != "" && SupportedSwitch(devices[index].Bus, devices[index].ID, sourceModule, alternative.module, alternative.packageName)
			reason := ""
			if pending {
				reason = "Switch staged; restart required"
			}
			if devices[index].Driver != "" && !driverContains(devices[index].Driver, alternative.module) && !canSwitch {
				if !pending {
					reason = "Another kernel driver is active; automatic switching is not supported"
				}
			}
			devices[index].Candidates = append(devices[index].Candidates, Candidate{
				Module: alternative.module, Package: alternative.packageName, Version: installedVersion, NewVersion: repositoryVersion,
				Description: "Void DKMS alternative for " + rule.description,
				Evidence:    fmt.Sprintf("Exact %s ID %s; DKMS package found in an enabled XBPS repository", rule.bus, rule.id), Reason: reason,
				Available: available, Installed: installed, Active: active,
				CanInstall: available && !installed && reason == "" && !canSwitch, CanUpdate: installed && available && installedVersion != repositoryVersion, CanRemove: installed && !active && !canSwitch,
				CanSwitch: canSwitch, SwitchPending: pending, SourceModule: sourceModule,
			})
			if installed && driverContains(devices[index].Driver, alternative.module) {
				devices[index].Candidates = append(devices[index].Candidates, Candidate{
					Module: rule.module, Package: alternative.packageName, Version: installedVersion,
					Description: "Restore the in-tree driver for " + rule.description,
					Evidence:    fmt.Sprintf("Exact %s ID %s; installed DKMS alternative is currently bound", rule.bus, rule.id),
					Available:   true, Installed: true, CanSwitch: SupportedSwitch(devices[index].Bus, devices[index].ID, alternative.module, rule.module, alternative.packageName),
					SourceModule: alternative.module, RemoveSource: true,
				})
			}
		}
	}
}

func driverSwitchPending(modprobeDir, dracutDir, sourceModule, targetModule string) bool {
	name := "90-sysentra-driver-" + strings.ReplaceAll(targetModule, "-", "_") + ".conf"
	modprobe, modprobeErr := os.ReadFile(filepath.Join(modprobeDir, name))
	dracut, dracutErr := os.ReadFile(filepath.Join(dracutDir, name))
	return modprobeErr == nil && dracutErr == nil &&
		string(modprobe) == "# Managed by Sysentra.\nblacklist "+sourceModule+"\n" &&
		string(dracut) == "# Managed by Sysentra.\nforce_drivers+=\" "+targetModule+" \"\n"
}

func SupportedSwitch(bus, id, sourceModule, targetModule, packageName string) bool {
	if supportedNVIDIASwitch(bus, id, sourceModule, targetModule, packageName) {
		return true
	}
	rules, err := parseRules(defaultRules)
	if err != nil {
		return false
	}
	for _, rule := range rules {
		alternative, ok := dkmsAlternatives[rule.module]
		if ok && rule.bus == bus && rule.id == id && rule.module == sourceModule && alternative.module == targetModule && alternative.packageName == packageName {
			return true
		}
		if ok && rule.bus == bus && rule.id == id && alternative.module == sourceModule && rule.module == targetModule && alternative.packageName == packageName {
			return true
		}
	}
	return false
}

func enrichVendorFirmware(ctx context.Context, command runner.Runner, devices []Device) {
	for index := range devices {
		packageName := firmwarePackage(devices[index])
		if packageName == "" {
			continue
		}
		installedVersion, installed := packageVersion(ctx, command, false, packageName)
		repositoryVersion, available := packageVersion(ctx, command, true, packageName)
		if !installed && !available {
			continue
		}
		duplicate := false
		for _, candidate := range devices[index].Candidates {
			if candidate.Package == packageName {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		evidence := devices[index].Bus + " vendor " + devices[index].ID[:4] + " and " + devices[index].Category + " device class; package verified in Void repositories"
		if packageName == "sof-firmware" {
			evidence = "Bound snd_sof kernel driver; package verified in Void repositories"
		}
		devices[index].Candidates = append(devices[index].Candidates, Candidate{
			Package: packageName, Version: installedVersion, NewVersion: repositoryVersion,
			Description: "Void Linux firmware for detected hardware", Evidence: evidence,
			Available: available, Installed: installed, CanInstall: available && !installed, CanUpdate: installed && available && installedVersion != repositoryVersion,
		})
	}
}

func enrichPeripheralSupport(ctx context.Context, command runner.Runner, devices []Device) {
	type supportPackage struct {
		name, description string
		vendorSpecific    bool
	}
	for index := range devices {
		packages := []supportPackage{}
		switch devices[index].Category {
		case "Printers":
			packages = append(packages, supportPackage{name: "cups", description: "CUPS printing service"}, supportPackage{name: "cups-filters", description: "CUPS format conversion and driverless printing filters"})
			if strings.Contains(strings.ToLower(devices[index].Modalias), "ic07isc01ip04") {
				packages = append(packages, supportPackage{name: "ipp-usb", description: "IPP-over-USB printer support"})
			}
			if name, description := printerVendorPackage(devices[index]); name != "" {
				packages = append(packages, supportPackage{name: name, description: description, vendorSpecific: true})
			}
		case "Scanners":
			packages = append(packages, supportPackage{name: "sane", description: "SANE scanner support"})
			if devices[index].Bus == "Network" {
				packages = append(packages, supportPackage{name: "sane-airscan", description: "Driverless eSCL and WSD network scanner support"})
			}
		}
		for _, support := range packages {
			installedVersion, installed := packageVersion(ctx, command, false, support.name)
			repositoryVersion, available := packageVersion(ctx, command, true, support.name)
			if !installed && !available {
				continue
			}
			evidence := "Detected " + strings.ToLower(devices[index].Category) + " device; generic support package found in an enabled XBPS repository"
			if support.vendorSpecific {
				evidence = "Detected printer " + devices[index].Name + "; vendor support package found in an enabled XBPS repository"
			}
			devices[index].Candidates = append(devices[index].Candidates, Candidate{
				Package: support.name, Version: installedVersion, NewVersion: repositoryVersion, Description: support.description,
				Evidence:  evidence,
				Available: available, Installed: installed, CanInstall: available && !installed, CanUpdate: installed && available && installedVersion != repositoryVersion,
			})
		}
	}
}

func printerVendorPackage(device Device) (string, string) {
	if device.Bus == "USB" && len(device.ID) >= 4 {
		switch device.ID[:4] {
		case "03F0":
			return "hplip", "HP Linux printing and imaging support"
		case "04B8":
			return "epson-inkjet-printer-escpr", "Epson ESC/P-R printer driver"
		case "04A9":
			return "cnijfilter2", "Canon IJ printer driver"
		}
	}
	words := strings.FieldsFunc(strings.ToLower(device.Name), func(char rune) bool {
		return char < 'a' || char > 'z'
	})
	for _, word := range words {
		switch word {
		case "hp", "hewlett":
			return "hplip", "HP Linux printing and imaging support"
		case "epson":
			return "epson-inkjet-printer-escpr", "Epson ESC/P-R printer driver"
		case "canon":
			return "cnijfilter2", "Canon IJ printer driver"
		}
	}
	return "", ""
}

func firmwarePackage(device Device) string {
	if len(device.ID) < 4 {
		return ""
	}
	vendor := strings.ToUpper(device.ID[:4])
	if device.Bus == "PCI" && device.Category == "Video" {
		return map[string]string{"1002": "linux-firmware-amd", "10DE": "linux-firmware-nvidia", "8086": "linux-firmware-intel"}[vendor]
	}
	if device.Category == "Wi-Fi" {
		if vendor == "02D0" || vendor == "0A5C" || vendor == "14E4" {
			return "linux-firmware-broadcom"
		}
		return map[string]string{
			"0BDA": "linux-firmware-network", "0CF3": "linux-firmware-network", "0E8D": "linux-firmware-network",
			"10EC": "linux-firmware-network", "14C3": "linux-firmware-network", "168C": "linux-firmware-network",
			"17CB": "linux-firmware-network", "8086": "linux-firmware-network",
		}[vendor]
	}
	if device.Category == "Bluetooth" {
		if vendor == "0A5C" {
			return "linux-firmware-broadcom"
		}
		return map[string]string{"0BDA": "linux-firmware-network", "0CF3": "linux-firmware-network", "0E8D": "linux-firmware-network", "8087": "linux-firmware-network"}[vendor]
	}
	if device.Category == "Audio" {
		for _, module := range strings.Split(device.Driver, ",") {
			if strings.HasPrefix(strings.TrimSpace(module), "snd_sof") {
				return "sof-firmware"
			}
		}
	}
	return ""
}

func packageVersion(ctx context.Context, command runner.Runner, repository bool, name string) (string, bool) {
	args := []string{"-p", "pkgver", name}
	if repository {
		args = append([]string{"-R"}, args...)
	}
	result, err := command.Run(ctx, "xbps-query", args...)
	if err != nil {
		return "", false
	}
	pkgver := strings.TrimSpace(string(result.Stdout))
	if pkgver == "" {
		return "", false
	}
	return pkgver, true
}

func driverContains(drivers, module string) bool {
	for _, driver := range strings.Split(drivers, ",") {
		if strings.TrimSpace(driver) == module {
			return true
		}
	}
	return false
}
