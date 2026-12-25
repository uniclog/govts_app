package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenewedCertificateWorksWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	write := func(path, kind string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	issue := func(serial int64) (cert, key []byte) {
		t.Helper()
		private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
		if cert, err = x509.CreateCertificate(rand.Reader, template, template, private.Public(), private); err != nil {
			t.Fatal(err)
		}
		if key, err = x509.MarshalPKCS8PrivateKey(private); err != nil {
			t.Fatal(err)
		}
		return cert, key
	}
	if _, err := loadCertificate(certPath, keyPath); err == nil {
		t.Fatal("started without a certificate")
	}
	cert, key := issue(1)
	write(certPath, "CERTIFICATE", cert)
	write(keyPath, "PRIVATE KEY", key)
	files, err := loadCertificate(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	listener := server.Listener
	server.Config.TLSConfig = &tls.Config{GetCertificate: files.get}
	go server.Config.ServeTLS(listener, "", "")
	defer server.Config.Close()
	expect := func(when string, serial int64) {
		t.Helper()
		conn, err := tls.Dial("tcp", listener.Addr().String(), &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if got := conn.ConnectionState().PeerCertificates[0].SerialNumber.Int64(); got != serial {
			t.Errorf("%s: certificate %d, want %d", when, got, serial)
		}
	}
	later := func() {
		files.mu.Lock()
		files.checked = time.Time{}
		files.mu.Unlock()
	}
	expect("at the start", 1)
	cert, key = issue(2)
	write(certPath, "CERTIFICATE", cert)
	later()
	expect("with the new certificate and the old key", 1)
	write(keyPath, "PRIVATE KEY", key)
	expect("before the next check", 1)
	later()
	expect("after the renewal", 2)
}
