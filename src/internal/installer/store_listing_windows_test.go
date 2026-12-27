package installer

import (
	"context"
	"errors"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestMicrosoftStoreHandOffNeverReportsInstallation(t *testing.T) {
	app := model.AppEntry{InstallKind: model.InstallKindMSIX, AppID: "msix.openai.codex_2p2nqsd0c76g0",
		Source: model.SourceInfo{Kind: "msix", ResolvedBy: "msix_store", MSIXFamily: "OpenAI.Codex_2p2nqsd0c76g0"}}
	mgr := NewManager(t.TempDir())
	mgr.state.Tasks = []InstallTask{{AppID: app.AppID, Status: StatusQueued}}
	job := installJob{app: app, ctx: t.Context(), manager: mgr, channel: "microsoft_store"}
	var calls int
	open := func(uri string) error {
		calls++
		if uri != "ms-windows-store://pdp/?ProductId=9PLM9XGG6VKS" {
			t.Fatal(uri)
		}
		return nil
	}
	result := job.openStoreListing(open)
	if result.status != StatusOpenedStore || result.needsVerification || !terminalStatus(result.status) {
		t.Fatal(result)
	}
	mgr.finishTask(0, result.status, result.message)
	if got := mgr.GetState(); got.Completed != 1 || got.Failed != 0 || got.Succeeded != 0 || got.Tasks[0].Progress != 0 {
		t.Fatal(got)
	}
	if rejected := job.openStoreListing(func(string) error { return errors.New("Store unavailable") }); rejected.status != StatusFailed {
		t.Fatal(rejected)
	}
	job.authorize = func(context.Context, model.AppEntry) error { return errors.New("snapshot changed") }
	if stale := job.openStoreListing(open); stale.status != StatusUnverified || calls != 1 {
		t.Fatal(stale)
	}
	job.app.Source.MSIXFamily = "different"
	if unsafe := job.openStoreListing(open); unsafe.status != StatusFailed || calls != 1 {
		t.Fatal(unsafe)
	}
}
