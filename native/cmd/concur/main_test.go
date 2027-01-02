package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"concur/internal/api"
	"concur/internal/client"
	"concur/internal/server"
	"concur/internal/store"
)

func newSession(t *testing.T) (*session, *bytes.Buffer) {
	t.Helper()
	c, err := client.Open(&client.Memory{}, "alice", "http://127.0.0.1:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return &session{Client: c, url: "http://127.0.0.1:1", out: out}, out
}

func TestCommands(t *testing.T) {
	s, out := newSession(t)
	if err := s.do("new"); err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out.String())
	digits := strings.TrimPrefix(id, "alice/")
	for _, c := range []struct{ line, out, err string }{
		{"insert " + id + " 0 hola  a todos ", "", ""},
		{"read " + id, "hola  a todos \n", ""},
		{"read " + digits[:4], "hola  a todos \n", ""},
		{"delete " + digits + " 5", "", ""},
		{"delete " + digits + " 5 2", "", ""},
		{"insert " + digits + " end ñ!", "", ""},
		{"insert " + digits + " 4  ", "", ""},
		{"list", id + " hola  todos ñ!\n", ""},
		{"  status ", s.Author + " con http://127.0.0.1:1, sincronizado\n" +
			id + "  en el dispositivo 20, enviadas 0, confirmadas 0\n", ""},
		{"help", help, ""},
		{"", "", ""},

		{"insert " + digits + " 99 x", "", "posición 99"},
		{"insert " + digits + " dos x", "", `no se entiende la posición "dos"`},
		{"delete " + digits + " 0 dos", "", `no se entiende cuántos borrar: "dos"`},
		{"delete " + digits + " 0 99", "", "no hay 99 caracteres en la posición 0"},
		{"read zz", "", `hay 0 notas que empiezan por "zz"`},
		{"read", "", `no se entiende "read"`},
		{"insert " + digits + " 0", "", "no se entiende"},
		{"hola", "", `no se entiende "hola"`},
		{"list", id + " hola  todos ñ!\n", ""},
	} {
		out.Reset()
		err := s.do(c.line)
		if out.String() != c.out || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%q responde %q, %v", c.line, out, err)
		}
	}

	// Con dos notas, un id sin cifras ya no dice cuál es.
	s.do("new")
	if err := s.do("read "); err == nil {
		t.Error("se entiende una orden sin nota")
	}
	if err := s.do("read alice/"); err == nil || !strings.Contains(err.Error(), "hay 2 notas") {
		t.Errorf("con dos notas que empiezan igual da %v", err)
	}
}

func TestLoad(t *testing.T) {
	disk, err := store.Open(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	node := server.New(disk, api.Cluster{}, server.NewLog(io.Discard, disk.Node))
	// Empiezan sin ninguna nota los tres que escriben y, cuando acaban, el que lee lo que ha quedado.
	// Las dos primeras veces que pregunta ese, el servidor no responde.
	var empty atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"notes":{}`)) {
			if n := empty.Add(1); n == 4 || n == 5 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		node.ServeHTTP(w, r)
	}))
	defer web.Close()
	w := workload{Clients: 3, Notes: 2, Rate: 100, Seed: 1, length: 300 * time.Millisecond, settle: 10 * time.Second}
	r, err := w.run("alice", web.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Converged || r.Lost != 0 || r.Extra != 0 || r.Edits < 30 || r.SentMs["p50"] <= 0 {
		t.Errorf("la carga acaba con %+v", r)
	}
	if n := empty.Load(); n != 6 {
		t.Errorf("preguntan sin ninguna nota %d veces, y tenían que ser 6", n)
	}
}

// Una comprobación que no puede fallar no comprueba nada.
func TestCheckFindsWhatIsWrong(t *testing.T) {
	devices := []*writer{{written: []rune("abc")}, {written: []rune("de"), erased: []rune("b")}}
	for _, c := range []struct {
		text        string
		lost, extra int
	}{
		{"acde", 0, 0},
		{"edca", 0, 0},
		{"ade", 1, 0},   // falta c
		{"abcde", 0, 1}, // reaparece b
		{"aacde", 0, 1}, // a está dos veces
		{"acdex", 0, 1}, // nadie ha escrito x
		{"", 4, 0},
	} {
		if lost, extra := check(devices, c.text); lost != c.lost || extra != c.extra {
			t.Errorf("en %q faltan %d y sobran %d", c.text, lost, extra)
		}
	}
}
