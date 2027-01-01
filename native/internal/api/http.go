// Package api es lo que comparten los dos extremos de una conexión, sean un cliente y un
// servidor o dos servidores.
package api

import (
	"crypto/tls"
	"net/http"
)

// NewServer prepara un servidor HTTP que responde con h.
func NewServer(h http.Handler) *http.Server {
	// Solo HTTP/1.1, para que todos los clientes se comporten igual. Si no se dice nada, un
	// navegador usa HTTP/2, que lleva todas sus peticiones al servidor por una sola conexión,
	// y ahí un paquete perdido las retrasa a todas.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Server{Handler: h, Protocols: protocols}
}

// NewClient prepara un cliente HTTP que se fía de los certificados que diga config.
//
// Si un POST se queda sin respuesta, devuelve el error y no lo repite: reintentar es cosa de
// quien llama, que sabe con qué ids y en qué servidor. Un GET sí puede repetirlo. Dentro del
// navegador no manda este código, sino el navegador, que también repite los POST.
func NewClient(config *tls.Config) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: config}}
}
