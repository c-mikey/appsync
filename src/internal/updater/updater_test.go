package updater

import "testing"

func TestCompareSemver(t *testing.T) {
	if CompareSemver("v1.8.4", "1.8.3") <= 0 {
		t.Fatal("expected v1.8.4 > 1.8.3")
	}
	if CompareSemver("1.10.0", "1.9.9") <= 0 {
		t.Fatal("expected 1.10.0 > 1.9.9")
	}
	if CompareSemver("2.0.0", "2.0.0") != 0 {
		t.Fatal("expected equal versions")
	}
}
