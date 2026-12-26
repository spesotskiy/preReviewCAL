//go:build !windows

package navsync

import "os"

func makeDirLink(link, target string) error {
	return os.Symlink(target, link)
}
