package syncer

import "testing"

func TestLocalOnlyWebLocationsStayOnTheirOriginalPC(t *testing.T) {
	for _, raw := range []string{"https://localhost/path", "https://internal/installer", "https://desk.local./dl", "https://storage.LAN/software",
		"https://nas.home.arpa/release", "https://192.168.50.4/download", "https://100.90.80.70/", "https://127.1/example",
		"https://[::1]/", "https://[fe80::1%25eth0]/", "https://desktop.tail.ts.net/download", "https://app.example.org:8765/settings"} {
		if got := shareableWebURL(raw); got != "" {
			t.Errorf("shared local URL %q as %q", raw, got)
		}
	}
	for _, raw := range []string{"https://github.com/org/app/releases", "https://www.example.org:443/download", "https://www.google.com/chrome/"} {
		if got := shareableWebURL(raw); got != raw {
			t.Errorf("lost public page %q", raw)
		}
	}
}
