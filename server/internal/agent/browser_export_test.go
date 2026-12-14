package agent

import "time"

// SetBrowserWait shortens how long a browser tool call waits for the desktop (tests); the result puts it back.
func SetBrowserWait(wait time.Duration) func() {
	before := browserWait
	browserWait = wait
	return func() { browserWait = before }
}
