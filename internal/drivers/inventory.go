package drivers

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"sysentra/internal/runner"
)

type Device struct {
	Category   string
	Bus        string
	ID         string
	Name       string
	Driver     string
	Modalias   string
	Evidence   string
	Candidates []Candidate
}

type Catalog struct {
	Devices     []Device
	Modules     []Module
	Diagnostics []string
	Warnings    []string
}

type Module struct {
	Name    string
	Devices int
}

type Inventory struct{ runner runner.Runner }

func NewInventory(commandRunner runner.Runner) *Inventory { return &Inventory{runner: commandRunner} }

var pciDevicePattern = regexp.MustCompile(`^(\S+)\s+(.+?)\s+\[([0-9A-Fa-f]{4})\]:\s+(.+?)\s+\[([0-9A-Fa-f]{4}):([0-9A-Fa-f]{4})\]`)

func (i *Inventory) List(ctx context.Context) (Catalog, error) {
	catalog := Catalog{Devices: []Device{}, Warnings: []string{}}
	if result, err := i.runner.Run(ctx, "lspci", "-knn"); err == nil {
		catalog.Devices = append(catalog.Devices, parsePCIAt(result.Stdout, "/sys")...)
	} else {
		catalog.Warnings = append(catalog.Warnings, "PCI inventory unavailable (install pciutils)")
	}
	usb := scanUSB("/sys")
	if len(usb) == 0 {
		if result, err := i.runner.Run(ctx, "lsusb"); err == nil {
			usb = parseUSB(result.Stdout)
		} else {
			catalog.Warnings = append(catalog.Warnings, "USB inventory unavailable (install usbutils)")
		}
	}
	catalog.Devices = append(catalog.Devices, usb...)
	catalog.Devices = append(catalog.Devices, scanSDIO("/sys")...)
	if result, err := i.runner.Run(ctx, "avahi-browse", "--all", "--resolve", "--parsable", "--terminate"); err == nil {
		catalog.Devices = append(catalog.Devices, parseNetworkPeripherals(result.Stdout)...)
	}
	catalog.Devices = append(catalog.Devices, scanVirtualGuest(ctx, i.runner, "/sys", "/var/service")...)
	rules, err := parseRules(defaultRules)
	if err != nil {
		catalog.Warnings = append(catalog.Warnings, "Driver evidence database could not be read")
	} else {
		enrichRecommendations(ctx, i.runner, rules, catalog.Devices)
	}
	enrichVendorFirmware(ctx, i.runner, catalog.Devices)
	enrichNVIDIACompatibility(ctx, i.runner, catalog.Devices)
	enrichPeripheralSupport(ctx, i.runner, catalog.Devices)
	catalog.Modules = activeModules(catalog.Devices)
	diagnostics, warnings := driverDiagnostics(ctx, i.runner)
	catalog.Diagnostics = diagnostics
	catalog.Warnings = append(catalog.Warnings, warnings...)
	return catalog, nil
}

func parsePCI(output []byte) []Device {
	return parsePCIAt(output, "")
}

func parsePCIAt(output []byte, root string) []Device {
	var devices []Device
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := scanner.Text()
		if match := pciDevicePattern.FindStringSubmatch(line); match != nil {
			modalias := ""
			if root != "" {
				modalias = readTrimmed(filepath.Join(root, "bus", "pci", "devices", "0000:"+match[1], "modalias"))
			}
			devices = append(devices, Device{
				Category: pciCategory(match[3], match[2]), Bus: "PCI", ID: strings.ToUpper(match[5] + ":" + match[6]),
				Name: strings.TrimSpace(match[4]), Modalias: modalias, Evidence: "PCI class " + strings.ToUpper(match[3]),
			})
			continue
		}
		if len(devices) > 0 {
			if driver, ok := strings.CutPrefix(strings.TrimSpace(line), "Kernel driver in use:"); ok {
				devices[len(devices)-1].Driver = strings.TrimSpace(driver)
			}
		}
	}
	return devices
}

func parseUSB(output []byte) []Device {
	var devices []Device
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := scanner.Text()
		marker := strings.Index(line, " ID ")
		if marker < 0 {
			continue
		}
		fields := strings.Fields(line[marker+4:])
		if len(fields) < 2 || len(fields[0]) != 9 || fields[0][4] != ':' {
			continue
		}
		name := strings.TrimSpace(strings.TrimPrefix(line[marker+4+len(fields[0]):], " "))
		devices = append(devices, Device{Category: nameCategory(name), Bus: "USB", ID: strings.ToUpper(fields[0]), Name: name, Evidence: "USB device description"})
	}
	return devices
}

func parseNetworkPeripherals(output []byte) []Device {
	devices := make([]Device, 0)
	seen := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ";")
		if len(fields) < 9 || fields[0] != "=" {
			continue
		}
		service := strings.ToLower(fields[4])
		category := ""
		switch service {
		case "_ipp._tcp", "_ipps._tcp", "_printer._tcp":
			category = "Printers"
		case "_scanner._tcp", "_uscan._tcp":
			category = "Scanners"
		default:
			continue
		}
		name, host := unescapeAvahi(fields[3]), strings.ToLower(unescapeAvahi(fields[6]))
		key := category + "\x00" + host
		if name == "" || host == "" || seen[key] {
			continue
		}
		seen[key] = true
		devices = append(devices, Device{
			Category: category, Bus: "Network", ID: unescapeAvahi(fields[7]) + ":" + fields[8], Name: name,
			Evidence: "Avahi " + service + " service on " + host,
		})
		if len(devices) == 128 {
			break
		}
	}
	return devices
}

func unescapeAvahi(value string) string {
	var result strings.Builder
	for index := 0; index < len(value); index++ {
		if value[index] == '\\' && index+3 < len(value) {
			if code, err := strconv.ParseUint(value[index+1:index+4], 10, 8); err == nil {
				result.WriteByte(byte(code))
				index += 3
				continue
			}
		}
		result.WriteByte(value[index])
	}
	return result.String()
}

func scanUSB(root string) []Device {
	paths, _ := filepath.Glob(filepath.Join(root, "bus", "usb", "devices", "*"))
	var devices []Device
	for _, path := range paths {
		vendor, vendorErr := os.ReadFile(filepath.Join(path, "idVendor"))
		product, productErr := os.ReadFile(filepath.Join(path, "idProduct"))
		if vendorErr != nil || productErr != nil || readTrimmed(filepath.Join(path, "bDeviceClass")) == "09" {
			continue
		}
		manufacturer := readTrimmed(filepath.Join(path, "manufacturer"))
		productName := readTrimmed(filepath.Join(path, "product"))
		name := strings.TrimSpace(manufacturer + " " + productName)
		if name == "" {
			name = "USB device"
		}
		drivers, aliases, interfaceCategory := usbInterfaceData(root, filepath.Base(path))
		category := nameCategory(name)
		if category == "Other" && interfaceCategory != "" {
			category = interfaceCategory
		}
		devices = append(devices, Device{
			Category: category, Bus: "USB",
			ID:   strings.ToUpper(strings.TrimSpace(string(vendor)) + ":" + strings.TrimSpace(string(product))),
			Name: name, Driver: strings.Join(drivers, ", "), Modalias: strings.Join(aliases, "\n"), Evidence: "USB sysfs device and interface binding",
		})
	}
	return devices
}

func scanSDIO(root string) []Device {
	paths, _ := filepath.Glob(filepath.Join(root, "bus", "sdio", "devices", "*"))
	var devices []Device
	for _, path := range paths {
		vendor, vendorOK := sdioID(readTrimmed(filepath.Join(path, "vendor")))
		product, productOK := sdioID(readTrimmed(filepath.Join(path, "device")))
		if !vendorOK || !productOK {
			continue
		}
		id := vendor + ":" + product
		driver := ""
		if target, err := filepath.EvalSymlinks(filepath.Join(path, "driver")); err == nil {
			driver = filepath.Base(target)
		}
		category := "Other"
		if strings.EqualFold(strings.TrimPrefix(readTrimmed(filepath.Join(path, "class")), "0x"), "07") {
			category = "Wi-Fi"
		}
		devices = append(devices, Device{Category: category, Bus: "SDIO", ID: id, Name: "SDIO device " + id, Driver: driver, Modalias: readTrimmed(filepath.Join(path, "modalias")), Evidence: "SDIO sysfs device and driver binding"})
	}
	return devices
}

func sdioID(value string) (string, bool) {
	value = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), "0x")
	if len(value) != 4 {
		return "", false
	}
	if _, err := strconv.ParseUint(value, 16, 16); err != nil {
		return "", false
	}
	return strings.ToUpper(value), true
}

func scanVirtualGuest(ctx context.Context, command runner.Runner, root, serviceRoot string) []Device {
	vendor := strings.ToLower(readTrimmed(filepath.Join(root, "class", "dmi", "id", "sys_vendor")))
	product := strings.ToLower(readTrimmed(filepath.Join(root, "class", "dmi", "id", "product_name")))
	identity := vendor + " " + product
	guests := []struct{ term, id, name, packageName, service string }{
		{"vmware", "vmware", "VMware guest", "open-vm-tools", "vmtoolsd"},
		{"virtualbox", "virtualbox", "VirtualBox guest", "virtualbox-ose-guest", "vboxservice"},
		{"innotek", "virtualbox", "VirtualBox guest", "virtualbox-ose-guest", "vboxservice"},
		{"qemu", "qemu", "QEMU/KVM guest", "qemu-ga", "qemu-ga"},
		{"kvm", "qemu", "QEMU/KVM guest", "qemu-ga", "qemu-ga"},
	}
	for _, guest := range guests {
		if !strings.Contains(identity, guest.term) {
			continue
		}
		installedVersion, installed := packageVersion(ctx, command, false, guest.packageName)
		repositoryVersion, available := packageVersion(ctx, command, true, guest.packageName)
		if !installed && !available {
			return nil
		}
		evidence := "DMI identifies a " + guest.name
		servicePath := filepath.Join(serviceRoot, guest.service)
		_, serviceErr := os.Stat(servicePath)
		serviceEnabled := serviceErr == nil
		serviceRunning := false
		if serviceEnabled {
			if result, err := command.Run(ctx, "sv", "status", servicePath); err == nil {
				serviceRunning = strings.HasPrefix(strings.TrimSpace(string(result.Stdout)), "run:")
			}
		}
		candidate := Candidate{Package: guest.packageName, Version: installedVersion, NewVersion: repositoryVersion, Description: guest.name + " integration tools", Evidence: evidence, Available: available, Installed: installed, CanInstall: available && !installed, CanUpdate: installed && available && installedVersion != repositoryVersion, CanRemove: installed, Service: guest.service, ServiceEnabled: serviceEnabled, ServiceRunning: serviceRunning, CanEnable: installed && !serviceEnabled}
		return []Device{{Category: "Other", Bus: "Virtual", ID: guest.id, Name: guest.name, Evidence: evidence, Candidates: []Candidate{candidate}}}
	}
	return nil
}

func usbInterfaceData(root, device string) ([]string, []string, string) {
	interfaces, _ := filepath.Glob(filepath.Join(root, "bus", "usb", "devices", device+":*"))
	driverSet, aliasSet, classSet := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, intf := range interfaces {
		if target, err := filepath.EvalSymlinks(filepath.Join(intf, "driver")); err == nil {
			driverSet[filepath.Base(target)] = true
		}
		if alias := readTrimmed(filepath.Join(intf, "modalias")); alias != "" {
			aliasSet[alias] = true
		}
		classSet[strings.ToLower(readTrimmed(filepath.Join(intf, "bInterfaceClass")))] = true
	}
	drivers, aliases := mapKeys(driverSet), mapKeys(aliasSet)
	sort.Strings(drivers)
	sort.Strings(aliases)
	for _, class := range []struct{ code, category string }{{"07", "Printers"}, {"0e", "Webcam"}, {"01", "Audio"}, {"e0", "Bluetooth"}} {
		if classSet[class.code] {
			return drivers, aliases, class.category
		}
	}
	return drivers, aliases, ""
}

func readTrimmed(path string) string {
	value, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(value))
}

func mapKeys(values map[string]bool) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	return result
}

func activeModules(devices []Device) []Module {
	counts := map[string]int{}
	for _, device := range devices {
		for _, name := range strings.Split(device.Driver, ",") {
			if name = strings.TrimSpace(name); name != "" {
				counts[name]++
			}
		}
	}
	modules := make([]Module, 0, len(counts))
	for name, count := range counts {
		modules = append(modules, Module{Name: name, Devices: count})
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].Name < modules[j].Name })
	return modules
}

func driverDiagnostics(ctx context.Context, command runner.Runner) ([]string, []string) {
	var diagnostics []string
	var warnings []string
	if result, err := command.Run(ctx, "dkms", "status"); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(result.Stdout)), "\n") {
			if line != "" && len(diagnostics) < 100 {
				diagnostics = append(diagnostics, "DKMS: "+line)
			}
		}
		warnings = missingDKMSBuilds(result.Stdout, installedKernelVersions("/usr/lib/modules"))
	}
	if result, err := command.Run(ctx, "dracut", "--version"); err == nil {
		if version := strings.TrimSpace(string(result.Stdout)); version != "" {
			diagnostics = append(diagnostics, "Initramfs: "+strings.Split(version, "\n")[0])
		}
	}
	return diagnostics, warnings
}

func installedKernelVersions(root string) []string {
	paths, _ := filepath.Glob(filepath.Join(root, "*"))
	versions := make([]string, 0, len(paths))
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			versions = append(versions, filepath.Base(path))
		}
	}
	sort.Strings(versions)
	return versions
}

func missingDKMSBuilds(output []byte, kernels []string) []string {
	states := map[string]map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		parts := strings.Split(line, ",")
		if len(parts) < 3 {
			continue
		}
		module, kernel := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		statusParts := strings.SplitN(parts[len(parts)-1], ":", 2)
		if module == "" || kernel == "" || len(statusParts) != 2 {
			continue
		}
		if states[module] == nil {
			states[module] = map[string]string{}
		}
		states[module][kernel] = strings.TrimSpace(statusParts[1])
	}
	modules := make([]string, 0, len(states))
	for module := range states {
		modules = append(modules, module)
	}
	sort.Strings(modules)
	sort.Strings(kernels)
	var warnings []string
	for _, module := range modules {
		for _, kernel := range kernels {
			status, found := states[module][kernel]
			if status == "installed" {
				continue
			}
			if found {
				warnings = append(warnings, "DKMS module "+module+" is not installed for kernel "+kernel+" ("+status+")")
			} else {
				warnings = append(warnings, "DKMS module "+module+" is missing for kernel "+kernel)
			}
			if len(warnings) == 100 {
				return warnings
			}
		}
	}
	return warnings
}

func pciCategory(class, description string) string {
	switch strings.ToUpper(class)[:2] {
	case "03":
		return "Video"
	case "02":
		if strings.Contains(strings.ToLower(description), "wireless") || strings.HasPrefix(strings.ToUpper(class), "0280") {
			return "Wi-Fi"
		}
		return "Ethernet"
	case "04":
		return "Audio"
	default:
		return nameCategory(description)
	}
}

func nameCategory(name string) string {
	lower := strings.ToLower(name)
	checks := []struct{ category, term string }{
		{"Bluetooth", "bluetooth"}, {"Wi-Fi", "wireless"}, {"Wi-Fi", "wifi"}, {"Ethernet", "ethernet"},
		{"Webcam", "camera"}, {"Webcam", "webcam"}, {"Touchscreen", "touch"}, {"Printers", "printer"},
		{"Scanners", "scanner"}, {"Audio", "audio"}, {"Audio", "sound"}, {"Video", "display"}, {"Video", "graphics"},
	}
	for _, check := range checks {
		if strings.Contains(lower, check.term) {
			return check.category
		}
	}
	return "Other"
}

func (d Device) Status() string {
	if d.Bus == "Virtual" {
		for _, candidate := range d.Candidates {
			if candidate.ServiceRunning {
				return "Guest tools running"
			}
			if candidate.ServiceEnabled {
				return "Guest tools enabled"
			}
			if candidate.Installed {
				return "Guest tools installed"
			}
		}
		return "Guest tools available"
	}
	if d.Driver != "" {
		return "Driver active"
	}
	if d.Bus == "Network" {
		return "Network device"
	}
	return "No bound driver"
}
