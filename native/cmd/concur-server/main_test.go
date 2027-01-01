package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// El test necesita un proceso al que matar, y ese proceso es él mismo con esta variable, que
// lleva los argumentos del servidor.
const runAsServer = "CONCUR_SERVER"

func TestMain(m *testing.M) {
	if args := os.Getenv(runAsServer); args != "" {
		os.Args = append(os.Args[:1], strings.Fields(args)...)
		main()
	}
	os.Exit(m.Run())
}

// process es un servidor en marcha en otro proceso.
type process struct {
	cmd    *exec.Cmd
	log    bytes.Buffer // se puede leer cuando ha muerto
	errors bytes.Buffer
	done   chan struct{}
}

// start arranca un servidor y espera a que abra el puerto. Si termina antes, devuelve lo que dijo.
func start(t *testing.T, addr, dir string) (p *process, failure string) {
	t.Helper()
	p = &process{cmd: exec.Command(os.Args[0]), done: make(chan struct{})}
	p.cmd.Env = append(os.Environ(), runAsServer+"=-addr "+addr+" -dir "+dir)
	p.cmd.Stderr = &p.errors
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReader(io.TeeReader(out, &p.log))
	for listening := false; !listening; {
		line, err := lines.ReadString('\n')
		if err != nil {
			p.cmd.Wait()
			return nil, p.errors.String()
		}
		listening = strings.Contains(line, `"event":"listening"`)
	}
	go func() {
		io.Copy(io.Discard, lines)
		close(p.done)
	}()
	t.Cleanup(p.kill)
	return p, ""
}

// kill mata el servidor con kill -9. Si ya está muerto no hace nada.
func (p *process) kill() {
	p.cmd.Process.Kill()
	<-p.done
	p.cmd.Wait()
}

// freeAddr busca un puerto libre. Un servidor que vuelve tiene que usar el mismo.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func mustStart(t *testing.T, addr, dir string) *process {
	t.Helper()
	p, failure := start(t, addr, dir)
	if p == nil {
		t.Fatal(failure)
	}
	return p
}

func TestTheProgramServes(t *testing.T) {
	addr, dir := freeAddr(t), t.TempDir()
	p := mustStart(t, addr, dir)
	res, err := http.Get("http://" + addr + "/v1/cluster")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); string(body) != `{"servers":[{"id":"n1","url":"http://`+addr+`"}]}` {
		t.Errorf("responde %s", body)
	}

	// Otro servidor no puede usar a la vez ni su directorio ni su puerto.
	if _, failure := start(t, freeAddr(t), dir); !strings.Contains(failure, "otro proceso está usando") {
		t.Errorf("con el mismo directorio dice %q", failure)
	}
	if _, failure := start(t, addr, t.TempDir()); !strings.Contains(failure, "address already in use") {
		t.Errorf("en el mismo puerto dice %q", failure)
	}
	p.kill()
	mustStart(t, addr, dir)
}
