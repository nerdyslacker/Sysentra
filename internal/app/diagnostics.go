package app

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"sysentra/internal/runner"
)

type diagnosticsSaver func(string, string) (string, error)

type DiagnosticsService struct {
	runner runner.Runner
	save   diagnosticsSaver
	now    func() time.Time
}

func NewDiagnosticsService(commandRunner runner.Runner, save diagnosticsSaver) *DiagnosticsService {
	return newDiagnosticsService(commandRunner, save, time.Now)
}

func newDiagnosticsService(commandRunner runner.Runner, save diagnosticsSaver, now func() time.Time) *DiagnosticsService {
	return &DiagnosticsService{runner: commandRunner, save: save, now: now}
}

func (s *DiagnosticsService) ExportDiagnostics() (string, error) {
	generated := s.now().UTC()
	report := []string{
		"Sysentra diagnostics",
		"Generated: " + generated.Format(time.RFC3339),
		"OS: " + diagnosticsOS(),
		"Architecture: " + runtime.GOARCH,
		"Go runtime: " + runtime.Version(),
		"",
		"Backends",
	}
	for _, command := range []struct {
		name string
		args []string
	}{
		{name: "xbps-query", args: []string{"-V"}},
		{name: "flatpak", args: []string{"--version"}},
		{name: "fwupdmgr", args: []string{"--version"}},
		{name: "lazysvctl", args: []string{"--version"}},
		{name: "ufw", args: []string{"--version"}},
		{name: "firewall-cmd", args: []string{"--version"}},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		result, err := s.runner.Run(ctx, command.name, command.args...)
		cancel()
		version := firstLine(string(result.Stdout))
		if err != nil || version == "" {
			version = "unavailable"
		}
		report = append(report, command.name+": "+version)
	}
	return s.save("sysentra-diagnostics-"+generated.Format("20060102")+".txt", strings.Join(report, "\n")+"\n")
}

func diagnosticsOS() string {
	contents, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	info := parseOSRelease(contents)
	if info.Name == "" {
		return runtime.GOOS
	}
	if info.Version == "" || strings.Contains(info.Name, info.Version) {
		return info.Name
	}
	return fmt.Sprintf("%s %s", info.Name, info.Version)
}

func firstLine(value string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(value), "\n")
	return strings.TrimSpace(line)
}
