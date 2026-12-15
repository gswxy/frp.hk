//go:build android || ios || frphk_mobile

// Mobile enrollment authorizes a mesh endpoint only. Exclude WebRTC and
// the HTTP provider from the native library, including its local dialer.
package client

func newWebProvider(*Client) browserProvider { return nil }
