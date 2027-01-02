package e2e

import (
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Dos dispositivos editan la misma nota, se mata el servidor, los dos siguen escribiendo y, al
// volver, acaban con lo mismo, sin que falte ni se repita nada.
func TestTwoDevicesKeepWritingWhenTheServerFalls(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	a, b := openDevice(t, s, t.TempDir()), openDevice(t, s, t.TempDir())
	id := a.ask("new")
	a.tell("insert %s 0 |", id)
	eventually(t, "que la nota llegue al otro", func() bool { return b.ask("read %s", id) == "|" })

	// Uno escribe al principio y el otro al final, así que se sabe cómo tiene que quedar.
	want, words := "|", 0
	write := func() {
		for range 10 {
			a.tell("insert %s end  a%d", id, words)
			b.tell("insert %s 0 b%d ", id, words)
			want = fmt.Sprintf("b%d %s a%d", words, want, words)
			words++
		}
	}
	for range 3 {
		write()
		s.kill()
		write()
		for _, d := range []*device{a, b} {
			eventually(t, "que se note que no hay servidor", func() bool { synced, _, _ := d.status(); return !synced })
		}
		write()
		s.start()
		write()
		eventually(t, "que los dos lo tengan todo", func() bool {
			return a.ask("read %s", id) == want && b.ask("read %s", id) == want
		})
	}
	for _, d := range []*device{a, b} {
		eventually(t, "que cada uno sepa que está todo enviado", func() bool {
			synced, onDevice, _ := d.status()
			return synced && onDevice == 0
		})
	}
}

// Lo que un dispositivo ve como enviado está en el disco del servidor.
func TestWhatIsSentSurvivesTheServer(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	dir := t.TempDir()
	a := openDevice(t, s, dir)
	id := a.ask("new")
	for round := range 5 {
		a.tell("insert %s end %s", id, strings.Repeat("x", 50))
		eventually(t, "que esté todo enviado", func() bool {
			_, onDevice, sent := a.status()
			return onDevice == 0 && sent == 50*(round+1)
		})
		text := a.ask("read %s", id)
		// Mueren los dos. Si el servidor no lo tuviera, nadie se lo podría volver a enviar.
		a.kill()
		s.kill()
		s.start()
		if got := openDevice(t, s, t.TempDir()).ask("read %s", id); got != text {
			t.Errorf("el servidor ha vuelto con %q, y decía tener %q", got, text)
		}
		a = openDevice(t, s, dir)
	}
}

// Lo que un dispositivo ha enseñado está en su disco, aunque se mate mientras escribe y no haya
// servidor.
func TestADeviceDiesWhileWriting(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.kill()
	dir := t.TempDir()
	a := openDevice(t, s, dir)
	id := a.ask("new")
	text, words := "", 0
	for range 10 {
		for range 5 {
			a.tell("insert %s end  a%d", id, words)
			words++
		}
		shown := a.ask("read %s", id)
		written := shown
		for range 20 { // estas las pilla a medias
			a.tell("insert %s end  a%d", id, words)
			written += fmt.Sprintf(" a%d", words)
			words++
		}
		a.kill()
		a = openDevice(t, s, dir)
		text = a.ask("read %s", id)
		if !strings.HasPrefix(text, shown) || !strings.HasPrefix(written+" ", text+" ") {
			t.Fatalf("había enseñado\n%s\ny al volver tiene\n%s", shown, text)
		}
	}
	s.start()
	eventually(t, "que esté todo enviado", func() bool { _, onDevice, _ := a.status(); return onDevice == 0 })
	if got := openDevice(t, s, t.TempDir()).ask("read %s", id); got != text {
		t.Errorf("el dispositivo tiene\n%s\ny a otro le llega\n%s", text, got)
	}
}

// Una orden suelta sincroniza antes y después, y también se puede dar sin servidor.
func TestSingleCommands(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	dir := t.TempDir()
	concur := func(dir string, command ...string) (string, error) {
		args := append([]string{"-user", "alice", "-dir", dir, "-server", "http://" + s.addr}, command...)
		out, err := exec.Command(program(t, "concur"), args...).CombinedOutput()
		return string(out), err
	}
	id, err := concur(dir, "new")
	if err != nil {
		t.Fatal(id, err)
	}
	id = strings.TrimSpace(id)
	if out, err := concur(dir, "insert", id, "0", "hola", "a", "todos"); out != "" || err != nil {
		t.Errorf("insert responde %q, %v", out, err)
	}
	if out, err := concur(t.TempDir(), "read", id); out != "hola a todos\n" || err != nil {
		t.Errorf("en otro dispositivo, read responde %q, %v", out, err)
	}
	if out, err := concur(dir, "read", "zz"); err == nil {
		t.Errorf("read de una nota que no existe acaba bien, y dice %q", out)
	}
	s.kill()
	if out, err := concur(dir, "insert", id, "end", "!"); !strings.HasPrefix(out, "sin sincronizar: ") || err != nil {
		t.Errorf("sin servidor, insert responde %q, %v", out, err)
	}
	if out, err := concur(dir, "read", id); !strings.HasPrefix(out, "hola a todos!\nsin sincronizar: ") || err != nil {
		t.Errorf("sin servidor, read responde %q, %v", out, err)
	}
}

// La propia carga comprueba que al final todos tienen lo mismo y que no falta ni sobra nada.
func TestTheServerFallsDuringALoad(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	cmd := exec.Command(program(t, "concur"), "-user", "alice", "-server", "http://"+s.addr,
		"load", "-clients", "5", "-notes", "2", "-rate", "20", "-for", "3s")
	type end struct {
		out []byte
		err error
	}
	ended := make(chan end)
	go func() {
		out, err := cmd.CombinedOutput()
		ended <- end{out, err}
	}()
	// Las dos primeras son de crear las notas; hasta entonces la carga necesita al servidor.
	eventually(t, "la carga empieza a escribir", func() bool { return strings.Count(s.said(), `"ops_stored"`) > 2 })
	for range 3 {
		time.Sleep(500 * time.Millisecond)
		s.kill()
		time.Sleep(300 * time.Millisecond)
		s.start()
	}
	e := <-ended
	if e.err != nil || strings.Contains(string(e.out), `"failed_syncs": 0,`) {
		t.Errorf("la carga acaba con %v:\n%s", e.err, e.out)
	}
}

func TestTheServerProgram(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	res, err := http.Get("http://" + s.addr + "/v1/cluster")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); string(body) != `{"servers":[{"id":"n1","url":"http://`+s.addr+`"}]}` {
		t.Errorf("responde %s", body)
	}

	// Otro servidor no puede usar a la vez ni su directorio ni su puerto.
	same := &server{t: t, addr: freeAddr(t), dir: s.dir}
	if err := same.try(); err == nil || !strings.Contains(err.Error(), "otro proceso está usando") {
		t.Errorf("con el mismo directorio dice %v", err)
	}
	same = &server{t: t, addr: s.addr, dir: t.TempDir()}
	if err := same.try(); err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Errorf("en el mismo puerto dice %v", err)
	}
}
