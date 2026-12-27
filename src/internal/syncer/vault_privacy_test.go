package syncer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/vault"
)

func TestPeerBackupCanOnlyResolveAgainstSameConfiguredRepository(t *testing.T) {
	a := &model.BackupAsset{AssetName: "private-app-name.zip", AssetID: 54321, ReleaseTag: vault.DefaultVaultTag, SHA256: strings.Repeat("a", 64), Version: "3.4", SizeBytes: 777, APIURL: "https://api.github.com/repos/team/unlisted/releases/assets/54321"}
	row := model.AppEntry{AppID: "tool", DisplayName: "Tool", Version: "3.4", BackupAsset: a, InstallKind: model.InstallKindPortable}
	input := model.MachineManifest{Apps: []model.AppEntry{row}}
	once := ShareableManifest(input)
	twice := ShareableManifest(once)
	if len(once.Apps) != 1 || once.Apps[0].BackupAsset == nil || !reflect.DeepEqual(once, twice) {
		t.Fatal("lost reference across cache and network passes")
	}
	data, err := json.Marshal(twice)
	if err != nil || strings.Contains(string(data), "unlisted") || strings.Contains(string(data), "private-app-name") {
		t.Fatal("leaked backup URL or name")
	}
	ref := twice.Apps[0].BackupAsset
	restored := vault.ResolveReference(ref, "git@github.com:team/unlisted.git")
	if restored == nil || restored.APIURL != a.APIURL || restored.SHA256 != a.SHA256 || a.AssetName != "private-app-name.zip" {
		t.Fatal("lost original receipt or configured scope")
	}
	if vault.ResolveReference(ref, "https://github.com/team/other.git") != nil {
		t.Fatal("different repository accepted")
	}
	ref.AssetID++
	if vault.ResolveReference(ref, "https://github.com/team/unlisted.git") != nil {
		t.Fatal("different backup accepted")
	}
}
