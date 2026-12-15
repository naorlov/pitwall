//go:build !darwin

package garage

// thinSnapshots is nil off macOS, which has no Time Machine snapshots to thin.
var thinSnapshots func() (string, error)
