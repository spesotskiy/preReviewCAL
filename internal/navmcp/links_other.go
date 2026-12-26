//go:build !windows

package navmcp

import "path/filepath"

// resolveLinks returns the final path of an existing file or directory with
// symbolic links resolved.
func resolveLinks(p string) (string, error) {
	return filepath.EvalSymlinks(p)
}
