package note

import (
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Snapshot es la nota entera, sin la historia de sus operaciones (sección 5.2 del contrato).
// Dos réplicas que han aceptado las mismas dan la misma instantánea.
type Snapshot struct {
	Vector  Vector           `json:"vector"`
	Clock   int              `json:"clock"`
	Text    []Span           `json:"text"`
	Meta    map[string]Entry `json:"meta"`
	Waiting []Op             `json:"waiting"`
}

// Span es un tramo del texto: un carácter o, si Char está vacío, uno o varios borrados que
// van seguidos y son del mismo autor, con contadores de First a Last.Counter.
type Span struct {
	First int
	Last  ID
	Char  string
}

// Snapshot devuelve la instantánea de la nota. No comparte memoria con ella.
func (n *Note) Snapshot() Snapshot {
	text := []Span{}
	for e := n.start.next; e != nil; e = e.next {
		if !e.deleted {
			text = append(text, Span{e.id.Counter, e.id, string(e.char)})
			continue
		}
		first := e.id.Counter
		for e.next != nil && e.next.deleted && e.next.id == (ID{e.id.Counter + 1, e.id.Author}) {
			e = e.next
		}
		text = append(text, Span{first, e.id, ""})
	}
	return Snapshot{n.Vector(), n.clock, text, maps.Clone(n.meta), n.Waiting()}
}

// Merge junta la instantánea de otra réplica con lo que esta ya tiene. Queda lo mismo que si
// se hubieran pasado las operaciones. Si la instantánea no es válida, no cambia nada.
func (n *Note) Merge(s Snapshot) error {
	if err := s.check(); err != nil {
		return err
	}
	var left ID
	for _, span := range s.Text {
		id := ID{span.First, span.Last.Author}
		for ; id.Counter <= span.Last.Counter; id.Counter++ {
			if n.byID[id] == nil {
				// Su ancla puede estar más a la izquierda. Pero entre ella y él solo hay ids
				// mayores que el suyo, que place saltaría: desde el de al lado se llega igual.
				n.integrate(Op{ID: id, After: left, Char: span.Char})
			}
			if span.Char == "" {
				n.byID[id].erase()
			}
			left = id
		}
	}
	for name, e := range s.Meta {
		n.write(name, e)
	}
	for _, op := range s.Waiting {
		if op.Seq > n.vector[op.ID.Author] {
			n.integrate(op)
		}
	}
	for author, last := range s.Vector {
		if last > n.vector[author] {
			n.vector[author] = last
			delete(n.log, author) // le faltan las que solo conoce por la instantánea
		}
	}
	n.clock = max(n.clock, s.Clock)
	return nil
}

// check mira que el vector y el reloj cuenten todo lo que trae la instantánea. Si no contaran
// un carácter, su inserción se aplicaría otra vez al llegar, y saldría dos veces.
func (s Snapshot) check() error {
	chars := Vector{}
	for _, span := range s.Text {
		author := span.Last.Author
		chars[author] += span.Last.Counter - span.First + 1
		if chars[author] > s.Vector[author] || span.Last.Counter > s.Clock {
			return fmt.Errorf("el vector o el reloj no cuentan %+v", span)
		}
	}
	for name, e := range s.Meta {
		if e.Value == "" || e.ID.Counter > s.Clock {
			return fmt.Errorf("dato no válido: %s, %+v", name, e)
		}
	}
	for _, op := range s.Waiting {
		if op.check() != nil || op.Seq > s.Vector[op.ID.Author] || op.ID.Counter > s.Clock {
			return fmt.Errorf("operación en espera no válida: %+v", op)
		}
	}
	return nil
}

// Un tramo va en JSON como ["1@autor", "h"], ["4@autor"] o ["2..5@autor"].
func (s Span) MarshalJSON() ([]byte, error) {
	item := []string{s.Last.String()}
	if s.First < s.Last.Counter {
		item[0] = strconv.Itoa(s.First) + ".." + item[0]
	}
	if s.Char != "" {
		item = append(item, s.Char)
	}
	return json.Marshal(item)
}

func (s *Span) UnmarshalJSON(b []byte) (err error) {
	var item []string
	if err := json.Unmarshal(b, &item); err != nil {
		return err
	}
	if len(item) != 1 && (len(item) != 2 || utf8.RuneCountInString(item[1]) != 1) {
		return fmt.Errorf("tramo no válido: %s", b)
	}
	first, last, isRange := strings.Cut(item[0], "..")
	if !isRange {
		last = first
	}
	if s.Last, err = ParseID(last); err != nil {
		return err
	}
	s.First, s.Char = s.Last.Counter, strings.Join(item[1:], "")
	if isRange {
		s.First, err = strconv.Atoi(first)
		if err != nil || s.First < 1 || s.First >= s.Last.Counter || s.Char != "" {
			return fmt.Errorf("rango no válido: %s", b)
		}
	}
	return nil
}
