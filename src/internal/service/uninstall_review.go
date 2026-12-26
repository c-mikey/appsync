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

type uninstallConfirmation struct {
	id       string
	meta     scanner.LocalAppMeta
	target   uninstaller.UninstallTarget
	portable bool
	expires  time.Time
}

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
