// Package store guarda en el disco lo que tiene un servidor y lo recupera al arrancar. Nada
// cuenta como recibido hasta que está en el disco: por eso el vector de una nota dice lo que
// este servidor tiene guardado de verdad, y los demás pueden contarlo como una copia.
//
// También lleva el diario de un dispositivo de la línea de comandos (Journal).
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"concur/internal/note"
)

// Store es el directorio de datos de un servidor:
//
//	node                     quién es este servidor
//	notes/<nota>.snapshot    la nota entera, sin su historia
//	notes/<nota>.log         las operaciones aceptadas desde entonces, en orden
//
// Se puede usar desde varias goroutines. Cada nota tiene su cerrojo, y lo toma quien la usa.
type Store struct {
	Node Node
	Torn []string // las notas que tenían al final algo a medio escribir, ya descartado

	dir    string
	lock   *os.File
	minLog int64 // por debajo de este tamaño, un log no se recorta

	mu     sync.Mutex // protege lo que sigue
	notes  map[string]*Note
	failed error
}

// ErrDisk quiere decir que una escritura ha fallado. Desde entonces no se acepta nada, en
// ninguna nota, hasta volver a abrir el directorio. Repetir la escritura no es seguro: después
// de un fsync que falla, el siguiente puede decir que sí sin haber guardado nada. Al volver a
// abrir se lee del disco, y se sabe qué hay de verdad.
var ErrDisk = errors.New("no se puede escribir en el disco")

// Node es la identidad de un servidor. La encarnación se crea con el directorio de datos. Si
// el servidor vuelve sin su disco, lleva otra, y los demás saben que ya no tiene lo que tenía.
type Node struct {
	Version     int    `json:"version"` // la del formato de los archivos
	ID          string `json:"id"`
	Incarnation string `json:"incarnation"`
}

const version = 1

// Open abre el directorio de datos del servidor id o, si no existe, lo crea. Cuando termina ya
// está todo en memoria, y el servidor puede empezar a atender.
func Open(dir, id string) (*Store, error) {
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o700); err != nil {
		return nil, err
	}
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, lock: lock, minLog: 64 << 10, notes: map[string]*Note{}}
	if err = s.identify(id); err == nil {
		err = s.loadNotes()
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Close deja que otro proceso use el directorio. No hay nada más que hacer, porque todo está
// ya en el disco: pararse bien y caer de golpe son lo mismo.
func (s *Store) Close() error { return s.lock.Close() }

// lockDir impide que dos procesos usen a la vez el mismo directorio, que serían dos servidores
// con la misma identidad. El sistema quita el cerrojo al terminar el proceso, aunque lo maten.
func lockDir(dir string) (*os.File, error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		d.Close()
		return nil, fmt.Errorf("otro proceso está usando %s: %w", dir, err)
	}
	return d, nil
}

// identify lee quién es este servidor. En un directorio nuevo, lo anota.
func (s *Store) identify(id string) error {
	path := filepath.Join(s.dir, "node")
	_, err := readOne(path, &s.Node)
	if errors.Is(err, fs.ErrNotExist) {
		s.Node = Node{version, id, fmt.Sprintf("%016x", rand.Uint64())}
		if _, err := replace(path, s.Node); err != nil {
			return err
		}
		return syncDir(filepath.Dir(s.dir)) // ahí está el nombre del directorio nuevo
	}
	if err != nil {
		return err
	}
	if s.Node.Version != version {
		return fmt.Errorf("%s tiene el formato %d, y este programa usa el %d", s.dir, s.Node.Version, version)
	}
	if s.Node.ID != id {
		return fmt.Errorf("%s es el directorio de %s, no de %s", s.dir, s.Node.ID, id)
	}
	return nil
}

func (s *Store) loadNotes() error {
	dir := filepath.Join(s.dir, "notes")
	if err := syncDir(dir); err != nil { // puede que el proceso anterior cayera antes de hacerlo
		return err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		ext := filepath.Ext(f.Name())
		id := strings.Replace(strings.TrimSuffix(f.Name(), ext), ".", "/", 1)
		switch {
		case ext == ".tmp": // una instantánea que no se terminó
			err = os.Remove(filepath.Join(dir, f.Name()))
		case (ext == ".log" || ext == ".snapshot") && s.notes[id] == nil:
			var n *Note
			if n, err = s.Note(id); err == nil {
				err = n.load()
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Note devuelve una nota. Si no existe la crea vacía, y llega al disco con su primera
// operación.
func (s *Store) Note(id string) (*Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.notes[id]; n != nil {
		return n, nil
	}
	replica, err := note.New(id)
	if err != nil {
		return nil, err
	}
	// Un nombre de usuario no lleva puntos, así que del archivo se vuelve a sacar el id.
	path := filepath.Join(s.dir, "notes", strings.Replace(id, "/", ".", 1))
	n := &Note{Note: replica, ID: id, store: s, path: path}
	s.notes[id] = n
	return n, nil
}

// Notes devuelve todas las notas, sin ningún orden. Alguna puede estar vacía: se ha pedido, pero
// no ha llegado a tener ninguna operación.
func (s *Store) Notes() []*Note {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Values(s.notes))
}

// fail anota que el disco ha fallado, y failure dice si ya ha fallado.
func (s *Store) fail(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = fmt.Errorf("%w: %w", ErrDisk, err)
	return s.failed
}

func (s *Store) failure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}
