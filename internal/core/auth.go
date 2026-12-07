package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"time"

	"KMGo/internal/proto"
)

// Transport security: TLS 1.3 with a throwaway self-signed certificate. The
// certificate is not trusted by itself; instead both sides prove knowledge of
// the shared password with an HMAC over TLS exported keying material, which
// binds the proof to this exact TLS session (a man in the middle has two
// different sessions and cannot relay the proof).

var errAuth = errors.New("密码不匹配")

func serverTLSConfig() (*tls.Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "KMGo"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS13,
	}, nil
}

func clientTLSConfig() *tls.Config {
	// Verification is done by the password proof below, not by the PKI.
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}
}

func authMAC(conn *tls.Conn, password, role string) ([]byte, error) {
	cs := conn.ConnectionState()
	ekm, err := cs.ExportKeyingMaterial("EXPORTER-KMGo-auth", nil, 32)
	if err != nil {
		return nil, err
	}
	h := hmac.New(sha256.New, []byte(password))
	h.Write([]byte(role))
	h.Write(ekm)
	return h.Sum(nil), nil
}

func serverAuth(conn *tls.Conn, password string) error {
	m, err := proto.ReadLimit(conn, 256)
	if err != nil {
		return err
	}
	want, err := authMAC(conn, password, "client")
	if err != nil {
		return err
	}
	if m.Type != proto.TAuth || !hmac.Equal(m.Data, want) {
		return errAuth
	}
	mac, err := authMAC(conn, password, "server")
	if err != nil {
		return err
	}
	return proto.Write(conn, &proto.Msg{Type: proto.TAuthOK, Data: mac})
}

func clientAuth(conn *tls.Conn, password string) error {
	mac, err := authMAC(conn, password, "client")
	if err != nil {
		return err
	}
	if err := proto.Write(conn, &proto.Msg{Type: proto.TAuth, Data: mac}); err != nil {
		return err
	}
	m, err := proto.ReadLimit(conn, 256)
	if err != nil {
		// The server closes the connection on a wrong password.
		return errAuth
	}
	want, err := authMAC(conn, password, "server")
	if err != nil {
		return err
	}
	if m.Type != proto.TAuthOK || !hmac.Equal(m.Data, want) {
		return errAuth
	}
	return nil
}
