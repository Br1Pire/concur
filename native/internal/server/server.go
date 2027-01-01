// Package server es lo que hace un servidor: recibe las ediciones de cada dispositivo, las guarda
// y le da lo que le falta (secciones 5 y 5.1 del contrato 2.0).
package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"concur/internal/api"
	"concur/internal/store"
)

// Server responde las peticiones de los clientes.
type Server struct {
	http.Handler
	store    *store.Store
	log      *slog.Logger
	maxReply int // cuánto cabe en una respuesta, contando operaciones y caracteres
}

// New prepara un servidor que guarda sus notas en s y forma parte de cluster.
func New(s *store.Store, cluster api.Cluster, log *slog.Logger) *Server {
	mux := http.NewServeMux()
	srv := &Server{
		Handler:  alwaysAnswer(mux, log),
		store:    s,
		log:      log,
		maxReply: 10000, // alrededor de 1 MB
	}
	mux.HandleFunc("POST /v1/sync", srv.sync)
	mux.HandleFunc("GET /v1/cluster", func(w http.ResponseWriter, _ *http.Request) {
		respond(w, http.StatusOK, cluster)
	})
	return srv
}

func respond(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(data)
}

// reject rechaza la petición entera, con un código de la tabla del contrato.
func reject(w http.ResponseWriter, status int, code string) {
	respond(w, status, api.Error{Code: code})
}

// alwaysAnswer hace que también haya respuesta si el programa falla por dentro. Por sí solo, Go
// cortaría la conexión, y un navegador volvería a enviar la petición hasta diez veces.
func alwaysAnswer(h http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if failure := recover(); failure != nil {
				log.Info("panic", "path", r.URL.Path, "error", fmt.Sprint(failure), "stack", string(debug.Stack()))
				reject(w, http.StatusInternalServerError, "internal")
			}
		}()
		h.ServeHTTP(w, r)
	})
}
