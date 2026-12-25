package installer

import (
	"strings"
	"testing"
)

func TestResolveWingetCatalogVersion(t *testing.T) {
	const id = "Example.Product"
	const table = "已找到 示例产品 [Example.Product]\r\n版本\r\n-------------\r\n"
	for _, test := range []struct{ name, output, requested, want string }{
		{"exact version", table + "1.2.3\n1.2.3.0\n", "1.2.3", "1.2.3"},
		{"unique numeric alias", table + "1.2.3\n2.0.0\n", "1.2.3.0", "1.2.3"},
		{"ambiguous numeric aliases", table + "1.2.3\n1.2.3.0\n", "v1.2.3", ""},
		{"missing version", table + "2.0.0\n", "1.2.3", ""},
		{"different channel", table + "1.2.3  preview\n", "1.2.3", ""},
		{"different build", table + "1.2.3+EMEA\n", "1.2.3+US", ""},
		{"exact pre-release spelling", table + "1.2.3-Preview\n", "1.2.3-Preview", "1.2.3-Preview"},
		{"different product", strings.Replace(table, id, "Example.Other", 1) + "1.2.3\n", "1.2.3", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolveWingetVersion(test.output, id, test.requested); got != test.want {
				t.Fatalf("output version = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWinGetShowConfirmsAnApplicableInstaller(t *testing.T) {
	const id = "Example.Product"
	const version = "1.2.3"
	const identity = "已找到 示例产品 [Example.Product]\n"
	const manifest = identity + "版本: " + version + "\n发布者: 示例\n安装程序:\n"
	sha := "  安装程序 SHA256: " + strings.Repeat("a", 64) + "\n"
	if !matchesWingetInstaller(manifest+sha, id, version) {
		t.Fatal("rejected the matching package with an installer hash")
	}
	for _, output := range []string{manifest, manifest + "无适用安装程序\n",
		strings.Replace(manifest+sha, version, "1.2.4", 1), strings.Replace(manifest+sha, id, "Example.Other", 1)} {
		if matchesWingetInstaller(output, id, version) {
			t.Fatalf("accepted unconfirmed manifest: %q", output)
		}
	}
}

func TestWinGetUpgradeMatchesInstalledPackageAndVersion(t *testing.T) {
	const id = "Example.Product"
	const table = "名称          ID          版本      可用   源\n---------------------------------------------------\n"
	const row = "Localized Product 名称 Example.Product 1.2.3  1.2.4  winget\n"
	for _, test := range []struct {
		name, output, want string
		shouldFail         bool
	}{
		{"matching local package", table + row, "1.2.4", false},
		{"single-source shorter output", table + strings.Replace(row, "winget", "", 1), "1.2.4", false},
		{"no available upgrade", "没有找到更新", "", false},
		{"package does not match", table + strings.Replace(row, id, "Example.Other", 1), "", false},
		{"installed version does not match", table + strings.Replace(row, "1.2.3", "1.2.2", 1), "", true},
		{"ambiguous installation", table + row + row, "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := wingetUpgradeFromOutput(test.output, id, "1.2.3.0")
			if got != test.want || (err != nil) != test.shouldFail {
				t.Fatalf("available version = %q (%v), want %q", got, err, test.want)
			}
		})
	}
}
