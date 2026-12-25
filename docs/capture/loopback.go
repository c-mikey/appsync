package peer

func RestrictCaptureToLoopback(m *Manager) {
	m.lanHost.listenAddr = "127.0.0.1:0"
	m.lanHost.discovery = false
}
