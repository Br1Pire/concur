package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"concur/internal/note"
)

// Storage es donde un dispositivo guarda lo que tiene: una lista de registros JSON.
type Storage interface {
	// Load devuelve todos los registros, en orden.
	Load() ([][]byte, error)
	// Append añade registros. Cuando vuelve, ya están guardados.
	Append(records ...[]byte) error
	// Replace deja estos registros en lugar de los que hubiera. Si falla, quedan los de antes.
	Replace(records ...[]byte) error
}

// ErrStorage quiere decir que no se ha podido guardar. Ya no se sabe qué hay guardado de verdad,
// así que el dispositivo no muestra, edita ni envía nada hasta que se vuelva a abrir.
var ErrStorage = errors.New("no se puede guardar en este dispositivo")

// header es el primer registro: quién es este dispositivo.
type header struct {
	Version int    `json:"version"` // la del formato de los registros
	Author  string `json:"author"`
	Notes   int    `json:"notes"` // cuántos de los registros que siguen forman la última copia entera
}

const version = 1

// record es cualquier otro: lo que ha cambiado en una nota y cómo quedan las ediciones propias.
// Al arrancar se repiten todos, en orden, y el dispositivo queda como estaba.
type record struct {
	Note      string         `json:"note"`
	Snapshot  *note.Snapshot `json:"snapshot,omitempty"`
	Ops       []note.Op      `json:"ops,omitempty"`
	Sent      int            `json:"sent"`
	Confirmed int            `json:"confirmed"`
}

// Open abre el dispositivo que hay en storage y, si no hay ninguno, crea uno para ese usuario.
// Cuando haya red hablará con el servidor que está en url.
func Open(storage Storage, user, url string, http *http.Client) (*Client, error) {
	c := &Client{
		storage: storage, url: url, http: http,
		edited: make(chan struct{}, 1), notes: map[string]*replica{}, minJournal: 64 << 10,
	}
	records, err := storage.Load()
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		if c.Author = newID(user); !note.ValidName(c.Author) {
			return nil, fmt.Errorf("un dispositivo nuevo necesita un nombre de usuario, y %q no vale", user)
		}
		return c, c.compact()
	}
	var head header
	if err := json.Unmarshal(records[0], &head); err != nil {
		return nil, err
	}
	if head.Version != version {
		return nil, fmt.Errorf("lo guardado tiene el formato %d, y este programa usa el %d", head.Version, version)
	}
	if c.Author = head.Author; user != "" && user != c.user() {
		return nil, fmt.Errorf("este dispositivo es de %s, no de %s", c.user(), user)
	}
	for i, data := range records[1:] {
		var r record
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, err
		}
		if err := c.apply(r); err != nil {
			return nil, err
		}
		if i < head.Notes {
			c.base += len(data)
		} else {
			c.added += len(data)
		}
	}
	return c, nil
}

// commit incorpora unos cambios y los guarda, todos de una vez. Si alguno no es válido, los demás
// siguen adelante.
func (c *Client) commit(changes ...record) (invalid error) {
	if c.broken != nil {
		return c.broken
	}
	var records [][]byte
	for _, r := range changes {
		if err := c.apply(r); err != nil {
			invalid = err
			continue
		}
		data, err := json.Marshal(r)
		if err != nil {
			return c.fail(err)
		}
		records = append(records, data)
		c.added += len(data)
	}
	if len(records) == 0 {
		return invalid
	}
	if err := c.storage.Append(records...); err != nil {
		return c.fail(err)
	}
	if c.added > max(c.minJournal, c.base) {
		if err := c.compact(); err != nil {
			return err
		}
	}
	return invalid
}

// fail olvida lo que hay en memoria, porque puede tener algo que no está guardado.
func (c *Client) fail(err error) error {
	c.broken = fmt.Errorf("%w: %w", ErrStorage, err)
	clear(c.notes)
	return c.broken
}

// apply incorpora un cambio, recién hecho o leído al arrancar. Si no es válido no hace nada.
func (c *Client) apply(r record) error {
	n := c.notes[r.Note]
	if n == nil {
		empty, err := note.New(r.Note)
		if err != nil {
			return err
		}
		n = &replica{Note: empty}
	}
	if _, err := n.Acceptable(r.Ops); err != nil {
		return err
	}
	if r.Snapshot != nil {
		if err := n.Merge(*r.Snapshot); err != nil {
			return err
		}
	}
	for _, op := range r.Ops {
		// Las propias ya se aplicaron al editar, y repetirlas no cambia nada.
		if result, _ := n.Apply(op); result != note.Gap && op.ID.Author == c.Author {
			n.keep(op)
		}
	}
	n.sent, n.confirmed = r.Sent, r.Confirmed
	for len(n.pending) > 0 && n.pending[0].Seq <= n.confirmed {
		n.pending = n.pending[1:]
	}
	c.notes[r.Note] = n
	return nil
}

// keep guarda una edición propia hasta que esté confirmada.
func (n *replica) keep(op note.Op) {
	if last := len(n.pending) - 1; last < 0 || op.Seq > n.pending[last].Seq {
		n.pending = append(n.pending, op)
	}
}

// compact cambia todo lo guardado por una copia entera de cada nota, sin la historia de sus
// cambios. Las ediciones propias sin confirmar van aparte: una instantánea dice cómo queda el
// texto, pero de ella no salen las operaciones que hay que enviar.
func (c *Client) compact() error {
	head, err := json.Marshal(header{version, c.Author, len(c.notes)})
	if err != nil {
		return c.fail(err)
	}
	records := [][]byte{head}
	c.base, c.added = 0, 0
	for id, n := range c.notes {
		snapshot := n.Snapshot()
		data, err := json.Marshal(record{id, &snapshot, n.pending, n.sent, n.confirmed})
		if err != nil {
			return c.fail(err)
		}
		records = append(records, data)
		c.base += len(data)
		n.TrimLog(n.Vector()) // un dispositivo solo envía lo suyo, y eso está en pending
	}
	if err := c.storage.Replace(records...); err != nil {
		return c.fail(err)
	}
	return nil
}

// Memory guarda en memoria. Sirve para los tests y para simular muchos dispositivos.
type Memory struct{ records [][]byte }

func (m *Memory) Load() ([][]byte, error) { return m.records, nil }

func (m *Memory) Append(records ...[]byte) error {
	m.records = append(m.records, records...)
	return nil
}

func (m *Memory) Replace(records ...[]byte) error {
	m.records = records
	return nil
}
