//go:build !windows

package adb

import "crypto/x509"

func findIssuerInSystemStore(leaf *x509.Certificate) (*x509.Certificate, string, bool) {
	return nil, "", false
}
