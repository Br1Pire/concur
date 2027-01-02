package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"concur/internal/client"
)

const help = `new                            crea una nota y dice su id
list                           las notas, cada una con su primera línea
read <nota>                    el texto de una nota
insert <nota> <pos> <texto>    escribe en una posición: 0 es el principio, y end, el final
delete <nota> <pos> [cuántos]  borra a partir de una posición
status                         si se sincroniza, y por dónde van las ediciones de cada nota
help
exit

Una nota se nombra con las primeras cifras de su id.
`

// commands son las órdenes, con los argumentos que admite cada una.
var commands = map[string]struct {
	min, max int
	do       func(s *session, args []string) error
}{
	"new":    {0, 0, (*session).new},
	"list":   {0, 0, (*session).list},
	"read":   {1, 1, (*session).read},
	"insert": {3, 3, (*session).insert},
	"delete": {2, 3, (*session).delete},
	"status": {0, 0, (*session).status},
	"help":   {0, 0, (*session).help},
}

// session es un dispositivo que obedece órdenes.
type session struct {
	*client.Client
	url string
	out io.Writer

	mu  sync.Mutex
	err error // cómo acabó el último intento de sincronizar
}

// interactive lee órdenes hasta exit o hasta que se acaben. Mientras, el dispositivo se sincroniza
// solo.
func (s *session) interactive(in *os.File) error {
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		s.Run(ctx, s.synced)
		close(stopped)
	}()
	defer func() {
		stop()
		<-stopped
	}()
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 1<<20)
	for s.prompt(in); lines.Scan() && lines.Text() != "exit"; s.prompt(in) {
		err := s.do(lines.Text())
		if errors.Is(err, client.ErrStorage) {
			return err
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	return lines.Err()
}

// prompt pide una orden, si quien las da es una persona.
func (s *session) prompt(in *os.File) {
	if info, err := in.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return
	}
	state := ""
	if s.last() != nil {
		state = " (sin sincronizar)"
	}
	name := s.Author[:len(s.Author)-12] // con cuatro cifras del id basta
	fmt.Fprintf(os.Stderr, "%s%s> ", name, state)
}

// do hace lo que dice una línea.
func (s *session) do(line string) error {
	args := strings.Fields(line)
	if strings.HasPrefix(line, "insert ") {
		args = strings.SplitN(line, " ", 4) // el texto va tal cual, con sus espacios
	}
	if len(args) == 0 {
		return nil
	}
	c, ok := commands[args[0]]
	if args = args[1:]; !ok || len(args) < c.min || len(args) > c.max {
		return fmt.Errorf("no se entiende %q; con help se ven las órdenes", line)
	}
	return c.do(s, args)
}

func (s *session) new([]string) error {
	id, err := s.New()
	if err != nil {
		return err
	}
	fmt.Fprintln(s.out, id)
	return nil
}

func (s *session) list([]string) error {
	ids, err := s.Notes()
	for _, id := range ids {
		text, err := s.Text(id)
		if err != nil {
			return err
		}
		first, _, _ := strings.Cut(text, "\n")
		fmt.Fprintln(s.out, id, first)
	}
	return err
}

func (s *session) read(args []string) error {
	id, err := s.find(args[0])
	if err != nil {
		return err
	}
	text, err := s.Text(id)
	if err != nil {
		return err
	}
	fmt.Fprintln(s.out, text)
	return nil
}

func (s *session) insert(args []string) error {
	id, i, err := s.place(args)
	if err != nil {
		return err
	}
	return s.Insert(id, i, args[2])
}

func (s *session) delete(args []string) error {
	id, i, err := s.place(args)
	if err != nil {
		return err
	}
	count := 1
	if len(args) == 3 {
		if count, err = strconv.Atoi(args[2]); err != nil {
			return fmt.Errorf("no se entiende cuántos borrar: %q", args[2])
		}
	}
	_, err = s.Delete(id, i, count)
	return err
}

func (s *session) status([]string) error {
	state := "sincronizado"
	if err := s.last(); err != nil {
		state = "sin sincronizar: " + err.Error()
	}
	fmt.Fprintf(s.out, "%s con %s, %s\n", s.Author, s.url, state)
	ids, err := s.Notes()
	for _, id := range ids {
		p, err := s.Progress(id)
		if err != nil {
			return err
		}
		fmt.Fprintf(s.out, "%s  en el dispositivo %d, enviadas %d, confirmadas %d\n", id, p.OnDevice, p.Sent, p.Confirmed)
	}
	return err
}

func (s *session) help([]string) error {
	fmt.Fprint(s.out, help)
	return nil
}

// find busca la única nota cuyo id empieza así. El usuario de delante se puede omitir.
func (s *session) find(prefix string) (string, error) {
	ids, err := s.Notes()
	if err != nil {
		return "", err
	}
	var found []string
	for _, id := range ids {
		_, digits, _ := strings.Cut(id, "/")
		if strings.HasPrefix(digits, prefix) || strings.HasPrefix(id, prefix) {
			found = append(found, id)
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("hay %d notas que empiezan por %q", len(found), prefix)
	}
	return found[0], nil
}

// place entiende los dos primeros argumentos de una edición: la nota y la posición.
func (s *session) place(args []string) (id string, i int, err error) {
	if id, err = s.find(args[0]); err != nil {
		return "", 0, err
	}
	if args[1] == "end" {
		text, err := s.Text(id)
		return id, utf8.RuneCountInString(text), err
	}
	if i, err = strconv.Atoi(args[1]); err != nil {
		return "", 0, fmt.Errorf("no se entiende la posición %q", args[1])
	}
	return id, i, nil
}

func (s *session) sync() { s.synced(syncAll(s.Client)) }

// syncAll sincroniza hasta que no quede nada por enviar ni por recibir.
func syncAll(c *client.Client) (err error) {
	for more := true; more; {
		more, err = c.Sync(context.Background())
	}
	return err
}

// synced anota cómo ha acabado un intento de sincronizar.
func (s *session) synced(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func (s *session) last() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}
