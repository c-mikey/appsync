//go:build windows || darwin

package service

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestUninstallConfirmationRejectsChangedInstallation(t *testing.T) {
	original := scanner.LocalAppMeta{
		AppID: "example", DisplayName: "Example", InstallKind: model.InstallKindInstaller, ExeVersion: "1.0",
		RegKeyPath: `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Example`,
		RawExePath: `C:\Example\example.exe`, UninstallString: `C:\Example\uninstall.exe`,
	}
	for name, change := range map[string]func(*scanner.LocalAppMeta){
		"scope": func(m *scanner.LocalAppMeta) {
			m.RegKeyPath = `HKLM\Software\Microsoft\Windows\CurrentVersion\Uninstall\Example`
		},
		"version": func(m *scanner.LocalAppMeta) { m.ExeVersion = "2.0" },
		"entry":   func(m *scanner.LocalAppMeta) { m.RawExePath = `C:\Program Files\Example\example.exe` },
		"command": func(m *scanner.LocalAppMeta) { m.UninstallString += ` /another-installation` },
	} {
		t.Run(name, func(t *testing.T) {
			replacement := original
			change(&replacement)
			s := AppService{
				localMeta:        map[string]scanner.LocalAppMeta{original.AppID: replacement},
				pendingUninstall: uninstallConfirmation{id: "ticket", meta: original, expires: time.Now().Add(time.Minute)},
			}
			if _, err := s.RunStandardUninstall(original.AppID, "ticket"); !errors.Is(err, errUninstallTargetChanged) {
				t.Fatalf("expected changed installation, got %v", err)
			}
			s.localMeta[original.AppID] = original
			if _, err := s.RunStandardUninstall(original.AppID, "ticket"); !errors.Is(err, errUninstallConfirmationExpired) {
				t.Fatalf("changed confirmation could be replayed: %v", err)
			}
		})
	}
}

func TestUninstallConfirmationIsScopedAndSingleUse(t *testing.T) {
	meta := scanner.LocalAppMeta{AppID: "example", InstallKind: model.InstallKindPortable}
	s := AppService{
		localMeta:        map[string]scanner.LocalAppMeta{meta.AppID: meta},
		pendingUninstall: uninstallConfirmation{id: "latest", meta: meta, portable: true, expires: time.Now().Add(time.Minute)},
	}
	for _, test := range []struct {
		appID, id string
		portable  bool
	}{
		{meta.AppID, "", true}, {meta.AppID, "older", true}, {"another", "latest", true}, {meta.AppID, "latest", false},
	} {
		if _, err := s.consumeUninstallConfirmation(test.appID, test.id, test.portable); !errors.Is(err, errUninstallConfirmationExpired) {
			t.Fatalf("accepted unconfirmed operation %+v: %v", test, err)
		}
	}
	var successful atomic.Int32
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			if _, err := s.consumeUninstallConfirmation(meta.AppID, "latest", true); err == nil {
				successful.Add(1)
			}
		})
	}
	group.Wait()
	if successful.Load() != 1 {
		t.Fatalf("confirmation consumed %d times", successful.Load())
	}
	s.pendingUninstall = uninstallConfirmation{id: "expired", meta: meta, portable: true, expires: time.Now()}
	if _, err := s.consumeUninstallConfirmation(meta.AppID, "expired", true); !errors.Is(err, errUninstallConfirmationExpired) {
		t.Fatalf("accepted expired confirmation: %v", err)
	}
}
