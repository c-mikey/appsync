//go:build windows

package config

import (
	"syscall"
	"unsafe"
)

var (
	dllCrypt32       = syscall.NewLazyDLL("crypt32.dll")
	dllKernel32      = syscall.NewLazyDLL("kernel32.dll")
	procCryptProtect = dllCrypt32.NewProc("CryptProtectData")
	procCryptUnprot  = dllCrypt32.NewProc("CryptUnprotectData")
	procLocalFree    = dllKernel32.NewProc("LocalFree")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func newBlob(d []byte) *dataBlob {
	if len(d) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{
		pbData: &d[0],
		cbData: uint32(len(d)),
	}
}

func (b *dataBlob) toByteArray() []byte {
	d := make([]byte, b.cbData)
	copy(d, unsafe.Slice(b.pbData, b.cbData))
	return d
}

func dpapiEncrypt(data []byte) ([]byte, error) {
	var outBlob dataBlob
	r, _, err := procCryptProtect.Call(
		uintptr(unsafe.Pointer(newBlob(data))),
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	return outBlob.toByteArray(), nil
}

func dpapiDecrypt(data []byte) ([]byte, error) {
	var outBlob dataBlob
	r, _, err := procCryptUnprot.Call(
		uintptr(unsafe.Pointer(newBlob(data))),
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	return outBlob.toByteArray(), nil
}
