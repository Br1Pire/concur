// Package api es lo que comparten los dos extremos de una conexión, sean un cliente y un
// servidor o dos servidores.
package api

import "net/http"

// NewServer prepara un servidor HTTP que responde con h.
func NewServer(h http.Handler) *http.Server {
	// Solo HTTP/1.1. Si no se dice nada, sobre TLS se acaba usando HTTP/2, que lleva todas
	// las peticiones de un cliente por una sola conexión: un paquete perdido las retrasa a
	// todas, también a los latidos.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Server{Handler: h, Protocols: protocols}
}
