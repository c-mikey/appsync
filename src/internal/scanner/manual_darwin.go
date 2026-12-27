//go:build darwin

package scanner

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

func InspectManualEntries(ctx context.Context, paths []string) map[string]model.AppEntry {
	out := make(map[string]model.AppEntry)
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".app") {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || isMacSystemBundlePath(path) || isMacSystemBundlePath(real) {
			continue
		}
		app, _ := inspectMacAppBundle(ctx, path, real, "", model.NowRFC3339())
		if app.AppID != "" {
			out[path] = app
		}
	}
	return out
}
