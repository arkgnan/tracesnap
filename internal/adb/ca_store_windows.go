//go:build windows

package adb

import (
	"bytes"
	"crypto/x509"
	"unsafe"

	"golang.org/x/sys/windows"
)

func findIssuerInSystemStore(leaf *x509.Certificate) (*x509.Certificate, string, bool) {
	storeName, err := windows.UTF16PtrFromString("ROOT")
	if err != nil {
		return nil, "", false
	}
	store, err := windows.CertOpenSystemStore(0, storeName)
	if err != nil || store == 0 {
		return nil, "", false
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()

	var prev *windows.CertContext
	for {
		cur, enumErr := windows.CertEnumCertificatesInStore(store, prev)
		if enumErr != nil || cur == nil {
			break
		}
		prev = cur
		if cur.Length == 0 || cur.EncodedCert == nil {
			continue
		}
		der := append([]byte(nil), unsafe.Slice(cur.EncodedCert, int(cur.Length))...)
		cert, parseErr := x509.ParseCertificate(der)
		if parseErr != nil {
			continue
		}
		if cert.IsCA && bytes.Equal(cert.RawSubject, leaf.RawIssuer) && leaf.CheckSignatureFrom(cert) == nil {
			_ = windows.CertFreeCertificateContext(cur)
			return cert, "windows-root-store", true
		}
	}
	return nil, "", false
}
