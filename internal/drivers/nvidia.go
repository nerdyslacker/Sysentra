package drivers

import (
	"context"
	"strings"

	"sysentra/internal/runner"
)

// Source: NVIDIA/nvidia-driver-assistant supported-gpus.json. Keep exact IDs:
// numeric ranges do not reliably describe GPU generations.
const (
	nvidiaCurrentIDs = "1E02,1E04,1E07,1E30,1E36,1E78,1E81,1E82,1E84,1E87,1E89,1E90,1E91,1E93,1EB0,1EB1,1EB5,1EB6,1EC2,1EC7,1ED0,1ED1,1ED3,1EF5,1F02,1F03,1F06,1F07,1F08,1F0A,1F10,1F11,1F12,1F14,1F15,1F36,1F42,1F47,1F50,1F51,1F54,1F55,1F76,1F82,1F83,1F91,1F95,1F96,1F97,1F98,1F99,1F9C,1F9D,1F9F,1FA0,1FB0,1FB1,1FB2,1FB6,1FB7,1FB8,1FB9,1FBA,1FBB,1FBC,1FDD,1FF0,1FF2,1FF9,20B0,20B2,20B3,20B5,20B6,20B7,20BD,20F1,20F3,20F5,20F6,20FD,2182,2184,2187,2188,2191,2192,21C4,21D1,2203,2204,2206,2207,2208,220A,220D,2216,2230,2231,2232,2233,2235,2236,2237,2238,2321,2322,2324,2329,2330,2331,2335,2339,233A,2342,2414,2420,2438,2460,2482,2484,2486,2487,2488,2489,248A,249C,249D,24A0,24B0,24B1,24B6,24B7,24B8,24B9,24BA,24BB,24C7,24C9,24DC,24DD,24E0,24FA,2503,2504,2507,2508,2520,2521,2523,2531,2544,2560,2563,2571,2582,2584,25A0,25A2,25A5,25A6,25A7,25A9,25AA,25AB,25AC,25AD,25B0,25B2,25B6,25B8,25B9,25BA,25BB,25BC,25BD,25E0,25E2,25E5,25EC,25ED,25F9,25FA,25FB,2684,2685,2689,26B1,26B2,26B3,26B5,26B9,26BA,2702,2704,2705,2709,2717,2730,2757,2770,2782,2783,2786,2788,27A0,27B0,27B1,27B2,27B6,27B8,27BA,27BB,27E0,27FB,2803,2805,2808,2820,2838,2860,2882,28A0,28A1,28B0,28B8,28B9,28BA,28BB,28E0,28E1,28F8"
	nvidia580IDs     = "1340,1341,1344,1346,1347,1348,1349,134B,134D,134E,134F,137A,137B,1380,1381,1382,1390,1391,1392,1393,1398,1399,139A,139B,139C,139D,13B0,13B1,13B2,13B3,13B4,13B6,13B9,13BA,13BB,13BC,13C0,13C2,13D7,13D8,13D9,13DA,13F0,13F1,13F2,13F3,13F8,13F9,13FA,13FB,1401,1402,1406,1407,1427,1430,1431,1436,15F0,15F7,15F8,15F9,1617,1618,1619,161A,1667,174D,174E,179C,17C2,17C8,17F0,17F1,17FD,1B00,1B02,1B06,1B30,1B38,1B80,1B81,1B82,1B83,1B84,1B87,1BA0,1BA1,1BA2,1BB0,1BB1,1BB4,1BB5,1BB6,1BB7,1BB8,1BB9,1BBB,1BC7,1BE0,1BE1,1C02,1C03,1C04,1C06,1C07,1C09,1C20,1C21,1C22,1C23,1C30,1C31,1C60,1C61,1C62,1C81,1C82,1C83,1C8C,1C8D,1C8F,1C90,1C91,1C92,1C94,1C96,1CB1,1CB2,1CB3,1CB6,1CBA,1CBB,1CBC,1CBD,1CFA,1CFB,1D01,1D02,1D10,1D11,1D12,1D13,1D16,1D33,1D34,1D52,1D81,1DB1,1DB3,1DB4,1DB5,1DB6,1DB7,1DB8,1DBA,1DF0,1DF2,1DF6,1E09,1F0B,2189"
	nvidia470IDs     = "0FC6,0FC8,0FC9,0FCD,0FCE,0FD1,0FD2,0FD3,0FD4,0FD5,0FD8,0FD9,0FDF,0FE0,0FE1,0FE2,0FE3,0FE4,0FE9,0FEA,0FEC,0FED,0FEE,0FF6,0FF8,0FF9,0FFA,0FFB,0FFC,0FFD,0FFE,0FFF,1001,1004,1005,1007,1008,100A,100C,1021,1022,1023,1024,1026,1027,1028,1029,102A,102D,103A,103C,1180,1183,1184,1185,1187,1188,1189,118A,118E,118F,1193,1194,1195,1198,1199,119A,119D,119E,119F,11A0,11A1,11A2,11A3,11A7,11B4,11B6,11B7,11B8,11BA,11BC,11BD,11BE,11C0,11C2,11C3,11C4,11C5,11C6,11C8,11CB,11E0,11E1,11E2,11E3,11FA,11FC,1280,1281,1282,1284,1286,1287,1288,1289,128B,1290,1291,1292,1293,1295,1296,1298,1299,129A,12B9,12BA"
	nvidia390IDs     = "06C0,06C4,06CA,06CD,06D1,06D2,06D8,06D9,06DA,06DC,06DD,06DE,06DF,0DC0,0DC4,0DC5,0DC6,0DCD,0DCE,0DD1,0DD2,0DD3,0DD6,0DD8,0DDA,0DE0,0DE1,0DE2,0DE3,0DE4,0DE5,0DE7,0DE8,0DE9,0DEA,0DEB,0DEC,0DED,0DEE,0DEF,0DF0,0DF1,0DF2,0DF3,0DF4,0DF5,0DF6,0DF7,0DF8,0DF9,0DFA,0DFC,0E22,0E23,0E24,0E30,0E31,0E3A,0E3B,0F00,0F01,0F02,0F03,1040,1042,1048,1049,104A,104B,104C,1050,1051,1052,1054,1055,1056,1057,1058,1059,105A,105B,107C,107D,1080,1081,1082,1084,1086,1087,1088,1089,108B,1091,1094,1096,109A,109B,1140,1200,1201,1203,1205,1206,1207,1208,1210,1211,1212,1213,1241,1243,1244,1245,1246,1247,1248,1249,124B,124D,1251"
)

func enrichNVIDIACompatibility(ctx context.Context, command runner.Runner, devices []Device) {
	for index := range devices {
		packageName, branch := nvidiaPackage(devices[index])
		if packageName == "" {
			continue
		}
		installedVersion, installed := packageVersion(ctx, command, false, packageName)
		repositoryVersion, available := packageVersion(ctx, command, true, packageName)
		if !installed && !available {
			continue
		}
		sourceModule := ""
		sourcePackage := ""
		if driverContains(devices[index].Driver, "nouveau") {
			sourceModule = "nouveau"
		} else if driverContains(devices[index].Driver, "nvidia") {
			sourcePackage = installedNVIDIABranch(ctx, command, packageName)
			if sourcePackage != "" {
				sourceModule = "nvidia"
			}
		}
		pending := sourceModule != "" && sourceModule != "nvidia" && driverSwitchPending("/etc/modprobe.d", "/etc/dracut.conf.d", sourceModule, "nvidia")
		canSwitch := !pending && available && (supportedNVIDIASwitch(devices[index].Bus, devices[index].ID, sourceModule, "nvidia", packageName) || SupportedNVIDIABranchSwitch(devices[index].Bus, devices[index].ID, sourcePackage, packageName))
		reason := "NVIDIA switching is not supported for this branch"
		if canSwitch {
			reason = ""
		} else if pending {
			reason = "Switch staged; restart required"
		}
		devices[index].Candidates = append(devices[index].Candidates, Candidate{
			Module: "nvidia", Package: packageName, Version: installedVersion, NewVersion: repositoryVersion,
			Description: "NVIDIA " + branch + " driver for this GPU",
			Evidence:    "Exact PCI ID " + devices[index].ID + " in NVIDIA supported-gpus metadata; package found in an enabled XBPS repository",
			Reason:      reason,
			Available:   available, Installed: installed, Active: driverContains(devices[index].Driver, "nvidia"),
			CanUpdate: installed && available && installedVersion != repositoryVersion, CanSwitch: canSwitch, SwitchPending: pending, SourceModule: sourceModule, SourcePackage: sourcePackage,
		})
		if driverContains(devices[index].Driver, "nvidia") {
			mesaVersion, mesaInstalled := packageVersion(ctx, command, false, "mesa-dri")
			mesaRepositoryVersion, mesaAvailable := packageVersion(ctx, command, true, "mesa-dri")
			if mesaInstalled || mesaAvailable {
				devices[index].Candidates = append(devices[index].Candidates, Candidate{
					Package: "mesa-dri", Version: mesaVersion, NewVersion: mesaRepositoryVersion,
					Description: "Mesa accelerated graphics required by nouveau",
					Evidence:    "Void's nouveau userspace requirement; package verified in an enabled XBPS repository",
					Available:   mesaAvailable, Installed: mesaInstalled, CanInstall: mesaAvailable && !mesaInstalled, CanUpdate: mesaInstalled && mesaAvailable && mesaVersion != mesaRepositoryVersion,
				})
			}
			installedBranch := installedNVIDIAPackage(ctx, command)
			if installedBranch != "" {
				reason := ""
				if !mesaInstalled {
					reason = "Install mesa-dri before switching to nouveau"
				}
				devices[index].Candidates = append(devices[index].Candidates, Candidate{
					Module: "nouveau", Package: installedBranch,
					Description: "Void in-tree nouveau driver for this GPU",
					Evidence:    "Exact PCI ID " + devices[index].ID + " in NVIDIA supported-gpus metadata; installed proprietary branch is currently bound",
					Reason:      reason, Available: true, Installed: true, CanSwitch: mesaInstalled && supportedNVIDIASwitch(devices[index].Bus, devices[index].ID, "nvidia", "nouveau", installedBranch),
					SourceModule: "nvidia", RemoveSource: true,
				})
			}
		}
	}
}

func installedNVIDIAPackage(ctx context.Context, command runner.Runner) string {
	installed := ""
	for _, packageName := range []string{"nvidia", "nvidia580", "nvidia470", "nvidia390"} {
		if _, found := packageVersion(ctx, command, false, packageName); !found {
			continue
		}
		if installed != "" {
			return ""
		}
		installed = packageName
	}
	return installed
}

func SupportedNVIDIABranchSwitch(bus, id, sourcePackage, targetPackage string) bool {
	if bus != "PCI" || sourcePackage == "" || sourcePackage == targetPackage {
		return false
	}
	validSource := false
	for _, name := range []string{"nvidia", "nvidia580", "nvidia470", "nvidia390"} {
		validSource = validSource || sourcePackage == name
	}
	compatible, _ := nvidiaPackage(Device{Bus: bus, ID: id, Category: "Video"})
	return validSource && compatible == targetPackage
}

func installedNVIDIABranch(ctx context.Context, command runner.Runner, target string) string {
	installed := ""
	for _, packageName := range []string{"nvidia", "nvidia580", "nvidia470", "nvidia390"} {
		if packageName == target {
			continue
		}
		if _, found := packageVersion(ctx, command, false, packageName); !found {
			continue
		}
		if installed != "" {
			return ""
		}
		installed = packageName
	}
	return installed
}

func supportedNVIDIASwitch(bus, id, sourceModule, targetModule, packageName string) bool {
	if bus != "PCI" {
		return false
	}
	compatible, _ := nvidiaPackage(Device{Bus: bus, ID: id, Category: "Video"})
	if sourceModule == "nouveau" && targetModule == "nvidia" {
		return compatible == packageName
	}
	if sourceModule == "nvidia" && targetModule == "nouveau" && compatible != "" {
		return packageName == "nvidia" || packageName == "nvidia580" || packageName == "nvidia470" || packageName == "nvidia390"
	}
	return false
}

func nvidiaPackage(device Device) (string, string) {
	if device.Bus != "PCI" || device.Category != "Video" || len(device.ID) != 9 || !strings.HasPrefix(device.ID, "10DE:") {
		return "", ""
	}
	id := strings.ToUpper(device.ID[5:])
	for _, item := range []struct{ ids, packageName, branch string }{
		{nvidiaCurrentIDs, "nvidia", "current open-module"},
		{nvidia580IDs, "nvidia580", "580 legacy"},
		{nvidia470IDs, "nvidia470", "470 legacy"},
		{nvidia390IDs, "nvidia390", "390 legacy"},
	} {
		if strings.Contains(","+item.ids+",", ","+id+",") {
			return item.packageName, item.branch
		}
	}
	return "", ""
}
