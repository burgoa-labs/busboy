package core

// PauseHook is nil in every normal build. Tests that drive the real binary
// build it with the bbtesthooks tag, which sets it so a second process can
// act at a named point (for example right before a restore's rename).
var PauseHook func(point, path string)

// Pause marks a point where a race with another process matters. It does
// nothing unless a test build installed PauseHook.
func Pause(point, path string) {
	if PauseHook != nil {
		PauseHook(point, path)
	}
}
