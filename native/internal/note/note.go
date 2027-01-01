package note

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Note es una réplica de una nota. No se puede usar desde dos goroutines a la vez: el
// cerrojo lo pone quien la guarda.
type Note struct {
	vector  Vector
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

// Entry es el valor de un dato de la nota, con el id de la operación que lo escribió.
type Entry struct {
	ID    ID    `json:"id"`
	Value Value `json:"value"`
}

// New crea una réplica vacía de la nota con ese id.
func New(id string) (*Note, error) {
	if !noteFormat.MatchString(id) {
		return nil, fmt.Errorf("id de nota no válido: %q", id)
	}
	start := &element{}
	return &Note{
		vector:  Vector{},
		start:   start,
		byID:    map[ID]*element{{}: start},
		waiting: map[ID][]Op{},
		meta:    map[string]Entry{},
	}, nil
}

// Insert escribe char en la posición i del texto visible y devuelve la operación.
func (n *Note) Insert(author string, i int, char string) (Op, error) {
	left := n.left(i)
	if left == nil {
		return Op{}, fmt.Errorf("no existe la posición %d", i)
	}
	// La operación dice detrás de qué carácter va, no en qué posición: las posiciones cambian
	// según lo que haya llegado a cada réplica, y los ids no.
	return n.edit(author, Op{After: left.id, Char: char})
}

// Delete borra el carácter de la posición i del texto visible y devuelve la operación.
func (n *Note) Delete(author string, i int) (Op, error) {
	e := n.left(i + 1)
	if i < 0 || e == nil {
		return Op{}, fmt.Errorf("no existe la posición %d", i)
	}
	return n.edit(author, Op{Target: e.id})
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
	op.ID = ID{n.clock + 1, author}
	op.Seq = n.vector[author] + 1
	if _, err := n.Apply(op); err != nil {
		return Op{}, err
	}
	return op, nil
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
	last := n.vector[op.ID.Author]
	if op.Seq <= last {
		return Duplicate, nil
	}
	if op.Seq > last+1 {
		return Gap, nil
	}
	n.vector[op.ID.Author] = op.Seq
	// Regla de Lamport: lo que se escriba después tendrá un id mayor que todo lo visto.
	n.clock = max(n.clock, op.ID.Counter)
	return n.integrate(op), nil
}

// integrate lleva una operación aceptada al estado de la nota o, si falta el carácter del que
// depende, la deja esperando.
func (n *Note) integrate(op Op) Result {
	if need := op.needs(); n.byID[need] == nil {
		n.waiting[need] = append(n.waiting[need], op)
		return Waiting
	}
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
	left := n.byID[op.After]
	for left.next != nil && left.next.id.Compare(op.ID) > 0 {
		left = left.next
	}
	char, _ := utf8.DecodeRuneInString(op.Char)
	e := &element{id: op.ID, char: char, next: left.next}
	left.next = e
	n.byID[op.ID] = e
}

// write da un valor a un dato de la nota. Entre varias escrituras gana la de id mayor, llegue
// en el orden que llegue.
func (n *Note) write(name string, e Entry) {
	if e.ID.Compare(n.meta[name].ID) > 0 {
		n.meta[name] = e
	}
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
	ops := slices.Concat(slices.Collect(maps.Values(n.waiting))...)
	slices.SortFunc(ops, func(a, b Op) int { return a.ID.Compare(b.ID) })
	return ops
}
