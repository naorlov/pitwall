package garage

import (
	"os/exec"
	"strings"
)

// thinSnapshots has Time Machine thin the local snapshots as far as it will, which gives back the
// space of the files deleted since they were taken. It needs no password.
var thinSnapshots = func() (string, error) {
	output, err := exec.Command("tmutil", "thinlocalsnapshots", "/", "999999999999", "4").CombinedOutput()
	return strings.TrimSpace(string(output)), err
}
