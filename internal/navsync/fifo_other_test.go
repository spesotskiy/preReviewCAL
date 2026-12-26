//go:build !unix

package navsync

import "errors"

func makeFIFO(string) error {
	return errors.New("named pipes are not created on this platform")
}
