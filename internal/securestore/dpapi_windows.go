//go:build windows

package securestore

import (
	"fmt"
	"syscall"
	"unsafe"
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	crypt32            = syscall.NewLazyDLL("crypt32.dll")
	cryptProtectData   = crypt32.NewProc("CryptProtectData")
	cryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	localFree          = kernel32.NewProc("LocalFree")
)

func Protect(data []byte) ([]byte, error) {
	return transform(data, cryptProtectData)
}

func Unprotect(data []byte) ([]byte, error) {
	return transform(data, cryptUnprotectData)
}

func transform(data []byte, procedure *syscall.LazyProc) ([]byte, error) {
	var input dataBlob
	if len(data) > 0 {
		input = dataBlob{cbData: uint32(len(data)), pbData: &data[0]}
	}
	var output dataBlob
	result, _, err := procedure.Call(
		uintptr(unsafe.Pointer(&input)),
		0,
		0,
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&output)),
	)
	if result == 0 {
		return nil, fmt.Errorf("Windows DPAPI failed: %w", err)
	}
	defer localFree.Call(uintptr(unsafe.Pointer(output.pbData)))
	if output.cbData == 0 || output.pbData == nil {
		return []byte{}, nil
	}
	protected := unsafe.Slice(output.pbData, output.cbData)
	return append([]byte(nil), protected...), nil
}
