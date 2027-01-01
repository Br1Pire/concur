package note

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Note es una réplica de una nota. No se puede usar desde dos goroutines a la vez: el
// cerrojo lo pone quien la guarda.
type Note struct {
	owner   string // va en el id de la nota, así que no cambia nunca
	vector  Vector
	log     map[string][]Op  // de cada autor, sus últimas operaciones hasta la de vector
	clock   int              // el contador más alto que conoce
	start   *element         // el principio del texto; los caracteres van detrás, en orden
	byID    map[ID]*element  // start está con el ID cero
	waiting map[ID][]Op      // operaciones que esperan a un carácter que no ha llegado
	meta    map[string]Entry // los datos de la nota
}

// Vector dice cuántas operaciones se tienen de cada autor, contadas desde la primera.
type Vector map[string]int

// element es un carácter del texto. Cuando se borra, se queda en su sitio sin la letra, como
// marca de borrado, porque otra réplica puede estar escribiendo detrás de él.
type element struct {
	id      ID
	char    rune
	deleted bool
	next    *element
}

func (e *element) erase() { e.char, e.deleted = 0, true }

// New crea una réplica vacía de la nota con ese id.
func New(id string) (*Note, error) {
	if !validName.MatchString(id) {
		return nil, fmt.Errorf("id de nota no válido: %q", id)
	}
	owner, _, _ := strings.Cut(id, "/")
	start := &element{}
	return &Note{
		owner:   owner,
		vector:  Vector{},
		log:     map[string][]Op{},
		start:   start,
		byID:    map[ID]*element{{}: start},
		waiting: map[ID][]Op{},
		meta:    map[string]Entry{},
	}, nil
}

// Insert escribe text en la posición i del texto visible y devuelve las operaciones, una por
// carácter.
func (n *Note) Insert(author string, i int, text string) ([]Op, error) {
	left := n.left(i)
	if left == nil {
		return nil, fmt.Errorf("no existe la posición %d", i)
	}
	// Una operación dice detrás de qué carácter va, no en qué posición: las posiciones cambian
	// según lo que haya llegado a cada réplica, y los ids no.
	after := left.id
	var ops []Op
	for _, char := range text {
		op, err := n.edit(author, Op{After: after, Char: string(char)})
		if err != nil {
			return ops, err
		}
		ops = append(ops, op)
		after = op.ID
	}
	return ops, nil
}

// Delete borra count caracteres del texto visible a partir de la posición i y devuelve las
// operaciones, una por carácter.
func (n *Note) Delete(author string, i, count int) ([]Op, error) {
	left := n.left(i)
	if left == nil || count < 0 || n.left(i+count) == nil {
		return nil, fmt.Errorf("no hay %d caracteres en la posición %d", count, i)
	}
	var ops []Op
	for e := left.next; len(ops) < count; e = e.next {
		if e.deleted {
			continue
		}
		op, err := n.edit(author, Op{Target: e.id})
		if err != nil {
			return ops, err
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// left devuelve lo que queda a la izquierda de la posición i: el carácter visible anterior o,
// en la posición 0, el principio del texto. Si no existe esa posición, devuelve nil.
func (n *Note) left(i int) *element {
	for e := n.start; e != nil && i >= 0; e = e.next {
		if e.deleted {
			continue
		}
		if i == 0 {
			return e
		}
		i--
	}
	return nil
}

// edit numera una edición hecha en este dispositivo y la aplica como cualquier otra.
func (n *Note) edit(author string, op Op) (Op, error) {
	if !validName.MatchString(author) {
		return Op{}, fmt.Errorf("autor no válido: %q", author)
	}
	op.ID = ID{n.clock + 1, author}
	op.Seq = n.vector[author] + 1
	if err := n.Validate(op); err != nil {
		return Op{}, err
	}
	_, err := n.Apply(op)
	return op, err
}

// Result dice qué ha pasado con una operación.
type Result string

const (
	Applied   Result = "applied"
	Waiting   Result = "waiting"   // aceptada, pero falta el carácter del que depende
	Duplicate Result = "duplicate" // ya estaba
	Gap       Result = "gap"       // falta una anterior de su autor: no se acepta todavía
)

// Apply incorpora una operación, propia o de otra réplica. Repetirla no cambia nada.
func (n *Note) Apply(op Op) (Result, error) {
	if err := op.check(); err != nil {
		return "", err
	}
	// Las de cada autor se aceptan en orden. Por eso basta un número para saber cuáles hay.
	author := op.ID.Author
	last := n.vector[author]
	if op.Seq <= last {
		return Duplicate, nil
	}
	if op.Seq > last+1 {
		return Gap, nil
	}
	n.vector[author] = op.Seq
	n.log[author] = append(n.log[author], op)
	return n.integrate(op), nil
}

// Acceptable devuelve las operaciones de ops que Apply aceptaría ahora, en ese orden, sin
// cambiar nada. Un servidor las guarda en el disco antes de aplicarlas.
func (n *Note) Acceptable(ops []Op) ([]Op, error) {
	var accepted []Op
	vector := n.Vector()
	for _, op := range ops {
		if err := op.check(); err != nil {
			return nil, err
		}
		if author := op.ID.Author; op.Seq == vector[author]+1 {
			vector[author]++
			accepted = append(accepted, op)
		}
	}
	return accepted, nil
}

// integrate lleva una operación aceptada al estado de la nota o, si falta el carácter del que
// depende, la deja esperando.
func (n *Note) integrate(op Op) Result {
	// Regla de Lamport: lo que se escriba después tendrá un id mayor que todo lo visto.
	n.clock = max(n.clock, op.ID.Counter)
	if need := op.needs(); n.byID[need] == nil {
		n.waiting[need] = append(n.waiting[need], op)
		return Waiting
	}
	// Con una cola y no con recursión: en WebAssembly, una cadena de 20 000 operaciones en
	// espera desborda la pila.
	for ready := []Op{op}; len(ready) > 0; {
		op, ready = ready[0], ready[1:]
		switch {
		case op.Set != "":
			n.write(op.Set, Entry{op.ID, op.Value})
		case op.Target != (ID{}):
			n.byID[op.Target].erase()
		default:
			n.place(op)
			// Ya se puede aplicar lo que esperaba a este carácter.
			ready = append(ready, n.waiting[op.ID]...)
			delete(n.waiting, op.ID)
		}
	}
	return Applied
}

// place pone un carácter nuevo detrás de su ancla. Ahí puede haber otros que se escribieron a
// la vez en el mismo sitio: los de id mayor se saltan, junto con lo que cuelga de ellos. Los
// ids son iguales en todas las réplicas, así que el orden también.
func (n *Note) place(op Op) {
	if n.byID[op.ID] != nil {
		return // ya está
	}
	left := n.byID[op.After]
	for left.next != nil && left.next.id.Compare(op.ID) > 0 {
		left = left.next
	}
	char, _ := utf8.DecodeRuneInString(op.Char)
	e := &element{id: op.ID, char: char, next: left.next}
	left.next = e
	n.byID[op.ID] = e
}

// Text devuelve el texto visible.
func (n *Note) Text() string {
	var b strings.Builder
	for e := n.start.next; e != nil; e = e.next {
		if !e.deleted {
			b.WriteRune(e.char)
		}
	}
	return b.String()
}

// Vector devuelve una copia del vector de la réplica.
func (n *Note) Vector() Vector { return maps.Clone(n.vector) }

// Waiting devuelve las operaciones aceptadas que esperan al carácter del que dependen.
func (n *Note) Waiting() []Op {
	ops := []Op{}
	for _, waiting := range n.waiting {
		ops = append(ops, waiting...)
	}
	return sortByID(ops)
}

// ErrNotInLog quiere decir que alguna operación de las que le faltan a la otra réplica ya no
// está en el log, así que hay que enviarle una instantánea.
var ErrNotInLog = errors.New("faltan operaciones que ya no están en el log")

// Missing devuelve las operaciones que le faltan a una réplica que tiene el vector v.
func (n *Note) Missing(v Vector) ([]Op, error) {
	ops := []Op{}
	for author, last := range n.vector {
		log := n.log[author]
		lacks := last - v[author]
		if lacks > len(log) {
			return nil, ErrNotInLog
		}
		if lacks > 0 {
			ops = append(ops, log[len(log)-lacks:]...)
		}
	}
	// Así cada una sale detrás de la que necesita, porque la que necesita tiene un id menor.
	return sortByID(ops), nil
}

// TrimLog quita del log las operaciones que cuenta v. A quien le falte alguna de ellas habrá
// que enviarle una instantánea.
func (n *Note) TrimLog(v Vector) {
	for author, log := range n.log {
		gone := n.vector[author] - len(log) // las que ya no estaban
		if old := min(v[author]-gone, len(log)); old > 0 {
			n.log[author] = slices.Clone(log[old:])
		}
	}
}

func sortByID(ops []Op) []Op {
	slices.SortFunc(ops, func(a, b Op) int { return a.ID.Compare(b.ID) })
	return ops
}
