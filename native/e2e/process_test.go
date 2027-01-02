// Package e2e prueba los programas de verdad, cada uno en su proceso, para poder matarlos.
package e2e

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var bin string // donde se compilan los programas

func TestMain(m *testing.M) {
	var err error
	if bin, err = os.MkdirTemp("", "concur"); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	os.RemoveAll(bin)
	os.Exit(code)
}

var build = sync.OnceValue(func() error {
	// go test no repite un test si no ha cambiado nada de lo que usa, y no sabe que estos usan los
	// programas. Al leer las fuentes dentro de un test, se entera.
	err := filepath.WalkDir("..", func(path string, _ os.DirEntry, err error) error {
		if err == nil && filepath.Ext(path) == ".go" {
			_, err = os.ReadFile(path)
		}
		return err
	})
	if err != nil {
		return err
	}
	out, err := exec.Command("go", "build", "-o", bin, "concur/cmd/concur", "concur/cmd/concur-server").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	return nil
})

// program dice dónde está un programa. La primera vez los compila.
func program(t *testing.T, name string) string {
	t.Helper()
	if err := build(); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(bin, name)
}

// server es un servidor en su proceso. Al matarlo y volver a arrancarlo tiene la misma dirección y
// el mismo disco.
type server struct {
	t         *testing.T
	addr, dir string
	cmd       *exec.Cmd
	log       string        // el archivo donde escribe
	ended     chan struct{} // se cierra cuando ha muerto
}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{t: t, addr: freeAddr(t), dir: t.TempDir()}
	s.start()
	return s
}

func (s *server) start() {
	s.t.Helper()
	if err := s.try(); err != nil {
		s.t.Fatal(err)
	}
}

// try arranca el servidor y espera a que abra el puerto. Si acaba antes, devuelve lo que ha dicho.
func (s *server) try() error {
	s.log = filepath.Join(s.t.TempDir(), "log")
	out, err := os.Create(s.log)
	if err != nil {
		return err
	}
	defer out.Close()
	s.cmd = exec.Command(program(s.t, "concur-server"), "-addr", s.addr, "-dir", s.dir)
	s.cmd.Stdout, s.cmd.Stderr = out, out
	if err := s.cmd.Start(); err != nil {
		return err
	}
	s.ended = make(chan struct{})
	go func() {
		s.cmd.Wait()
		close(s.ended)
	}()
	s.t.Cleanup(s.kill)
	for !strings.Contains(s.said(), `"event":"listening"`) {
		select {
		case <-s.ended:
			return errors.New(s.said())
		case <-time.After(5 * time.Millisecond):
		}
	}
	return nil
}

func (s *server) said() string {
	said, err := os.ReadFile(s.log)
	if err != nil {
		s.t.Fatal(err)
	}
	return string(said)
}

// kill mata el servidor con kill -9. Si ya está muerto no hace nada.
func (s *server) kill() {
	s.cmd.Process.Kill()
	<-s.ended
}

var ports atomic.Int64

// freeAddr busca un puerto libre para un servidor. Mientras esté caído no se lo puede quedar nadie,
// así que no es de los que el sistema reparte solo ni de los que buscan los demás tests.
func freeAddr(t *testing.T) string {
	t.Helper()
	for range 100 {
		addr := fmt.Sprintf("127.0.0.1:%d", 20000+(10*int64(os.Getpid())+ports.Add(1))%10000)
		if l, err := net.Listen("tcp", addr); err == nil {
			l.Close()
			return addr
		}
	}
	t.Fatal("no hay ningún puerto libre")
	return ""
}

// device es una sesión del programa concur, a la que se le dan órdenes.
type device struct {
	t   *testing.T
	cmd *exec.Cmd
	in  io.Writer
	out *os.File // por aquí salen las respuestas y los errores, en orden
	all *bufio.Reader
}

func openDevice(t *testing.T, s *server, dir string) *device {
	t.Helper()
	cmd := exec.Command(program(t, "concur"), "-user", "alice", "-dir", dir, "-server", "http://"+s.addr)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	d := &device{t, cmd, in, r, bufio.NewReader(r)}
	t.Cleanup(d.kill)
	return d
}

// tell da una orden que no responde nada.
func (d *device) tell(format string, args ...any) {
	d.t.Helper()
	if _, err := fmt.Fprintf(d.in, format+"\n", args...); err != nil {
		d.t.Fatal(err)
	}
}

// ask da una orden que responde con una línea.
func (d *device) ask(format string, args ...any) string {
	d.t.Helper()
	d.tell(format, args...)
	return d.line()
}

func (d *device) line() string {
	d.t.Helper()
	d.out.SetReadDeadline(time.Now().Add(20 * time.Second))
	line, err := d.all.ReadString('\n')
	if err != nil {
		d.t.Fatalf("el dispositivo no responde: %v %q", err, line)
	}
	return strings.TrimSuffix(line, "\n")
}

// status dice si el último intento de sincronizar fue bien, y cuántas ediciones de la única nota
// están solo en el dispositivo y cuántas tiene ya el servidor.
func (d *device) status() (synced bool, onDevice, sent int) {
	d.t.Helper()
	synced = strings.HasSuffix(d.ask("status"), ", sincronizado")
	line := d.line()
	_, counts, _ := strings.Cut(line, " ")
	if _, err := fmt.Sscanf(counts, " en el dispositivo %d, enviadas %d,", &onDevice, &sent); err != nil {
		d.t.Fatalf("status dice %q", line)
	}
	return synced, onDevice, sent
}

// kill mata la sesión con kill -9. Si ya está muerta no hace nada.
func (d *device) kill() {
	d.cmd.Process.Kill()
	d.cmd.Wait()
	d.out.Close()
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no llega a pasar: ", what)
		}
	}
}
