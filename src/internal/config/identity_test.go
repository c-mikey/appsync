package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDeviceIdentityStableUniqueAndPersistent(t *testing.T) {
	first, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var ids [16]string
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := first.Load()
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = c.MachineID
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("inconsistent first boot: %q", ids)
		}
	}
	if _, err := first.Update(SaveConfigRequest{MachineName: "renamed"}); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(first.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := reopened.Load()
	if err != nil || a.MachineID != ids[0] {
		t.Fatalf("device changed on rename/restart: %v", err)
	}
	second, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.Load()
	if err != nil || b.MachineID == a.MachineID {
		t.Fatalf("two installations on same hardware collided: %v", err)
	}
}

func TestLegacyStoreRetainsIdentityAndUnknownFields(t *testing.T) {
	for _, raw := range []string{`{"machineId":"old-desktop","unknown":{"future":true}}`, `{"unknown":{"future":true}}`, "null", "broken"} {
		s, err := NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.configPath, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		c, loadErr := s.Load()
		data, err := os.ReadFile(s.configPath)
		if err != nil {
			t.Fatal(err)
		}
		if raw == "null" || raw == "broken" {
			if loadErr == nil || string(data) != raw {
				t.Fatalf("corrupt data overwritten: %s", data)
			}
			continue
		}
		var got struct {
			MachineID string                `json:"machineId"`
			Unknown   struct{ Future bool } `json:"unknown"`
		}
		if loadErr != nil || json.Unmarshal(data, &got) != nil || !got.Unknown.Future || c.MachineID == "" || c.MachineID != got.MachineID {
			t.Fatalf("invalid repair: %s (%v)", data, loadErr)
		}
		if strings.Contains(raw, "old-desktop") && (c.MachineID != "old-desktop" || string(data) != raw) {
			t.Fatal("existing identity changed")
		}
	}
}

func TestProviderKeyNeverMovesWithEndpoint(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &AppConfig{MachineID: "desktop", OpenAIBaseURL: "https://first.example/v1", EncryptedAPIKey: "saved"}
	if err := s.SaveRaw(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(SaveConfigRequest{OpenAIBaseURL: cfg.OpenAIBaseURL + "/"}); err != nil {
		t.Fatal(err)
	}
	request := SaveConfigRequest{OpenAIBaseURL: "https://other.example/v1"}
	if _, err := s.Update(request); err == nil {
		t.Fatal("sent saved key to new host")
	}
	got, err := s.Load()
	if err != nil || got.OpenAIBaseURL != cfg.OpenAIBaseURL || got.EncryptedAPIKey != "saved" {
		t.Fatal("failed save changed stored credentials")
	}
	request.APIKey = "__CLEAR__"
	if _, err := s.Update(request); err != nil {
		t.Fatal(err)
	}
	got, err = s.Load()
	if err != nil || got.OpenAIBaseURL != request.OpenAIBaseURL || got.EncryptedAPIKey != "" {
		t.Fatal("key removal failed")
	}
	request.OpenAIBaseURL = "http://other.example/v1"
	if _, err := s.Update(request); err == nil {
		t.Fatal("saved cleartext endpoint")
	}
}

func TestDirectorySelections(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	root := filepath.VolumeName(dir) + string(filepath.Separator)
	for _, bad := range []string{".", "relative", file, root} {
		if _, err := cleanDirs([]string{bad}); err == nil {
			t.Errorf("invalid folder allowed: %q", bad)
		}
	}
	good := filepath.Join(dir, "new")
	got, err := cleanDirs([]string{dir, dir + string(filepath.Separator), good, ""})
	if err != nil || len(got) != 2 || got[0] != dir || got[1] != good {
		t.Fatalf("folders: %v %v", got, err)
	}
}
