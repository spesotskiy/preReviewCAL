//go:build windows

package navsync

import "os/exec"

// makeDirLink creates an NTFS directory junction. Junctions need no special
// privilege, and Go reports them as irregular entries, the case safePath must refuse.
func makeDirLink(link, target string) error {
	return exec.Command("cmd", "/c", "mklink", "/J", link, target).Run()
}
