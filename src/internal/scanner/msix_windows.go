//go:build windows

package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type msixPackage struct {
	Name           string
	StartID        string
	Logo           string
	Version        string
	Publisher      string
	Family         string
	SignatureKind  string
	UserAssistRuns int
}

type msixInventory struct {
	Packages  []msixPackageRecord
	StartApps []msixStartApp
}

type msixPackageRecord struct {
	Name                 string
	Version              string
	Publisher            string
	Family               string
	DisplayName          string
	PublisherDisplayName string
	InstallLocation      string
	Logos                map[string]string
	SignatureKind        string
	Status               string
	Framework            bool
	Resource             bool
	NonRemovable         bool
	PartiallyStaged      bool
	DevelopmentMode      bool
}

type msixStartApp struct {
	Name  string
	AppID string
}

func scanMSIXPackages(ctx context.Context, userAssistRuns map[string]int) ([]msixPackage, error) {
	windowsDir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return nil, fmt.Errorf("locate Windows directory: %w", err)
	}

	const script = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$startApps = @(Get-StartApps | Where-Object { $_.AppID -like '*!*' })
$launchableFamilies = @{}
foreach ($app in $startApps) {
  $launchableFamilies[($app.AppID -split '!', 2)[0]] = $true
}

$packages = @(
  Get-AppxPackage -PackageTypeFilter Main | Sort-Object { [version]$_.Version } -Descending | ForEach-Object {
    if ($launchableFamilies.ContainsKey($_.PackageFamilyName)) {
      $properties = $null
      $logos = @{}
      if (!$_.NonRemovable -and $_.SignatureKind -ne 'System') {
        try {
          $package = (Get-AppxPackageManifest -Package $_.PackageFullName).Package
          $properties = $package.Properties
          foreach ($app in $package.Applications.Application) {
            if ($app.Id -and $app.VisualElements.Square44x44Logo) {
              $logos[$app.Id.ToLowerInvariant()] = [string]$app.VisualElements.Square44x44Logo
            }
          }
        } catch {}
      }
      [PSCustomObject]@{
        Name = $_.Name
        Version = $_.Version
        Publisher = $_.Publisher
        Family = $_.PackageFamilyName
        DisplayName = [string]$properties.DisplayName
        PublisherDisplayName = [string]$properties.PublisherDisplayName
        InstallLocation = $_.InstallLocation
        Logos = $logos
        SignatureKind = [string]$_.SignatureKind
        Status = [string]$_.Status
        Framework = $_.IsFramework
        Resource = $_.IsResourcePackage
        NonRemovable = $_.NonRemovable
        PartiallyStaged = $_.IsPartiallyStaged
        DevelopmentMode = $_.IsDevelopmentMode
      }
    }
  }
)
[PSCustomObject]@{ Packages = $packages; StartApps = $startApps } | ConvertTo-Json -Depth 4 -Compress
`
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := hiddenPSCmd(ctx, script).Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("enumerate Windows packages and Start apps: %w", err)
	}

	var inventory msixInventory
	if err := json.Unmarshal(out, &inventory); err != nil {
		return nil, fmt.Errorf("decode Windows package inventory: %w", err)
	}
	if inventory.Packages == nil || inventory.StartApps == nil {
		return nil, errors.New("incomplete Windows package inventory")
	}
	return inventory.launchablePackages(windowsDir, userAssistRuns), nil
}

var (
	msixFamilyPattern = regexp.MustCompile(`^[a-z0-9.-]{3,50}_[a-z0-9]{13}$`)
	msixAppKeyPattern = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)
)

func parseMSIXAppID(appID string) (family, appKey string) {
	family, appKey, ok := strings.Cut(strings.ToLower(strings.TrimSpace(appID)), "!")
	if !ok || !msixFamilyPattern.MatchString(family) || !msixAppKeyPattern.MatchString(appKey) {
		return "", ""
	}
	return family, appKey
}

func (inventory msixInventory) launchablePackages(windowsDir string, userAssistRuns map[string]int) []msixPackage {
	startByFamily := make(map[string][]msixStartApp)
	for _, app := range inventory.StartApps {
		if family, _ := parseMSIXAppID(app.AppID); family != "" {
			startByFamily[family] = append(startByFamily[family], app)
		}
	}

	seen := make(map[string]bool)
	var result []msixPackage
	for _, pkg := range inventory.Packages {
		family := strings.ToLower(pkg.Family)
		startApps := startByFamily[family]
		if len(startApps) == 0 || seen[family] || !pkg.isUserApp(family, windowsDir) {
			continue
		}
		seen[family] = true
		name, startID, runs := packageStartNameAndRuns(pkg, startApps, userAssistRuns)
		_, appKey := parseMSIXAppID(startID)
		var logo string
		if rel := pkg.Logos[appKey]; filepath.IsLocal(rel) && strings.EqualFold(filepath.Ext(rel), ".png") {
			logo = filepath.Join(pkg.InstallLocation, rel)
		}
		result = append(result, msixPackage{
			Logo:           logo,
			Name:           name,
			StartID:        startID,
			Version:        pkg.Version,
			Publisher:      firstNonEmpty(msixDisplayText(pkg.PublisherDisplayName), extractSignerCN(pkg.Publisher)),
			Family:         pkg.Family,
			SignatureKind:  pkg.SignatureKind,
			UserAssistRuns: runs,
		})
	}
	return result
}

func (pkg msixPackageRecord) isUserApp(family, windowsDir string) bool {
	if pkg.Framework || pkg.Resource || pkg.NonRemovable || pkg.PartiallyStaged || pkg.DevelopmentMode ||
		!strings.EqualFold(pkg.Status, "Ok") || strings.EqualFold(pkg.SignatureKind, "System") ||
		!strings.HasPrefix(family, strings.ToLower(pkg.Name)+"_") || !filepath.IsAbs(pkg.InstallLocation) {
		return false
	}
	if rel, err := filepath.Rel(windowsDir, pkg.InstallLocation); err == nil && filepath.IsLocal(rel) {
		return false
	}
	switch family {
	case "microsoft.windowsstore_8wekyb3d8bbwe", "microsoft.storepurchaseapp_8wekyb3d8bbwe",
		"microsoft.desktopappinstaller_8wekyb3d8bbwe", "microsoft.sechealthui_8wekyb3d8bbwe":
		return false
	}
	return true
}

func packageStartNameAndRuns(pkg msixPackageRecord, apps []msixStartApp, userAssistRuns map[string]int) (string, string, int) {
	manifestName := msixDisplayText(pkg.DisplayName)
	var name, selectedID string
	priority, runs := 0, 0
	for _, app := range apps {
		id := strings.ToLower(strings.TrimSpace(app.AppID))
		runs = max(runs, userAssistRuns[id])
		startName := msixDisplayText(app.Name)
		if startName == "" {
			continue
		}
		_, appKey := parseMSIXAppID(id)
		startPriority := 1
		switch {
		case strings.EqualFold(startName, manifestName):
			startPriority = 3
		case appKey == "app" || strings.EqualFold(appKey, pkg.Name):
			startPriority = 2
		}
		if startPriority > priority || (startPriority == priority && id < strings.ToLower(selectedID)) {
			name, selectedID, priority = startName, strings.TrimSpace(app.AppID), startPriority
		}
	}
	return firstNonEmpty(name, manifestName, pkg.Name), selectedID, runs
}

func msixDisplayText(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(strings.ToLower(value), "ms-resource:") {
		return ""
	}
	return value
}
