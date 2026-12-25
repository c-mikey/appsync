//go:build windows

package scanner

import "testing"

func TestMSIXInventoryUsesRegisteredFamilyAndStartApps(t *testing.T) {
	const family = "Example.Editor_abcdefghijklm"
	installed := msixPackageRecord{
		Name: "Example.Editor", Family: family, Version: "2.10.0.0", Status: "Ok",
		InstallLocation: `D:\WindowsApps\Example.Editor_2.10.0.0_x64__abcdefghijklm`,
		Logos:           map[string]string{"app": `Assets\Editor.png`, "ahelper": `Assets\Helper.png`},
		SignatureKind:   "Developer", DisplayName: "ms-resource:AppName", PublisherDisplayName: "示例公司",
	}
	older := installed
	older.Version = "2.9.0.0"
	otherFamily := installed
	otherFamily.Family = "Example.Editor_zyxwvutsrqpon"
	inventory := msixInventory{
		Packages: []msixPackageRecord{installed, older, otherFamily},
		StartApps: []msixStartApp{
			{Name: "编辑器助手", AppID: family + "!AHelper"},
			{Name: "示例编辑器", AppID: family + "!App"},
			{Name: "Unpackaged", AppID: "Example.Editor"},
			{Name: "Invalid AUMID", AppID: otherFamily.Family + "!App!Helper"},
		},
	}
	runs := map[string]int{
		"example.editor_abcdefghijklm!ahelper": 3,
		"example.editor_abcdefghijklm!app":     5,
		"example.editor_zyxwvutsrqpon!app":     20,
	}
	got := inventory.launchablePackages(`C:\Windows`, runs)
	want := msixPackage{Name: "示例编辑器", StartID: family + "!App", Family: family, Version: "2.10.0.0", Publisher: "示例公司", SignatureKind: "Developer", UserAssistRuns: 5,
		Logo: installed.InstallLocation + `\Assets\Editor.png`}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
	installed.Logos["app"] = `..\another-package\icon.png`
	if inventory.launchablePackages(`C:\Windows`, runs)[0].Logo != "" {
		t.Fatal("package icon must stay inside the matched installation")
	}
}

func TestMSIXInventoryFiltersNonAppPackages(t *testing.T) {
	const family = "Example.App_abcdefghijklm"
	for _, test := range []struct {
		name   string
		modify func(*msixPackageRecord)
	}{
		{"framework", func(pkg *msixPackageRecord) { pkg.Framework = true }},
		{"resource", func(pkg *msixPackageRecord) { pkg.Resource = true }},
		{"non-removable", func(pkg *msixPackageRecord) { pkg.NonRemovable = true }},
		{"staged", func(pkg *msixPackageRecord) { pkg.PartiallyStaged = true }},
		{"development folder", func(pkg *msixPackageRecord) { pkg.DevelopmentMode = true }},
		{"unavailable", func(pkg *msixPackageRecord) { pkg.Status = "NeedsRemediation" }},
		{"System signature", func(pkg *msixPackageRecord) { pkg.SignatureKind = "System" }},
		{"Windows directory", func(pkg *msixPackageRecord) { pkg.InstallLocation = `C:\WINDOWS\SystemApps\Example.App` }},
		{"unresolved path", func(pkg *msixPackageRecord) { pkg.InstallLocation = "" }},
		{"store infrastructure", func(pkg *msixPackageRecord) {
			pkg.Name, pkg.Family = "Microsoft.WindowsStore", "Microsoft.WindowsStore_8wekyb3d8bbwe"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pkg := msixPackageRecord{
				Name: "Example.App", Family: family, Version: "1.0.0.0", Status: "Ok",
				InstallLocation: `C:\Program Files\WindowsApps\Example.App_1.0.0.0_x64__abcdefghijklm`,
				SignatureKind:   "Store",
			}
			test.modify(&pkg)
			inventory := msixInventory{
				Packages:  []msixPackageRecord{pkg},
				StartApps: []msixStartApp{{Name: "Example App", AppID: pkg.Family + "!App"}},
			}
			if got := inventory.launchablePackages(`C:\Windows`, nil); len(got) != 0 {
				t.Fatalf("non-app package entered the inventory: %+v", got)
			}
		})
	}
}
