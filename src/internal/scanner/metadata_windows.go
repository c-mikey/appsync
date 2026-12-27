//go:build windows

package scanner

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func readNativePEMetadata(path string) (peMeta, bool) {
	// The System32 reader can merge language-specific .mui satellites, and
	// Windows PowerShell can select a different one from the Go process.
	if !filepath.IsAbs(path) || inWindowsDirectory(windowsPathKey(path)) {
		return peMeta{}, false
	}
	meta, ok := readWindowsVersionResource(path)
	if !ok || strings.HasSuffix(strings.ToLower(meta.OriginalFilename), ".mui") {
		return peMeta{}, false
	}
	meta.Signer, meta.SigStatus, ok = readWindowsEmbeddedSigner(path)
	return meta, ok
}

// WindowsProductMatches checks the product edition of an already signed file.
// It does not authorize execution or replace signature verification.
func WindowsProductMatches(path, product, company, version string) bool {
	meta, ok := readWindowsVersionResource(path)
	return ok && product != "" && company != "" && version != "" &&
		meta.ProductName == product && meta.CompanyName == company && meta.ProductVersion == version
}

func readWindowsVersionResource(path string) (peMeta, bool) {
	var handle windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &handle)
	if err != nil {
		// A file without a version resource can still have an embedded signer.
		switch err {
		case windows.ERROR_RESOURCE_DATA_NOT_FOUND, windows.ERROR_RESOURCE_TYPE_NOT_FOUND, windows.ERROR_RESOURCE_NAME_NOT_FOUND:
			return peMeta{}, true
		}
		return peMeta{}, false
	}
	if size == 0 || size > 16<<20 {
		return peMeta{}, false
	}
	block := make([]byte, size)
	if windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&block[0])) != nil {
		return peMeta{}, false
	}
	// Windows PowerShell's FileVersionInfo prefers the first translated
	// table, then tries the same English codepages if FileVersion is absent.
	translation := uint32(0x040904E4)
	var value unsafe.Pointer
	var n uint32
	if windows.VerQueryValue(unsafe.Pointer(&block[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&value), &n) == nil {
		if n != 4 || !withinVersionBuffer(block, value, 4) {
			return peMeta{}, false
		}
		languageAndCodePage := unsafe.Slice((*uint16)(value), 2)
		// Neutral translations can select different version resources in the
		// .NET reader. Keep the established result when selection is uncertain.
		if languageAndCodePage[0] == 0 {
			return peMeta{}, false
		}
		translation = uint32(languageAndCodePage[0])<<16 | uint32(languageAndCodePage[1])
	}
	for i, table := range [...]uint32{translation, 0x040904B0, 0x040904E4, 0x04090000} {
		if i > 0 && table == translation {
			continue
		}
		prefix := fmt.Sprintf(`\StringFileInfo\%08X\`, table)
		fileVersion, ok := readVersionString(block, prefix+"FileVersion")
		if !ok {
			return peMeta{}, false
		}
		if fileVersion == "" {
			continue
		}
		var meta peMeta
		for _, field := range [...]struct {
			name  string
			value *string
		}{
			{"ProductName", &meta.ProductName}, {"CompanyName", &meta.CompanyName},
			{"FileDescription", &meta.FileDescription}, {"OriginalFilename", &meta.OriginalFilename},
			{"ProductVersion", &meta.ProductVersion},
		} {
			*field.value, ok = readVersionString(block, prefix+field.name)
			if !ok {
				return peMeta{}, false
			}
		}
		return meta, true
	}
	// A real resource with no usable version table needs the proven reader.
	return peMeta{}, false
}

func readVersionString(block []byte, field string) (string, bool) {
	var value unsafe.Pointer
	var n uint32
	if windows.VerQueryValue(unsafe.Pointer(&block[0]), field, unsafe.Pointer(&value), &n) != nil {
		return "", true
	}
	if n == 0 {
		return "", true
	}
	if !withinVersionBuffer(block, value, uint64(n)*2) {
		return "", false
	}
	text := windows.UTF16ToString(unsafe.Slice((*uint16)(value), n))
	runtime.KeepAlive(block)
	return text, true
}

func withinVersionBuffer(block []byte, value unsafe.Pointer, size uint64) bool {
	base, start := uintptr(unsafe.Pointer(&block[0])), uintptr(value)
	return start >= base && uint64(start-base) <= uint64(len(block)) && size <= uint64(len(block))-uint64(start-base)
}

var (
	metadataCrypt32  = windows.NewLazySystemDLL("crypt32.dll")
	cryptMsgGetParam = metadataCrypt32.NewProc("CryptMsgGetParam")
	cryptMsgClose    = metadataCrypt32.NewProc("CryptMsgClose")
)

const (
	cmsgSignerCountParam    = 5
	cmsgSignerCertInfoParam = 7
)

func readWindowsEmbeddedSigner(path string) (signer, status string, ok bool) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", "", false
	}
	var encoding uint32
	var store, message windows.Handle
	err = windows.CryptQueryObject(windows.CERT_QUERY_OBJECT_FILE, unsafe.Pointer(pathPtr),
		windows.CERT_QUERY_CONTENT_FLAG_PKCS7_SIGNED_EMBED, windows.CERT_QUERY_FORMAT_FLAG_BINARY, 0,
		&encoding, nil, nil, &store, &message, nil)
	if err != nil {
		if errors.Is(err, syscall.Errno(windows.CRYPT_E_NO_MATCH)) || errors.Is(err, syscall.Errno(windows.TRUST_E_NOSIGNATURE)) {
			return "", "NotSigned", true
		}
		return "", "", false
	}
	defer windows.CertCloseStore(store, 0)
	defer cryptMsgClose.Call(uintptr(message))
	var signerCount uint32
	size := uint32(unsafe.Sizeof(signerCount))
	got, _, _ := cryptMsgGetParam.Call(uintptr(message), cmsgSignerCountParam, 0,
		uintptr(unsafe.Pointer(&signerCount)), uintptr(unsafe.Pointer(&size)))
	if got == 0 || signerCount != 1 {
		return "", "", false
	}
	size = 0
	got, _, _ = cryptMsgGetParam.Call(uintptr(message), cmsgSignerCertInfoParam, 0, 0, uintptr(unsafe.Pointer(&size)))
	if got == 0 || uintptr(size) < unsafe.Sizeof(windows.CertInfo{}) || size > 1<<20 {
		return "", "", false
	}
	info := make([]byte, size)
	got, _, _ = cryptMsgGetParam.Call(uintptr(message), cmsgSignerCertInfoParam, 0,
		uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&size)))
	if got == 0 {
		return "", "", false
	}
	// Locate the signer's issuer and serial number from the embedded message.
	// Selecting the first stored certificate could return a CA or timestamper.
	cert, err := windows.CertFindCertificateInStore(store, encoding, 0, windows.CERT_FIND_SUBJECT_CERT, unsafe.Pointer(&info[0]), nil)
	runtime.KeepAlive(info)
	if err != nil {
		return "", "", false
	}
	defer windows.CertFreeCertificateContext(cert)
	chars := windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, nil, 0)
	if chars < 2 || chars > 16<<10 {
		return "", "", false
	}
	name := make([]uint16, chars)
	if windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &name[0], chars) != chars {
		return "", "", false
	}
	return windows.UTF16ToString(name), "SignedOffline", true
}
