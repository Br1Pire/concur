// Package client es un dispositivo: guarda sus notas, deja editarlas sin red y las sincroniza con
// un servidor cuando puede. Es el mismo código en la línea de comandos y en el navegador, así que
// no sabe dónde se guardan las cosas: quien lo usa le da un Storage.
package client

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"concur/internal/note"
)

// Client es un dispositivo de un usuario. Se puede usar desde varias goroutines.
type Client struct {
	Author string // usuario/dispositivo, el autor de todo lo que se edita aquí

	storage Storage
	url     string // del servidor
	http    *http.Client
	edited  chan struct{} // avisa de que hay algo nuevo que enviar

	mu          sync.Mutex // protege lo que sigue; con él tomado no se usa nunca la red
	notes       map[string]*replica
	broken      error // por qué no se ha podido guardar
	base, added int   // bytes guardados en la última copia entera, y después de ella
	minJournal  int   // con menos que esto añadido, no se hace otra copia entera
}

// replica es una nota en este dispositivo.
type replica struct {
	*note.Note
	pending   []note.Op // las ediciones propias sin confirmar
	sent      int       // hasta qué número las tenía el servidor la última vez que respondió
	confirmed int       // hasta qué número están confirmadas
}

// New crea una nota vacía y devuelve su id. Los demás la ven cuando tenga algo escrito.
func (c *Client) New() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := newID(c.user())
	return id, c.commit(record{Note: id})
}

// End es la posición que hay detrás del último carácter.
const End = -1

// Insert escribe text en la posición i de una nota. Una posición solo vale para el texto que hay en
// ese momento: si llega algo de otro dispositivo, las siguientes se mueven. Por eso End se mira
// aquí, con el cerrojo tomado, y no antes de llamar.
func (c *Client) Insert(id string, i int, text string) error {
	return c.edit(id, func(n *note.Note) ([]note.Op, error) {
		if i == End {
			i = utf8.RuneCountInString(n.Text())
		}
		return n.Insert(c.Author, i, text)
	})
}

// Delete borra count caracteres de una nota a partir de la posición i, y devuelve los que eran.
func (c *Client) Delete(id string, i, count int) (erased string, err error) {
	err = c.edit(id, func(n *note.Note) ([]note.Op, error) {
		text := []rune(n.Text())
		ops, err := n.Delete(c.Author, i, count)
		if err == nil {
			erased = string(text[i : i+count])
		}
		return ops, err
	})
	return erased, err
}

// edit hace una edición en la réplica y la guarda. Hasta que no está guardada no se ve ni se
// envía, porque el cerrojo sigue tomado. Si se enviara antes y el dispositivo se apagara, al
// volver le daría el mismo número a otra edición, y las réplicas acabarían con textos distintos.
func (c *Client) edit(id string, change func(*note.Note) ([]note.Op, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.find(id)
	if err != nil {
		return err
	}
	ops, err := change(n.Note)
	if err != nil || len(ops) == 0 {
		return err
	}
	if err := c.commit(record{Note: id, Ops: ops, Sent: n.sent, Confirmed: n.confirmed}); err != nil {
		return err
	}
	select {
	case c.edited <- struct{}{}:
	default: // ya estaba avisado
	}
	return nil
}

// Notes devuelve los ids de las notas, en orden.
func (c *Client) Notes() ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Sorted(maps.Keys(c.notes)), c.broken
}

// Text devuelve el texto de una nota, tal como está en este dispositivo.
func (c *Client) Text(id string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.find(id)
	if err != nil {
		return "", err
	}
	return n.Text(), nil
}

// Progress dice por dónde van las ediciones propias de una nota. Avanzan en orden: las primeras
// están confirmadas, las siguientes, enviadas, y las últimas, solo en el dispositivo.
type Progress struct{ Confirmed, Sent, OnDevice int }

func (c *Client) Progress(id string) (Progress, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.find(id)
	if err != nil {
		return Progress{}, err
	}
	total := n.Vector()[c.Author]
	confirmed := min(n.confirmed, total)
	sent := min(max(n.sent, confirmed), total)
	return Progress{confirmed, sent - confirmed, total - sent}, nil
}

func (c *Client) find(id string) (*replica, error) {
	if c.broken != nil {
		return nil, c.broken
	}
	if n := c.notes[id]; n != nil {
		return n, nil
	}
	return nil, fmt.Errorf("este dispositivo no tiene la nota %s", id)
}

func (c *Client) user() string {
	user, _, _ := strings.Cut(c.Author, "/")
	return user
}

// newID crea el id de un dispositivo o de una nota. Con 16 cifras al azar no hace falta preguntar
// a nadie si ya existe.
func newID(user string) string { return fmt.Sprintf("%s/%016x", user, rand.Uint64()) }
