// El programa concur es un dispositivo: guarda sus notas en un directorio, las edita sin necesidad
// de red y las sincroniza con un servidor cuando puede.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"concur/internal/client"
	"concur/internal/store"
)

const usage = `concur -user alice        abre una sesión, que se sincroniza sola y lee órdenes
concur <orden>            hace una sola cosa y acaba
concur load [opciones]    simula muchos dispositivos a la vez

Opciones:
`

func main() {
	home, _ := os.UserHomeDir()
	user := flag.String("user", "", "nombre de usuario; solo hace falta la primera vez")
	dir := flag.String("dir", filepath.Join(home, ".concur"), "directorio del dispositivo")
	url := flag.String("server", "http://127.0.0.1:8001", "servidor")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, usage)
		flag.PrintDefaults()
		fmt.Fprint(os.Stderr, "\nÓrdenes:\n", help)
	}
	flag.Parse()
	var err error
	if flag.Arg(0) == "load" {
		err = load(*user, *url, flag.Args()[1:])
	} else {
		err = run(*user, *dir, *url, strings.Join(flag.Args(), " "))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "concur:", err)
		os.Exit(1)
	}
}

func run(user, dir, url, command string) error {
	journal, err := store.OpenJournal(dir)
	if err != nil {
		return err
	}
	defer journal.Close()
	c, err := client.Open(journal, user, url, &http.Client{})
	if err != nil {
		return err
	}
	s := &session{Client: c, url: url, out: os.Stdout}
	s.sync()
	if command == "" {
		err = s.interactive(os.Stdin)
	} else {
		err = s.do(command)
	}
	s.sync()
	if last := s.last(); last != nil {
		fmt.Fprintln(os.Stderr, "sin sincronizar:", last)
	}
	return err
}
