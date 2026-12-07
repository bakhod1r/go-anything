// Package worker is the client of the JSON-lines protocol that the generated
// Go worker and the language drivers both speak: one request line in, one
// response line out, over a long-lived child process.
//
// It imports the model packages and process. It must not import other
// feature packages.
package worker
