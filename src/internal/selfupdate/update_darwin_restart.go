//go:build darwin

package selfupdate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const macRestartScript = `
set -u
old=$1
relative=$2
app=$APPSYNC_UPDATE_TARGET
backup=$app.old
pending=$app.update-pending
stage=$APPSYNC_UPDATE_STAGE
ready=$APPSYNC_UPDATE_READY

kill -0 "$old" 2>/dev/null || exit 10
printf '%s\n' APPSYNC_RESTART_BOUND
i=0
while kill -0 "$old" 2>/dev/null; do
  [ "$i" -lt 200 ] || exit 11
  /bin/sleep 0.15
  i=$((i+1))
done

matches_hash() {
  result=$(/usr/bin/shasum -a 256 -- "$1" 2>/dev/null) || return 1
  [ "${result%% *}" = "$2" ]
}

restore_backup() {
  matches_hash "$app/$relative" "$APPSYNC_UPDATE_NEW_SHA" || return 1
  matches_hash "$backup/$relative" "$APPSYNC_UPDATE_OLD_SHA" || return 1
  failed=$stage/failed.app
  [ ! -e "$failed" ] || return 1
  /bin/mv "$app" "$failed" || return 1
  if ! /bin/mv "$backup" "$app"; then
    /bin/mv "$failed" "$app"
    return 1
  fi
  unset APPSYNC_UPDATE_READY
  "$app/$relative" </dev/null >/dev/null 2>&1 &
  /bin/rm -rf -- "$failed"
  /bin/rm -f -- "$pending"
  /bin/rmdir "$stage"
}

matches_hash "$app/$relative" "$APPSYNC_UPDATE_NEW_SHA" || exit 13
cd "${app%/*}" || exit 13
"$app/$relative" </dev/null >/dev/null 2>&1 &
next=$!
i=0
while [ "$i" -lt 400 ]; do
  if [ -f "$ready" ]; then
    if matches_hash "$backup/$relative" "$APPSYNC_UPDATE_OLD_SHA"; then
      /bin/rm -rf -- "$backup" || exit 17
      /bin/rm -f -- "$pending" "$ready"
      /bin/rmdir "$stage"
    fi
    exit 0
  fi
  if ! kill -0 "$next" 2>/dev/null; then
    if ! wait "$next"; then restore_backup; fi
    exit 15
  fi
  /bin/sleep 0.15
  i=$((i+1))
done
exit 16
`

func startMacRestart(h updateHandoff, relative, priorSHA, nextSHA string) error {
	cmd := exec.Command("/bin/sh", "-c", macRestartScript, "appsync-restart", strconv.Itoa(os.Getpid()), relative)
	cmd.Dir = filepath.Dir(h.target)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = append(os.Environ(),
		"APPSYNC_UPDATE_TARGET="+h.target, "APPSYNC_UPDATE_STAGE="+h.stage, "APPSYNC_UPDATE_READY="+h.ready(),
		"APPSYNC_UPDATE_OLD_SHA="+priorSHA, "APPSYNC_UPDATE_NEW_SHA="+nextSHA,
	)
	return startRestartHelper(cmd)
}

func applyMacReplacement(h updateHandoff, staged string) error {
	if err := unix.RenamexNp(h.target, staged, unix.RENAME_SWAP); err != nil {
		return fmt.Errorf("无法替换应用：%w", err)
	}
	if err := unix.RenamexNp(staged, h.backup(), unix.RENAME_EXCL); err != nil {
		if restoreErr := unix.RenamexNp(h.target, staged, unix.RENAME_SWAP); restoreErr != nil {
			return fmt.Errorf("无法恢复旧应用，旧版保存在 %s：%w", staged, restoreErr)
		}
		return fmt.Errorf("无法保留旧版备份，已恢复原应用：%w", err)
	}
	return nil
}

func restoreMacReplacement(h updateHandoff) error {
	if err := unix.RenamexNp(h.target, h.backup(), unix.RENAME_SWAP); err != nil {
		return err
	}
	return unix.RenamexNp(h.backup(), filepath.Join(h.stage, "failed.app"), unix.RENAME_EXCL)
}
