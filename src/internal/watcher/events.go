package watcher

// GetCapturedEvent only returns a record explicitly selected by the user.
func (e *Engine) GetCapturedEvent(id string) (CapturedEvent, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, ev := range e.events {
		if id != "" && id == ev.ID && ev.Status != "dismissed" {
			return ev, true
		}
	}
	return CapturedEvent{}, false
}
