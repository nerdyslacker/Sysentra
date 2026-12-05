package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"sysentra/internal/runner"
)

type diagnosticsRunnerStub struct{}

func (diagnosticsRunnerStub) Run(_ context.Context, name string, _ ...string) (runner.Result, error) {
	return runner.Result{Stdout: []byte(name + " 1.0\nextra output\n")}, nil
}

func TestExportDiagnosticsBuildsSafeReportAndSavesIt(t *testing.T) {
	var filename, contents string
	service := newDiagnosticsService(diagnosticsRunnerStub{}, func(name, report string) (string, error) {
		filename, contents = name, report
		return "/tmp/" + name, nil
	}, func() time.Time { return time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC) })

	path, err := service.ExportDiagnostics()
	if err != nil {
		t.Fatal(err)
	}
	if path != "/tmp/sysentra-diagnostics-20261205.txt" || filename != "sysentra-diagnostics-20261205.txt" {
		t.Fatalf("unexpected export path %q and filename %q", path, filename)
	}
	for _, expected := range []string{"Sysentra diagnostics", "Generated: 2026-12-05T10:30:00Z", "xbps-query: xbps-query 1.0", "flatpak: flatpak 1.0"} {
		if !strings.Contains(contents, expected) {
			t.Errorf("report does not contain %q:\n%s", expected, contents)
		}
	}
	if strings.Contains(contents, "extra output") {
		t.Fatalf("report included unbounded command output:\n%s", contents)
	}
}
