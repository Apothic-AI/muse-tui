package acp

// doneChan is an already-closed channel, for a client that has no child and so no
// stderr pump to wait for.
func doneChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}
