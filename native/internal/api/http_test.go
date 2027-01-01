package api

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// start pone a s a escuchar con TLS en un puerto libre. Devuelve su dirección y la
// configuración con la que un cliente se fía de su certificado, que es de pruebas.
func start(t *testing.T, s *http.Server) (string, *tls.Config) {
	t.Helper()
	lender := httptest.NewTLSServer(nil) // solo para tomar prestado su certificado
	defer lender.Close()
	roots := x509.NewCertPool()
	roots.AddCert(lender.Certificate())
	s.TLSConfig = &tls.Config{Certificates: lender.TLS.Certificates}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.ServeTLS(l, "", "")
	t.Cleanup(func() { s.Close() })
	return "https://" + l.Addr().String(), &tls.Config{RootCAs: roots}
}

func get(t *testing.T, c *http.Client, url string) string {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestServerSpeaksOnlyHTTP1(t *testing.T) {
	url, trust := start(t, NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Proto)
	})))
	// Un cliente que ofrece HTTP/2, como hacen los navegadores.
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: trust, ForceAttemptHTTP2: true}}
	if got := get(t, c, url); got != "HTTP/1.1" {
		t.Errorf("el servidor habla %s, y tenía que ser HTTP/1.1", got)
	}
}
