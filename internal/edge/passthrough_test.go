package edge

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/sni"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
)

func makeCert(t *testing.T, host string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

func TestPassthroughEndToEnd(t *testing.T) {
	cert, pool := makeCert(t, "api.telegram.org")

	upstream, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			c, err := upstream.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 4)
				if _, err := io.ReadFull(c, buf); err != nil {
					return
				}
				_, _ = c.Write([]byte("pong"))
			}(c)
		}
	}()

	db, err := store.Open(context.Background(), t.TempDir()+"/edge.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := config.Config{
		TelegramHost:    "api.telegram.org",
		AllowCIDRs:      []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		UpstreamTimeout: 5 * time.Second,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	p := NewPassthrough(cfg, db, log)
	p.dialUp = func(context.Context) (net.Conn, error) {
		return net.Dial("tcp", upstream.Addr().String())
	}

	relay, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	served := make(chan error, 1)
	go func() {
		conn, err := relay.Accept()
		if err != nil {
			served <- err
			return
		}
		br := bufio.NewReader(conn)
		host, _, err := sni.ReadHello(br)
		if err != nil {
			served <- err
			return
		}
		if host != "api.telegram.org" {
			t.Errorf("SNI = %q", host)
		}
		p.Serve(conn, br)
		served <- nil
	}()

	raw, err := net.Dial("tcp", relay.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	client := tls.Client(raw, &tls.Config{ServerName: "api.telegram.org", RootCAs: pool})
	defer client.Close()
	if err := client.Handshake(); err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	state := client.ConnectionState()
	if len(state.PeerCertificates) == 0 || state.PeerCertificates[0].Subject.CommonName != "api.telegram.org" {
		t.Fatal("client did not validate the upstream certificate")
	}
	if _, err := client.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(client, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "pong" {
		t.Fatalf("got %q", buf)
	}
	_ = client.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("relay did not finish")
	}
}

func TestAllowed(t *testing.T) {
	prefixes := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.168.1.0/24")}
	if !allowed(prefixes, netip.MustParseAddr("10.1.2.3")) {
		t.Fatal("10.1.2.3 should be allowed")
	}
	if allowed(prefixes, netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("8.8.8.8 should be denied")
	}
	if allowed(nil, netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("empty allowlist must deny")
	}
}

func TestDispatchRejectsHostMismatch(t *testing.T) {
	srv := &Server{
		cfg:     config.Config{AdminHost: "panel.local"},
		admin:   http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
		webhook: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }),
	}
	req := httptest.NewRequest(http.MethodGet, "https://panel.local/", nil)
	req.Host = "panel.local"
	req = req.WithContext(context.WithValue(req.Context(), sniKey{}, "hook.local"))
	rec := httptest.NewRecorder()
	srv.dispatch(rec, req)
	if rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("status = %d, want 421", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "https://panel.local/", nil)
	req2.Host = "panel.local"
	req2 = req2.WithContext(context.WithValue(req2.Context(), sniKey{}, "panel.local"))
	rec2 := httptest.NewRecorder()
	srv.dispatch(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec2.Code)
	}
}
