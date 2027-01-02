package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"concur/internal/api"
	"concur/internal/note"
	"concur/internal/server"
	"concur/internal/store"
)

// node es un servidor de verdad, con su disco.
type node struct {
	t      *testing.T
	dir    string
	mu     sync.Mutex // no se apaga a mitad de una petición
	store  *store.Store
	server *server.Server // nil si está apagado
}

func newNode(t *testing.T) *node {
	t.Helper()
	n := &node{t: t, dir: t.TempDir()}
	n.start()
	t.Cleanup(n.stop)
	return n
}

func (n *node) start() {
	n.t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	s, err := store.Open(n.dir, "n1")
	if err != nil {
		n.t.Fatal(err)
	}
	n.store, n.server = s, server.New(s, api.Cluster{}, server.NewLog(io.Discard, s.Node))
}

func (n *node) stop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.server != nil {
		n.store.Close()
		n.server = nil
	}
}

// RoundTrip entrega una petición al servidor sin que pase por la red.
func (n *node) RoundTrip(r *http.Request) (*http.Response, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.server == nil {
		return nil, errNetwork
	}
	w := httptest.NewRecorder()
	n.server.ServeHTTP(w, r)
	return w.Result(), nil
}

var errNetwork = errors.New("la red ha fallado")

// link es una conexión con el servidor en la que falla lo que puede fallar en una red.
type link struct {
	node     *node
	fault    string
	requests []api.SyncRequest // lo que ha enviado el dispositivo
	late     func()            // entrega una copia de una petición, para que llegue más tarde
}

func (l *link) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	var req api.SyncRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	l.requests = append(l.requests, req)
	deliver := func() (*http.Response, error) {
		r.Body = io.NopCloser(bytes.NewReader(body))
		return l.node.RoundTrip(r)
	}
	switch l.fault {
	case "sin red":
		return nil, errNetwork
	case "se pierde la respuesta":
		deliver()
		return nil, errNetwork
	case "llega dos veces":
		deliver()
	case "llega otra copia más tarde":
		l.late = func() { deliver() }
	}
	return deliver()
}

// sync sincroniza hasta que no quede nada por enviar ni por recibir.
func (d *device) sync() {
	d.t.Helper()
	for more := true; more; {
		var err error
		if more, err = d.Sync(d.t.Context()); err != nil {
			d.t.Fatal(err)
		}
	}
}

// Dos dispositivos editan la misma nota, se apaga el servidor, los dos siguen escribiendo y, al
// volver, acaban con el mismo texto.
func TestTheServerGoesAwayAndComesBack(t *testing.T) {
	n := newNode(t)
	a, b := newDevice(t, n), newDevice(t, n)
	id := a.new()
	a.insert(id, 0, "hola")
	a.expect(id, "hola", Progress{OnDevice: 4})
	a.sync()
	a.expect(id, "hola", Progress{Sent: 4})
	b.sync()
	b.expect(id, "hola", Progress{})

	n.stop()
	a.insert(id, 4, " a todos")
	b.delete(id, 0, 1)
	b.insert(id, 0, "H")
	for _, d := range []*device{a, b} {
		if _, err := d.Sync(t.Context()); !errors.Is(err, errNetwork) {
			t.Errorf("sin servidor, Sync da %v", err)
		}
	}
	a.expect(id, "hola a todos", Progress{Sent: 4, OnDevice: 8})
	b.expect(id, "Hola", Progress{OnDevice: 2})

	n.start()
	a.sync()
	b.sync()
	a.sync()
	a.expect(id, "Hola a todos", Progress{Sent: 12})
	b.expect(id, "Hola a todos", Progress{Sent: 2})
}

// El servidor guarda la edición y la respuesta se pierde (F8). El dispositivo no sabe si llegó, y
// la repite con el mismo id.
func TestALostReplyIsNotALostEdit(t *testing.T) {
	n := newNode(t)
	l := &link{node: n}
	a := newDevice(t, l)
	id := a.new()
	a.insert(id, 0, "x")
	l.fault = "se pierde la respuesta"
	if _, err := a.Sync(t.Context()); !errors.Is(err, errNetwork) {
		t.Fatal(err)
	}
	a.expect(id, "x", Progress{OnDevice: 1})
	a.insert(id, 1, "y")
	l.fault = ""
	a.sync()
	a.expect(id, "xy", Progress{Sent: 2})
	first, second := l.requests[0].Notes[id].Ops, l.requests[1].Notes[id].Ops
	if len(first) != 1 || len(second) != 2 || first[0] != second[0] {
		t.Errorf("primero envía %v, y después %v", first, second)
	}
	kept, _ := n.store.Note(id)
	if kept.Text() != "xy" || len(kept.Vector()) != 1 || kept.Vector()[a.Author] != 2 {
		t.Errorf("el servidor tiene %q con %v", kept.Text(), kept.Vector())
	}

	// Ahora sabe que esas dos ya están, y solo envía la siguiente. En el vector no cuenta la que va.
	a.insert(id, End, "z")
	a.sync()
	third := l.requests[2].Notes[id]
	if len(third.Ops) != 1 || third.Ops[0].Seq != 3 || third.Vector[a.Author] != 2 {
		t.Errorf("la tercera petición lleva %+v", third)
	}
}

// Una edición que no se ha podido guardar no se envía. Si se enviara, al volver a abrir el
// dispositivo le daría su número a otra, y habría dos operaciones distintas con el mismo id.
func TestNothingIsSentBeforeItIsSaved(t *testing.T) {
	l := &link{node: newNode(t)}
	a := newDevice(t, l)
	id := a.new()
	a.storage = &full{Memory: a.memory}
	a.Insert(id, 0, "b")
	if _, err := a.Sync(t.Context()); !errors.Is(err, ErrStorage) || len(l.requests) != 0 {
		t.Errorf("Sync da %v, y ha enviado %v", err, l.requests)
	}
	a.open()
	a.insert(id, 0, "c")
	a.sync()
	a.expect(id, "c", Progress{Sent: 1})
}

// Después de una caída, el dispositivo también sabe lo que tenía el servidor, y lo que otros
// escribieron.
func TestADeviceSurvivesARestart(t *testing.T) {
	n := newNode(t)
	a, b := newDevice(t, n), newDevice(t, n)
	id := a.new()
	steps := []func(){
		func() { a.insert(id, 0, "hola") },
		func() { a.sync() },
		func() { b.sync(); b.insert(id, 4, "!"); b.sync() },
		func() { a.sync() },
		func() { a.insert(id, 5, "?") }, // detrás de una letra que solo conoce por el otro
		func() { a.delete(id, 0, 2) },
	}
	for i, step := range steps {
		step()
		before := a.state()
		a.open()
		if a.state() != before {
			t.Errorf("paso %d: era\n%s\ny al volver es\n%s", i, before, a.state())
		}
	}
	a.sync()
	a.expect(id, "la!?", Progress{Sent: 7})
}

// Uno escribe al final mientras le llega texto que otro escribe al principio. Como depende de quién
// llegue antes, se repite muchas veces.
func TestTheEndMoves(t *testing.T) {
	const rounds, count = 50, 200
	for range rounds {
		a := newDevice(t, nil)
		id := a.new()
		a.insert(id, 0, "ñ")
		other, err := note.New(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := other.Merge(a.notes[id].Snapshot()); err != nil {
			t.Fatal(err)
		}
		ops, err := other.Insert("alice/0000000000000001", 0, strings.Repeat("-", count))
		if err != nil {
			t.Fatal(err)
		}
		received := make(chan error, count)
		go func() {
			for _, op := range ops {
				state := &api.State{Vector: note.Vector{}, Ops: []note.Op{op}}
				_, err := a.receive(api.SyncResponse{Notes: map[string]api.Result{id: {Status: 200, State: state}}})
				received <- err
			}
		}()
		for range count {
			a.insert(id, End, "x")
		}
		for range count {
			if err := <-received; err != nil {
				t.Fatal(err)
			}
		}
		if text := a.text(id); text != strings.Repeat("-", count)+"ñ"+strings.Repeat("x", count) {
			t.Fatalf("queda %q", text)
		}
	}
}

// El disco que se usa va con el tamaño de las notas y no con su historia. Lo que no está
// confirmado se guarda como operación, aunque el texto ya lo recoja la instantánea: si el servidor
// pierde su disco, hay que volver a enviárselo.
func TestTheJournalIsTrimmed(t *testing.T) {
	n := newNode(t)
	a := newDevice(t, n)
	a.minJournal = 2000
	id := a.new()
	for i := range 100 {
		a.insert(id, i, "x")
		a.delete(id, i, 1)
		a.insert(id, i, "y")
		a.sync()
	}
	size := func() (size int) {
		for _, r := range a.memory.records {
			size += len(r)
		}
		return size
	}
	if size() != a.base+a.added+len(a.memory.records[0]) || size() > 2*a.base+2000 {
		t.Errorf("ocupa %d bytes: la última copia, %d, y los cambios, %d", size(), a.base, a.added)
	}
	if _, err := a.notes[id].Missing(nil); !errors.Is(err, note.ErrNotInLog) {
		t.Error("tampoco la memoria se recorta")
	}
	before := a.state()
	base, added := a.base, a.added
	a.open()
	if a.state() != before || a.base != base || a.added != added {
		t.Errorf("era\n%s\ny al volver es\n%s", before, a.state())
	}

	// El servidor vuelve sin su disco, y el dispositivo le da otra vez todo lo suyo.
	n.stop()
	n.dir = t.TempDir()
	n.start()
	a.sync()
	b := newDevice(t, n)
	b.sync()
	b.expect(id, strings.Repeat("y", 100), Progress{})
}

// Confirmado quiere decir que ya no hace falta conservarlo como operación. Y no retrocede, aunque
// el siguiente servidor sepa menos.
func TestWhatIsConfirmedIsNotKept(t *testing.T) {
	a := newDevice(t, nil)
	id := a.new()
	a.insert(id, 0, "hola")
	answer := func(sent, confirmed int, ops ...note.Op) {
		t.Helper()
		state := &api.State{Confirmed: confirmed, Vector: note.Vector{a.Author: sent}, Ops: ops}
		if _, err := a.receive(api.SyncResponse{Notes: map[string]api.Result{id: {Status: 200, State: state}}}); err != nil {
			t.Fatal(err)
		}
	}
	answer(4, 3, a.notes[id].pending[2:]...) // y le devuelve dos que son suyas
	a.expect(id, "hola", Progress{Confirmed: 3, Sent: 1})
	if len(a.notes[id].pending) != 1 {
		t.Errorf("se conservan %v", a.notes[id].pending)
	}
	answer(3, 2)
	a.expect(id, "hola", Progress{Confirmed: 3, OnDevice: 1})
	a.open()
	a.expect(id, "hola", Progress{Confirmed: 3, OnDevice: 1})
	answer(4, 4)
	a.expect(id, "hola", Progress{Confirmed: 4})
}

// Lo que se ha escrito en semanas sin red no cabe en una petición.
func TestALongBacklogGoesInParts(t *testing.T) {
	n := newNode(t)
	l := &link{node: n}
	a := newDevice(t, l)
	first, second := a.new(), a.new()
	a.insert(first, 0, strings.Repeat("a", api.MaxOps+200))
	a.insert(second, 0, strings.Repeat("b", api.MaxOps+300))
	a.sync()
	a.expect(first, strings.Repeat("a", api.MaxOps+200), Progress{Sent: api.MaxOps + 200})
	a.expect(second, strings.Repeat("b", api.MaxOps+300), Progress{Sent: api.MaxOps + 300})
	total := 0
	for i, req := range l.requests {
		ops := 0
		for _, u := range req.Notes {
			ops += len(u.Ops)
		}
		if ops > api.MaxOps {
			t.Errorf("la petición %d lleva %d operaciones", i, ops)
		}
		total += ops
	}
	if total != 2*api.MaxOps+500 {
		t.Errorf("entre todas envía %d operaciones", total)
	}
	b := newDevice(t, n)
	b.sync()
	b.expect(first, strings.Repeat("a", api.MaxOps+200), Progress{})
}

// Mientras se espera al servidor se puede seguir editando, y la espera no pasa de 2 s.
func TestEditingDoesNotWaitForTheNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newDevice(t, hung{})
		id := a.new()
		start := time.Now()
		finished := make(chan error)
		go func() {
			_, err := a.Sync(t.Context())
			finished <- err
		}()
		synctest.Wait() // la petición ya está esperando
		a.insert(id, 0, "hola")
		if waited := time.Since(start); waited != 0 {
			t.Errorf("la edición ha esperado %v", waited)
		}
		if err := <-finished; !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 2*time.Second {
			t.Errorf("a los %v, Sync da %v", time.Since(start), err)
		}
	})
}

// hung es un servidor que recibe y no responde.
type hung struct{}

func (hung) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestRunSyncsByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNode(t)
		l := &link{node: n}
		a, b := newDevice(t, l), newDevice(t, n)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var failed int
		go a.Run(ctx, func(err error) {
			if err != nil {
				failed++
			}
		})
		go b.Run(ctx, func(error) {})
		id := a.new()

		// Lo que se edita sale enseguida, y el otro lo ve en medio segundo.
		time.Sleep(100 * time.Millisecond)
		a.insert(id, 0, "hola")
		synctest.Wait()
		a.expect(id, "hola", Progress{Sent: 4})
		time.Sleep(interval)
		synctest.Wait()
		b.expect(id, "hola", Progress{})

		// Sin servidor insiste cada medio segundo, por mucho que se escriba.
		n.stop()
		time.Sleep(interval)
		synctest.Wait()
		before := len(l.requests)
		for i := range 100 {
			a.insert(id, 4+i, "!")
			time.Sleep(interval / 10)
		}
		synctest.Wait()
		if tries := len(l.requests) - before; tries != 10 || failed != 11 {
			t.Errorf("en 5 s sin servidor lo intenta %d veces, y avisa de %d fallos", tries, failed)
		}

		n.start()
		time.Sleep(2 * interval)
		synctest.Wait()
		want := "hola" + strings.Repeat("!", 100)
		a.expect(id, want, Progress{Sent: 104})
		b.expect(id, want, Progress{})
	})
}

// Una respuesta que no se entiende no estropea nada, y no impide aprovechar el resto.
func TestABadReply(t *testing.T) {
	a := newDevice(t, nil)
	id := a.new()
	a.insert(id, 0, "hola")
	before := a.state()
	for _, c := range []struct {
		status int
		body   string
		want   string
	}{
		{200, `hola`, "invalid character"},
		{200, `{"notes": {"` + id + `": {"status": 200, "vector": {"x": "y"}}}}`, "json"},
		{502, `<html>`, "el servidor responde 502"},
		{500, `{"error": "internal"}`, "el servidor responde 500 internal"},
		{503, `{"error": "storage"}`, "el servidor responde 503 storage"},
		{200, `{"notes": {"` + id + `": {"status": 403}}}`, "el servidor responde 403"},
		{200, `{"notes": {"hola": {"status": 200, "vector": {}, "ops": [{"id": "1@` + a.Author + `", "seq": 1, "char": "x"}]}}}`, "id de nota no válido"},
		{200, `{"notes": {"` + id + `": {"status": 200, "vector": {}, "ops": [{"id": "1@` + a.Author + `", "seq": 1}]}}}`, "se inserta un solo carácter"},
	} {
		a.http.Transport = fixed{c.status, c.body}
		if more, err := a.Sync(t.Context()); more || err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d %s: da %v", c.status, c.body, err)
		}
		if a.state() != before {
			t.Errorf("%d %s: ha cambiado a %s", c.status, c.body, a.state())
		}
	}

	good := "alice/0000000000000001"
	a.http.Transport = fixed{200, `{"notes": {
		"hola": {"status": 200, "vector": {}, "snapshot": {}},
		"` + good + `": {"status": 200, "vector": {"alice/0000000000000002": 1},
		                 "ops": [{"id": "1@alice/0000000000000002", "seq": 1, "char": "x"}]}}}`}
	if _, err := a.Sync(t.Context()); err == nil {
		t.Error("no avisa de que una de las notas no se entiende")
	}
	a.expect(good, "x", Progress{})
	a.open()
	a.expect(good, "x", Progress{})
}

// fixed es un servidor que responde siempre lo mismo.
type fixed struct {
	status int
	body   string
}

func (f fixed) RoundTrip(*http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	w.WriteHeader(f.status)
	io.WriteString(w, f.body)
	return w.Result(), nil
}
