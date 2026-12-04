package transactions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sysentra/internal/runner"
)

type driverRollbackRunner struct {
	cache string
	calls []string
}

func (r *driverRollbackRunner) Run(_ context.Context, name string, args ...string) (runner.Result, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if name == xbpsInstall && len(args) > 0 && args[0] == "--download-only" {
		archive := filepath.Join(r.cache, args[len(args)-1]+".x86_64.xbps")
		if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
			return runner.Result{}, err
		}
		if err := os.WriteFile(archive+".sig2", []byte("signature"), 0o600); err != nil {
			return runner.Result{}, err
		}
	}
	if name == xbpsRindex || name == xbpsInstall {
		return runner.Result{}, nil
	}
	if name == xbpsQuery {
		versions := map[string]string{"nvidia470": "470.256.02_1", "nvidia470-dkms": "470.256.02_1"}
		return runner.Result{Stdout: []byte(args[len(args)-1] + "-" + versions[args[len(args)-1]] + "\n")}, nil
	}
	return runner.Result{}, errors.New("unexpected command")
}

func TestPrepareAndRestoreDriverPackagesUsesReviewedRemovedVersions(t *testing.T) {
	cache := t.TempDir()
	command := &driverRollbackRunner{cache: cache}
	rollback, err := prepareDriverPackageRollback(context.Background(), command, cache, t.TempDir(), []Change{
		{Package: "nvidia470", Action: "remove", FromVersion: "470.256.02_1"},
		{Package: "nvidia470-dkms", Action: "remove", FromVersion: "470.256.02_1"},
		{Package: "nvidia", Action: "install", ToVersion: "590.48.01_1"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback.Cleanup()

	if err := rollback.Restore(context.Background(), command, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{
		xbpsInstall + " --download-only --yes nvidia470-470.256.02_1",
		xbpsInstall + " --download-only --yes nvidia470-dkms-470.256.02_1",
		xbpsRindex + " --add " + filepath.Join(rollback.repository, "nvidia470-470.256.02_1.x86_64.xbps") + " " + filepath.Join(rollback.repository, "nvidia470-dkms-470.256.02_1.x86_64.xbps"),
		xbpsInstall + " --yes --repository " + rollback.repository + " --force nvidia470-470.256.02_1 nvidia470-dkms-470.256.02_1",
		xbpsQuery + " --property pkgver nvidia470",
		xbpsQuery + " --property pkgver nvidia470-dkms",
	}
	if !reflect.DeepEqual(command.calls, want) {
		t.Fatalf("calls = %#v\nwant  = %#v", command.calls, want)
	}
}

func TestPrepareDriverPackageRollbackRejectsIncompleteRemovedChange(t *testing.T) {
	_, err := prepareDriverPackageRollback(context.Background(), &driverRollbackRunner{cache: t.TempDir()}, t.TempDir(), t.TempDir(), []Change{{Package: "nvidia470", Action: "remove"}}, nil)
	if err == nil {
		t.Fatal("rollback accepted a removed package without its reviewed version")
	}
}
