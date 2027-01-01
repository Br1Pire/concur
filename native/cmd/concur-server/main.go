// El programa concur-server es un servidor de Concur. Escribe su log en la salida estándar.
//
// Para pararlo basta con matarlo: lo que ha respondido que tiene está ya en el disco.
package main

import (
	"flag"
	"log"
	"net"
	"os"

	"concur/internal/api"
	"concur/internal/server"
	"concur/internal/store"
)

func main() {
	id := flag.String("id", "n1", "nombre del servidor")
	addr := flag.String("addr", "127.0.0.1:8001", "dirección en la que escucha")
	dir := flag.String("dir", "", "directorio de datos")
	flag.Parse()
	if *dir == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	log.Fatal(run(*id, *addr, *dir))
}

func run(id, addr, dir string) error {
	s, err := store.Open(dir, id)
	if err != nil {
		return err
	}
	log := server.NewLog(os.Stdout, s.Node)
	log.Info("start", "notes", len(s.Notes()), "torn", append([]string{}, s.Torn...))
	// El puerto se abre con todo ya leído del disco. Antes, una respuesta diría que falta algo que
	// sí está.
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	url := "http://" + addr
	log.Info("listening", "url", url)
	cluster := api.Cluster{Servers: []api.Server{{ID: id, URL: url}}}
	return api.NewServer(server.New(s, cluster, log)).Serve(l)
}
