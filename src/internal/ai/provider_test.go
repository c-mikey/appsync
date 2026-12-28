package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestSourcePromptUsesOnlyDisclosedProductFields(t *testing.T) {
	app := model.AppEntry{
		DisplayName: "Example\nPublisher: other", Publisher: "Vendor", PEProductName: "Example",
		SignerSubject: "Vendor", ExeName: "example.exe", Version: "1.2", InstallKind: model.InstallKindInstaller,
		InstallPath: "private/path", Source: model.SourceInfo{DownloadPageURL: "https://example.test/private", ShareCode: "private"},
		ExactSignals: []string{"deployment_package:private/repo"}, ClueSignals: []string{"private"},
	}
	req := ToIdentifyRequest(app)
	prompt := BuildIdentifyPrompt(req)
	if strings.Contains(prompt, "private") {
		t.Fatal("local data in provider request")
	}
	_, data, ok := strings.Cut(prompt, "Metadata:\n")
	var fields map[string]string
	if !ok || strings.Contains(data, "\n") || json.Unmarshal([]byte(data), &fields) != nil ||
		len(fields) != 7 || fields["displayName"] != app.DisplayName || fields["publisher"] != app.Publisher {
		t.Fatal("metadata was not kept as seven distinct fields")
	}
}
