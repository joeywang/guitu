package proxy

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

// ExitServerTLS is the exit node's side of the tunnel: it shows its own certificate and
// accepts only callers holding one signed by the authority in caPath.
func ExitServerTLS(certPath, keyPath, caPath string) (*tls.Config, error) {
	certificate, pool, err := loadTunnelIdentity(certPath, keyPath, caPath)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{certificate},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS13,
	}, nil
}

// EntryClientTLS is the entry node's side: it shows its own certificate and trusts only an
// exit whose certificate is signed by the authority in caPath.
func EntryClientTLS(certPath, keyPath, caPath string) (*tls.Config, error) {
	certificate, pool, err := loadTunnelIdentity(certPath, keyPath, caPath)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{certificate},
		RootCAs:      pool,
		MinVersion:   tls.VersionTLS13,
	}, nil
}

func loadTunnelIdentity(certPath, keyPath, caPath string) (tls.Certificate, *x509.CertPool, error) {
	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("loading the tunnel certificate: %w", err)
	}
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("reading the tunnel authority: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return tls.Certificate{}, nil, fmt.Errorf("no certificate found in %s", caPath)
	}
	return certificate, pool, nil
}
