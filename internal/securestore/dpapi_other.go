//go:build !windows

package securestore

import "errors"

var ErrUnsupported = errors.New("secure local storage is only implemented for Windows")

func Protect([]byte) ([]byte, error)   { return nil, ErrUnsupported }
func Unprotect([]byte) ([]byte, error) { return nil, ErrUnsupported }
