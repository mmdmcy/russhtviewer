//go:build windows

package main

func subscribeWake() <-chan struct{} {
	return nil
}

func notifySidebar(_ int) {}
