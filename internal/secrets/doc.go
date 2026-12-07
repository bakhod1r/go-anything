// Package secrets finds credentials in recorded data and removes them from
// logs and error text. Findings name the case and the environment variable or
// pattern, and never contain the secret itself.
//
// It may import the model packages value and cases.
package secrets
