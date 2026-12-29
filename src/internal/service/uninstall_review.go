package service

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/uninstaller"
)

var errUninstallTargetChanged = errors.New("安装目标已变化，请重新核对卸载方案")
var errUninstallConfirmationExpired = errors.New("卸载确认已失效，请重新核对卸载方案")

const cleanupPreviewTTL = 15 * time.Minute

type uninstallConfirmation struct {
	id       string
	meta     scanner.LocalAppMeta
	target   uninstaller.UninstallTarget
	portable bool
	expires  time.Time
}

type cleanupExecutor func(context.Context, string, string, []uninstaller.LeftoverItem, []string, func(uninstaller.LeftoverItem) error) uninstaller.CleanResult

// GetUninstallPlan issues a confirmation only for an actionable preview. The
// desktop has a single uninstall dialog, so only the latest preview is stored.
func (s *AppService) GetUninstallPlan(appID string) (*uninstaller.UninstallPlan, error) {
	s.mu.Lock()
	s.uninstallReviewRevision++
	revision := s.uninstallReviewRevision
	s.pendingUninstall = uninstallConfirmation{}
	s.mu.Unlock()
	meta, err := s.getMeta(appID)
	if err != nil {
		return nil, err
	}
	root, dirs, err := s.cleanupRoots()
	if err != nil {
		return nil, err
	}
	roots := append([]string{root}, dirs...)
	plan := uninstaller.BuildPlan(meta, roots...)
	portable := plan.RecommendedFlow == "portable_direct_scan"
	if !plan.HasUninstaller && !portable {
		return &plan, nil
	}
	target, err := uninstaller.CaptureUninstallTarget(context.Background(), meta, &plan, roots...)
	if errors.Is(err, uninstaller.ErrMissingUninstaller) {
		plan.RecommendedFlow = "unavailable"
		plan.HasUninstaller, plan.QuietUninstaller, plan.UninstallCmd = false, false, ""
		plan.UnavailableReason = "原卸载程序已缺失或无法访问。请在 Windows 设置中尝试修复，或用同版本的官方安装包修复后再核对。"
		plan.CanOpenInstalledApps = true
		return &plan, nil
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.uninstallReviewRevision {
		return nil, errUninstallConfirmationExpired
	}
	if !s.uninstallContextCurrentLocked(meta) {
		return nil, errUninstallTargetChanged
	}
	plan.ConfirmationID = rand.Text()
	s.pendingUninstall = uninstallConfirmation{
		id: plan.ConfirmationID, meta: meta, target: target, portable: portable, expires: time.Now().Add(15 * time.Minute),
	}
	return &plan, nil
}

func sameUninstallContext(a, b scanner.LocalAppMeta) bool {
	return sameCleanupContext(a, b) && uninstaller.SameUninstallMetadata(a, b)
}

// Called with s.mu held.
func (s *AppService) uninstallContextCurrentLocked(meta scanner.LocalAppMeta) bool {
	current, ok := s.localMeta[meta.AppID]
	return ok && sameUninstallContext(current, meta)
}

func (s *AppService) consumeUninstallConfirmation(appID, id string, portable bool) (uninstallConfirmation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	confirmation := s.pendingUninstall
	if id == "" || id != confirmation.id || appID != confirmation.meta.AppID || portable != confirmation.portable {
		return uninstallConfirmation{}, errUninstallConfirmationExpired
	}
	s.pendingUninstall = uninstallConfirmation{}
	if !time.Now().Before(confirmation.expires) {
		return uninstallConfirmation{}, errUninstallConfirmationExpired
	}
	if !s.uninstallContextCurrentLocked(confirmation.meta) {
		return uninstallConfirmation{}, errUninstallTargetChanged
	}
	return confirmation, nil
}

func (s *AppService) recheckUninstallConfirmation(appID, id string, portable bool) (uninstallConfirmation, error) {
	confirmation, err := s.consumeUninstallConfirmation(appID, id, portable)
	if err != nil {
		return uninstallConfirmation{}, err
	}
	if _, err := s.ScanLocalApps(); err != nil {
		return uninstallConfirmation{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.uninstallContextCurrentLocked(confirmation.meta) {
		return uninstallConfirmation{}, errUninstallTargetChanged
	}
	return confirmation, nil
}

// Called with cleanupMu held after the confirmed uninstaller exits.
func (s *AppService) startCleanupReview(meta scanner.LocalAppMeta, result *uninstaller.StandardUninstallResult) {
	if result.Skipped || (!result.Success && !result.ReviewPending) || !uninstaller.CanScanLeftovers(meta) {
		return
	}
	if result.Success {
		if err := uninstaller.VerifyRemoved(meta); err != nil {
			result.Success = false
			result.ReviewPending = true
			result.Message = err.Error()
		}
	}
	s.cleanup = cleanupSession{id: meta.AppID, meta: meta, expires: time.Now().Add(cleanupPreviewTTL)}
}

// A submitted preview cannot be replayed, including after partial failure.
// The cleanup session remains available for a freshly reviewed selection.
func (s *AppService) takeCleanupPreview(items []uninstaller.LeftoverItem) ([]uninstaller.LeftoverItem, error) {
	preview := s.cleanup.preview
	if err := uninstaller.ValidatePreview(items, preview); err != nil {
		return nil, err
	}
	s.cleanup.preview = nil
	return preview, nil
}
