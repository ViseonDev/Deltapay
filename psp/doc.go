// Package psp defines how gpf talks to payment service providers.
//
// The core never imports a provider SDK. Each provider lives in
// its own module under adapters/ and implements [Provider]; this package
// holds the shared types and the normalized errors every adapter maps to,
// so application code handles a decline the same way whoever processed it.
package psp
