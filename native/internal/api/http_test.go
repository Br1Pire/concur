package api

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

// El servidor recibe la petición entera y cae antes de responder (F8). Quien la envió no
// sabe si tuvo efecto, así que nadie debe repetirla sin que lo decida nuestro código.
func TestPostIsNotResent(t *testing.T) {
	var posts, gets atomic.Int32
	url, trust := start(t, NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		switch {
		case r.URL.Path == "/ok":
			return
		case r.Method == "POST":
			posts.Add(1)
		default:
			gets.Add(1)
		}
		panic(http.ErrAbortHandler) // corta la conexión sin responder
	})))
	c := NewClient(trust)

	// Una petición solo se repite si iba por una conexión ya usada. Por eso va antes una normal.
	get(t, c, url+"/ok")
	if _, err := c.Post(url+"/cut", "application/json", strings.NewReader("{}")); err == nil {
		t.Error("un POST sin respuesta tiene que dar error")
	}
	if n := posts.Load(); n != 1 {
		t.Errorf("el POST llegó %d veces, y tenía que llegar 1", n)
	}

	// Control: el GET sí se repite. Si llegara una sola vez, la conexión no se habría
	// reutilizado, y lo de arriba no probaría nada.
	get(t, c, url+"/ok")
	if _, err := c.Get(url + "/cut"); err == nil {
		t.Error("un GET sin respuesta tiene que dar error")
	}
	if n := gets.Load(); n != 2 {
		t.Errorf("el GET de control llegó %d veces, y tenían que ser 2", n)
	}
}
