package main

import (
	"bytes"
	"strings"
	"testing"

	"concur/internal/client"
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
		{"insert " + digits + " end !", "", ""},
		{"insert " + digits + " 4  ", "", ""},
		{"list", id + " hola  todos !\n", ""},
		{"  status ", s.Author + " con http://127.0.0.1:1, sincronizado\n" +
			id + "  en el dispositivo 19, enviadas 0, confirmadas 0\n", ""},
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
		{"list", id + " hola  todos !\n", ""},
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
