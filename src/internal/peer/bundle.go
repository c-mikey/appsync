package peer

import (
	"encoding/json"
	"fmt"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/syncer"
)

// PeerBundle 双机配对交换的完整加密数据包：包含软件清单 + 紧凑真实图标缓存（向后兼容旧版纯 Manifest）
type PeerBundle struct {
	Manifest model.MachineManifest `json:"manifest"`
	Icons    map[string]string     `json:"icons,omitempty"` // appId -> data:image/png;base64,...
	Fresh    bool                  `json:"fresh,omitempty"`
	LAN      *LANPairing           `json:"lan,omitempty"`
}

type LANPairing struct {
	Port  int    `json:"port,omitempty"`
	Token string `json:"token,omitempty"`
}

// IncomingPeerEvent 记录另一台电脑主动连入并完成双向握手时的事件（供前端实时刷新与提示）
type IncomingPeerEvent struct {
	Seq         int64  `json:"seq"`
	MachineID   string `json:"machineId"`
	MachineName string `json:"machineName"`
	AppCount    int    `json:"appCount"`
	IconCount   int    `json:"iconCount"`
	Mode        string `json:"mode"` // lan_direct | public_relay
	PairedAt    string `json:"pairedAt"`
}

// MarshalPeerBundle 序列化 PeerBundle
func MarshalPeerBundle(manifest model.MachineManifest, icons map[string]string) ([]byte, error) {
	manifest = syncer.ShareableManifest(manifest)
	return json.Marshal(PeerBundle{
		Manifest: manifest,
		Icons:    manifestIcons(manifest, icons),
	})
}

// UnmarshalPeerBundle 反序列化 PeerBundle，同时兼容旧版客户端直接发送的纯 MachineManifest JSON
func UnmarshalPeerBundle(raw []byte) (*PeerBundle, error) {
	var bundle PeerBundle
	if err := json.Unmarshal(raw, &bundle); err == nil && bundle.Manifest.MachineID != "" {
		if !syncer.ValidMachineID(bundle.Manifest.MachineID) {
			return nil, fmt.Errorf("对方设备标识无效")
		}
		bundle.Manifest = syncer.ShareableManifest(bundle.Manifest)
		bundle.Icons = manifestIcons(bundle.Manifest, bundle.Icons)
		return &bundle, nil
	}
	var legacy model.MachineManifest
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, fmt.Errorf("解析对方清单 JSON 失败: %w", err)
	}
	if !syncer.ValidMachineID(legacy.MachineID) {
		return nil, fmt.Errorf("对方设备标识无效")
	}
	return &PeerBundle{Manifest: syncer.ShareableManifest(legacy)}, nil
}
