package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"concur/internal/api"
	"concur/internal/note"
	"concur/internal/store"
)

const (
	laptop = "alice/7f3a000000000000"
	phone  = "alice/5e9a000000000000"
	bob    = "bob/c2e1000000000000"
	noteID = "alice/9c1e000000000000"
)

// node es un servidor de prueba. Las peticiones le llegan sin pasar por la red.
type node struct {
	*Server
	t   *testing.T
	dir string
	out *bytes.Buffer // el log
}

func newNode(t *testing.T) *node {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir, "n1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	cluster := api.Cluster{Servers: []api.Server{{ID: "n1", URL: "http://127.0.0.1:8001"}}}
	out := &bytes.Buffer{}
	return &node{New(s, cluster, NewLog(out, s.Node)), t, dir, out}
}

// send envía una petición y devuelve el código y el cuerpo de la respuesta.
func (n *node) send(method, path, session, body string) (int, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if session != "" {
		r.Header.Set("Authorization", session)
	}
	w := httptest.NewRecorder()
	n.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// sync hace una sincronización que tiene que salir bien.
func (n *node) sync(author string, notes map[string]api.Update) api.SyncResponse {
	n.t.Helper()
	body, err := json.Marshal(api.SyncRequest{Notes: notes})
	if err != nil {
		n.t.Fatal(err)
	}
	status, text := n.send("POST", "/v1/sync", "Bearer "+author, string(body))
	var res api.SyncResponse
	if err := json.Unmarshal([]byte(text), &res); err != nil || status != http.StatusOK {
		n.t.Fatalf("responde %d %s", status, text)
	}
	return res
}

// write hace ediciones en una réplica y devuelve las operaciones.
func write(t *testing.T, n *note.Note, author string, i int, text string) []note.Op {
	t.Helper()
	ops, err := n.Insert(author, i, text)
	if err != nil {
		t.Fatal(err)
	}
	return ops
}

func newNote(t *testing.T, id string) *note.Note {
	t.Helper()
	n, err := note.New(id)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// take incorpora a una réplica lo que responde el servidor.
func take(t *testing.T, n *note.Note, got api.Result) {
	t.Helper()
	if got.Snapshot != nil {
		if err := n.Merge(*got.Snapshot); err != nil {
			t.Error(err)
		}
	}
	for _, op := range got.Ops {
		n.Apply(op)
	}
}

// one es una petición con una sola nota.
func one(id string, vector note.Vector, ops []note.Op) map[string]api.Update {
	return map[string]api.Update{id: {Vector: vector, Ops: append([]note.Op{}, ops...)}}
}

func TestTwoDevicesMeetThroughTheServer(t *testing.T) {
	n := newNode(t)
	a, b := newNote(t, noteID), newNote(t, noteID)

	res := n.sync(laptop, one(noteID, note.Vector{}, write(t, a, laptop, 0, "hola")))
	got := res.Notes[noteID]
	if res.Server != "n1" || res.CanConfirm || res.More || got.Status != 200 || got.Confirmed != 0 {
		t.Errorf("responde %+v", res)
	}
	if got.Vector[laptop] != 4 || got.Ops == nil || len(got.Ops) != 0 {
		t.Errorf("a quien lo escribió se le responde %+v", got)
	}

	// El otro dispositivo no sabe que la nota existe, y se entera al preguntar.
	got = n.sync(phone, map[string]api.Update{}).Notes[noteID]
	if got.Status != 200 || got.Vector[laptop] != 4 {
		t.Fatalf("al otro dispositivo se le responde %+v", got)
	}
	take(t, b, got)
	n.sync(phone, one(noteID, note.Vector{laptop: 4}, write(t, b, phone, 4, "!")))
	take(t, a, n.sync(laptop, one(noteID, a.Vector(), nil)).Notes[noteID])
	if a.Text() != "hola!" || b.Text() != "hola!" {
		t.Errorf("leen %q y %q", a.Text(), b.Text())
	}
}

// El servidor guarda la edición y la respuesta se pierde (F8). El cliente no sabe si llegó y la
// repite igual.
func TestRepeatingARequestChangesNothing(t *testing.T) {
	n := newNode(t)
	request := one(noteID, note.Vector{}, write(t, newNote(t, noteID), laptop, 0, "hola"))
	first := n.sync(laptop, request)
	before := n.files()
	for range 3 {
		if again := n.sync(laptop, request); fmt.Sprint(again.Notes[noteID].State) != fmt.Sprint(first.Notes[noteID].State) {
			t.Errorf("la primera vez responde %+v, y después %+v", first.Notes[noteID].State, again.Notes[noteID].State)
		}
	}
	if after := n.files(); after != before {
		t.Errorf("en el disco había\n%s\ny hay\n%s", before, after)
	}
}

// files es lo que hay en los logs de las notas.
func (n *node) files() string {
	n.t.Helper()
	var all strings.Builder
	paths, _ := filepath.Glob(filepath.Join(n.dir, "notes", "*.log"))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			n.t.Fatal(err)
		}
		all.Write(data)
	}
	return all.String()
}

// Las copias de una misma petición también pueden llegar a la vez (cap. 3, «deduplicación
// concurrente»): si mirar y guardar no fueran juntos, varias la verían como nueva.
func TestTheSameRequestManyTimesAtOnce(t *testing.T) {
	n := newNode(t)
	a := newNote(t, noteID)
	for round := range 20 {
		request := one(noteID, a.Vector(), write(t, a, laptop, 0, "ab"))
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() { n.sync(laptop, request) })
		}
		wg.Wait()
		if lines := strings.Count(n.files(), "\n"); lines != 2*(round+1) {
			t.Fatalf("después de %d ediciones hay %d en el disco", 2*(round+1), lines)
		}
	}
}

func TestOperationsAreAcceptedInOrder(t *testing.T) {
	n := newNode(t)
	ops := write(t, newNote(t, noteID), laptop, 0, "hola")
	n.sync(laptop, one(noteID, note.Vector{}, ops[:1]))
	// Falta la 2, así que la 3 y la 4 no se aceptan, y el vector lo dice.
	if got := n.sync(laptop, one(noteID, note.Vector{laptop: 2}, ops[2:])).Notes[noteID]; got.Vector[laptop] != 1 || len(got.Ops) != 0 {
		t.Errorf("con un hueco responde %+v", got.State)
	}
	if got := n.sync(laptop, one(noteID, note.Vector{laptop: 1}, ops[1:])).Notes[noteID]; got.Vector[laptop] != 4 {
		t.Errorf("sin el hueco responde %+v", got.State)
	}
}

// Una petición que se rechaza entera no cambia nada, aunque una parte estuviera bien.
func TestRejectedRequests(t *testing.T) {
	n := newNode(t)
	good := `"` + noteID + `": {"vector": {}, "ops": [{"id": "1@` + laptop + `", "seq": 1, "char": "x"}]}`
	for _, c := range []struct {
		session, body string
		status        int
		code          string
	}{
		{"", `{"notes": {` + good + `}}`, 401, "bad_session"},
		{"Bearer ", `{"notes": {` + good + `}}`, 401, "bad_session"},
		{"Bearer alice", `{"notes": {` + good + `}}`, 401, "bad_session"},
		{"Basic " + laptop, `{"notes": {` + good + `}}`, 401, "bad_session"},
		{"Bearer " + laptop, ``, 400, "bad_request"},
		{"Bearer " + laptop, `hola`, 400, "bad_request"},
		{"Bearer " + laptop, `{}`, 400, "bad_request"},
		{"Bearer " + laptop, `{"notes": {` + good + `}`, 400, "bad_request"},
		{"Bearer " + laptop, `{"notes": {` + good + `, "9c1e": {"vector": {}, "ops": []}}}`, 400, "bad_request"},
		{"Bearer " + laptop, `{"notes": {` + good + `, "bob/0000000000000001": {"ops": []}}}`, 400, "bad_request"},
		{"Bearer " + laptop, `{"notes": {` + good + `, "bob/0000000000000001": {"vector": {}}}}`, 400, "bad_request"},
		{"Bearer " + laptop, `{"notes": {` + good + `, "bob/0000000000000001": {"vector": {"x": "y"}, "ops": []}}}`, 400, "bad_request"},
	} {
		status, body := n.send("POST", "/v1/sync", c.session, c.body)
		if want := `{"error":"` + c.code + `"}`; status != c.status || body != want {
			t.Errorf("%q %s\nresponde %d %s, y se esperaba %d %s", c.session, c.body, status, body, c.status, want)
		}
	}
	if files := n.files(); files != "" {
		t.Errorf("se ha guardado %s", files)
	}
	// La buena, sola, sí se acepta, y los campos que no se conocen se ignoran.
	status, body := n.send("POST", "/v1/sync", "Bearer "+laptop, `{"color": 1, "notes": {`+good+`}}`)
	if status != 200 || !strings.Contains(body, `"`+laptop+`":1`) {
		t.Errorf("responde %d %s", status, body)
	}
}

func TestAnErrorInOneNoteDoesNotStopTheOthers(t *testing.T) {
	n := newNode(t)
	for i, c := range []struct {
		ops    string
		status int
	}{
		{`[{"id": "hola", "seq": 1, "char": "x"}]`, 400},
		{`{}`, 400},
		{`[{"id": "1@` + laptop + `", "seq": 1, "char": "xy"}]`, 400},
		{`[{"id": "1@` + laptop + `", "seq": 1, "set": "color", "value": "red"}]`, 400},
		{`[{"id": "1@` + laptop + `", "seq": 1, "set": "member/alice", "value": null}]`, 400},
		// La primera está bien, pero no se acepta ninguna de esa nota.
		{`[{"id": "1@` + laptop + `", "seq": 1, "char": "x"}, {"id": "2@` + laptop + `", "seq": 2}]`, 400},
		// A nombre de otro, aunque sea de otro dispositivo suyo (F20).
		{`[{"id": "1@` + bob + `", "seq": 1, "char": "x"}]`, 403},
		{`[{"id": "1@` + laptop + `", "seq": 1, "char": "x"}, {"id": "2@` + phone + `", "seq": 1, "char": "y"}]`, 403},
	} {
		bad, good := fmt.Sprintf("alice/%016x", i), fmt.Sprintf("alice/%016x", 100+i)
		status, body := n.send("POST", "/v1/sync", "Bearer "+laptop, `{"notes": {
			"`+bad+`": {"vector": {}, "ops": `+c.ops+`},
			"`+good+`": {"vector": {}, "ops": [{"id": "1@`+laptop+`", "seq": 1, "char": "x"}]}}}`)
		var res api.SyncResponse
		if err := json.Unmarshal([]byte(body), &res); err != nil || status != 200 {
			t.Fatalf("responde %d %s", status, body)
		}
		if got := res.Notes[bad]; got.Status != c.status || got.State != nil {
			t.Errorf("%s\nresponde %+v", c.ops, got)
		}
		if got := res.Notes[good]; got.Status != 200 || got.Vector[laptop] != 1 {
			t.Errorf("en la otra nota responde %+v", got)
		}
		if strings.Count(n.files(), "\n") != i+1 {
			t.Errorf("%s\nse ha guardado:\n%s", c.ops, n.files())
		}
	}
}

func TestEachUserGetsTheirNotes(t *testing.T) {
	n := newNode(t)
	shared, private := noteID, "alice/0000000000000001"
	a := newNote(t, shared)
	ops := write(t, a, laptop, 0, "hola")
	member, err := a.Set(laptop, "member/bob", `"reader"`)
	if err != nil {
		t.Fatal(err)
	}
	n.sync(laptop, one(shared, note.Vector{}, append(ops, member)))
	n.sync(laptop, one(private, note.Vector{}, write(t, newNote(t, private), laptop, 0, "x")))
	n.sync(laptop, one("alice/0000000000000002", note.Vector{}, nil)) // todavía no tiene nada

	for author, want := range map[string][]string{
		phone: {private, shared}, bob: {shared}, "carol/0b2d000000000000": nil,
	} {
		var got []string
		for id := range n.sync(author, map[string]api.Update{}).Notes {
			got = append(got, id)
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("a %s se le dan %v", author, got)
		}
	}
}

func TestWhoGetsASnapshot(t *testing.T) {
	n := newNode(t)
	a := newNote(t, noteID)

	// Quien no tiene la nota, por corta que sea.
	n.sync(laptop, one(noteID, note.Vector{}, write(t, a, laptop, 0, "ab")))
	for name, notes := range map[string]map[string]api.Update{
		"no sabe que existe": {},
		"la tiene vacía":     one(noteID, note.Vector{}, nil),
	} {
		if got := n.sync(phone, notes).Notes[noteID]; got.Snapshot == nil || got.Ops != nil {
			t.Errorf("a quien %s se le dan %d operaciones", name, len(got.Ops))
		}
	}

	// Quien va muy atrasado. A los demás se les dan las operaciones que les faltan.
	n.sync(laptop, one(noteID, a.Vector(), write(t, a, laptop, 0, strings.Repeat("c", api.MaxOps))))
	for _, c := range []struct {
		has      int
		ops      int
		snapshot bool
	}{{1, 0, true}, {2, api.MaxOps, false}, {api.MaxOps + 1, 1, false}, {api.MaxOps + 2, 0, false}} {
		got := n.sync(phone, one(noteID, note.Vector{laptop: c.has}, nil)).Notes[noteID]
		if len(got.Ops) != c.ops || (got.Snapshot != nil) != c.snapshot || (got.Ops == nil) != c.snapshot {
			t.Errorf("a quien tiene %d se le dan %d operaciones (instantánea: %v)", c.has, len(got.Ops), got.Snapshot != nil)
		}
		if c.snapshot {
			b := newNote(t, noteID)
			if err := b.Merge(*got.Snapshot); err != nil || b.Text() != a.Text() {
				t.Errorf("con la instantánea se lee %q, %v", b.Text(), err)
			}
		}
	}

	// Y quien va poco atrasado, si lo que le falta ya no está en el log.
	kept, err := n.store.Note(noteID)
	if err != nil {
		t.Fatal(err)
	}
	kept.TrimLog(kept.Vector())
	if got := n.sync(phone, one(noteID, note.Vector{laptop: api.MaxOps + 1}, nil)).Notes[noteID]; got.Snapshot == nil {
		t.Errorf("le faltaba una que ya no está en el log, y se le dan %d operaciones", len(got.Ops))
	}
}

// Una respuesta no lleva todo lo que haya, por grande que sea. Preguntando mientras quede más,
// acaba llegando todo.
func TestALongReplyIsSplit(t *testing.T) {
	n := newNode(t)
	n.maxReply = 20
	const notes = 9
	for i := range notes {
		id := fmt.Sprintf("alice/%016x", i)
		n.sync(laptop, one(id, note.Vector{}, write(t, newNote(t, id), laptop, 0, "hola!")))
	}
	for _, c := range []struct {
		has    int // letras que ya tiene de cada nota
		rounds int // respuestas que hacen falta
	}{{0, 3}, {1, 2}} {
		have := map[string]api.Update{}
		if c.has > 0 {
			for i := range notes {
				have[fmt.Sprintf("alice/%016x", i)] = api.Update{Vector: note.Vector{laptop: c.has}, Ops: []note.Op{}}
			}
		}
		complete, rounds := 0, 0
		for more := true; more; rounds++ {
			res := n.sync(phone, have)
			room := n.maxReply
			for id, got := range res.Notes {
				if got.Vector[laptop] == have[id].Vector[laptop] || got.Snapshot == nil && len(got.Ops) == 0 {
					continue // estaba al día, o no cabía
				}
				complete++
				have[id] = api.Update{Vector: got.Vector, Ops: []note.Op{}}
				if room -= len(got.Ops); got.Snapshot != nil {
					room -= len(got.Snapshot.Text)
				}
			}
			if room < 0 {
				t.Errorf("con %d letras de cada nota, una respuesta se pasa en %d", c.has, -room)
			}
			more = res.More
		}
		if complete != notes || rounds != c.rounds {
			t.Errorf("con %d letras de cada nota, en %d respuestas recibe %d notas de %d", c.has, rounds, complete, notes)
		}
	}
}

func TestLongRepliesAreCompressed(t *testing.T) {
	n := newNode(t)
	n.sync(laptop, one(noteID, note.Vector{}, write(t, newNote(t, noteID), laptop, 0, strings.Repeat("hola ", 200))))
	ask := func(has note.Vector, accepts string) (encoding string, body []byte) {
		request, _ := json.Marshal(api.SyncRequest{Notes: one(noteID, has, nil)})
		r := httptest.NewRequest("POST", "/v1/sync", bytes.NewReader(request))
		r.Header.Set("Authorization", "Bearer "+phone)
		r.Header.Set("Accept-Encoding", accepts)
		w := httptest.NewRecorder()
		n.ServeHTTP(w, r)
		return w.Header().Get("Content-Encoding"), w.Body.Bytes()
	}

	const browser = "gzip, deflate, br, zstd"
	encoding, plain := ask(note.Vector{}, "")
	if encoding != "" {
		t.Errorf("a quien no lo admite se le responde con %s", encoding)
	}
	if encoding, _ := ask(note.Vector{laptop: 1000}, browser); encoding != "" {
		t.Errorf("se comprime una respuesta de menos de %d bytes", minGzip)
	}
	var wg sync.WaitGroup
	for range 20 { // a la vez, para ver que no se mezclan
		wg.Go(func() {
			encoding, packed := ask(note.Vector{}, browser)
			if encoding != "gzip" || len(packed)*5 > len(plain) {
				t.Errorf("van %d bytes de %d, con %q", len(packed), len(plain), encoding)
				return
			}
			z, err := gzip.NewReader(bytes.NewReader(packed))
			if err != nil {
				t.Error(err)
				return
			}
			if text, err := io.ReadAll(z); err != nil || !bytes.Equal(text, plain) {
				t.Errorf("descomprimida no dice lo mismo: %v, %d bytes de %d", err, len(text), len(plain))
			}
		})
	}
	wg.Wait()
}

func TestWhenTheDiskFails(t *testing.T) {
	n := newNode(t)
	a := newNote(t, noteID)
	n.sync(laptop, one(noteID, note.Vector{}, write(t, a, laptop, 0, "hola")))

	// En /dev/full no cabe nada.
	log := filepath.Join(n.dir, "notes", strings.Replace(noteID, "/", ".", 1)+".log")
	if err := os.Rename(log, log+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/full", log); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(api.SyncRequest{Notes: one(noteID, note.Vector{laptop: 4}, write(t, a, laptop, 4, "!"))})
	if status, text := n.send("POST", "/v1/sync", "Bearer "+laptop, string(body)); status != 503 || text != `{"error":"storage"}` {
		t.Errorf("responde %d %s", status, text)
	}
	if !strings.Contains(n.out.String(), `"event":"disk_failed"`) {
		t.Errorf("el log no dice que ha fallado el disco:\n%s", n.out)
	}
	// Lo que había se sigue leyendo, y sin contar lo que no se pudo guardar.
	b := newNote(t, noteID)
	got := n.sync(phone, map[string]api.Update{}).Notes[noteID]
	if take(t, b, got); b.Text() != "hola" || got.Vector[laptop] != 4 {
		t.Errorf("a quien lee se le responde %+v", got.State)
	}
}

func TestCluster(t *testing.T) {
	// No pide sesión: es lo primero que pregunta un cliente.
	want := `{"servers":[{"id":"n1","url":"http://127.0.0.1:8001"}]}`
	if status, body := newNode(t).send("GET", "/v1/cluster", "", ""); status != 200 || body != want {
		t.Errorf("responde %d %s", status, body)
	}
}

// Muchos clientes a la vez, en la misma nota y en otras. Con -race se ve si algo se usa sin su
// cerrojo.
func TestManyClientsAtOnce(t *testing.T) {
	n := newNode(t)
	const clients, rounds = 8, 20
	replicas := make([]*note.Note, clients)
	var wg sync.WaitGroup
	for i := range clients {
		author := fmt.Sprintf("alice/%016x", i+1)
		replicas[i] = newNote(t, noteID)
		own := newNote(t, fmt.Sprintf("alice/%016x", 100+i))
		wg.Go(func() {
			for range rounds {
				have := replicas[i].Vector()
				request := one(noteID, have, write(t, replicas[i], author, 0, "x"))
				ownID := fmt.Sprintf("alice/%016x", 100+i)
				request[ownID] = api.Update{Vector: own.Vector(), Ops: write(t, own, author, 0, "y")}
				take(t, replicas[i], n.sync(author, request).Notes[noteID])
			}
		})
	}
	wg.Wait()
	for i, replica := range replicas {
		author := fmt.Sprintf("alice/%016x", i+1)
		take(t, replica, n.sync(author, one(noteID, replica.Vector(), nil)).Notes[noteID])
		if replica.Text() != strings.Repeat("x", clients*rounds) {
			t.Errorf("el cliente %d tiene %d letras, y tenían que ser %d", i, len(replica.Text()), clients*rounds)
		}
	}
}

// events lee el log, comprueba que todas las líneas dicen de quién son, y devuelve las que
// hablan de una operación.
func (n *node) events(op string) []string {
	n.t.Helper()
	var found []string
	for line := range strings.Lines(n.out.String()) {
		var e struct{ Time, Event, Node, Incarnation string }
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			n.t.Fatal(err)
		}
		if at, err := time.Parse(time.RFC3339, e.Time); err != nil || at.Location() != time.UTC ||
			e.Node != "n1" || e.Incarnation != n.store.Node.Incarnation {
			n.t.Errorf("no se sabe de quién es, o cuándo: %s", line)
		}
		if strings.Contains(line, `"`+op+`"`) {
			found = append(found, e.Event)
		}
	}
	return found
}

func TestEachEditLeavesATrace(t *testing.T) {
	n := newNode(t)
	a := newNote(t, noteID)
	n.sync(laptop, one(noteID, note.Vector{}, write(t, a, laptop, 0, "h")))
	n.sync(phone, map[string]api.Update{}) // no la tiene: se le da entera
	request := one(noteID, a.Vector(), write(t, a, laptop, 1, "ñ"))
	n.sync(laptop, request)
	n.sync(phone, one(noteID, note.Vector{laptop: 1}, nil))
	n.sync(laptop, request) // llega otra vez, y no se guarda otra vez (F9)
	if got := n.events("2@" + laptop); !slices.Equal(got, []string{"client_sync", "ops_stored", "client_sync", "client_sync"}) {
		t.Errorf("el rastro de la edición es %v\n%s", got, n.out)
	}

	// Preguntar sin que haya nada nuevo no se anota.
	before := n.out.String()
	n.sync(laptop, one(noteID, a.Vector(), nil))
	n.sync(phone, one(noteID, a.Vector(), nil))
	if after := n.out.String(); after != before {
		t.Errorf("se ha anotado %s", after[len(before):])
	}

	// Lo que se rechaza sí, y también qué se da con una instantánea.
	n.sync(bob, request)
	for _, want := range []string{
		`"client":"` + bob + `","note":"` + noteID + `","status":403,"received":["2@` + laptop + `"]}`,
		`"client":"` + phone + `","note":"` + noteID + `","status":200,"received":[],"snapshot":{"` + laptop + `":1}}`,
	} {
		if !strings.Contains(n.out.String(), want) {
			t.Errorf("no está %s en\n%s", want, n.out)
		}
	}
	if strings.Contains(n.out.String(), "ñ") {
		t.Errorf("el log dice lo que pone en la nota:\n%s", n.out)
	}
}

// Aunque el programa falle por dentro, hay respuesta, y la conexión sigue abierta.
func TestAFailureInsideIsAnswered(t *testing.T) {
	n := newNode(t)
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(n)
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	n.store = nil
	for range 3 {
		r, _ := http.NewRequest("POST", srv.URL+"/v1/sync", strings.NewReader(`{"notes": {}}`))
		r.Header.Set("Authorization", "Bearer "+laptop)
		res, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 500 || string(body) != `{"error":"internal"}` {
			t.Errorf("responde %d %s, %v", res.StatusCode, body, err)
		}
	}
	if opened.Load() != 1 {
		t.Errorf("se han abierto %d conexiones, y bastaba una", opened.Load())
	}
	if log := n.out.String(); strings.Count(log, `"event":"panic"`) != 3 || !strings.Contains(log, "sync.go:") {
		t.Errorf("el log no dice dónde ha fallado:\n%s", log)
	}
}
