package relayurl

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
)

// Codes d'échec, stables : la façade mobile les transmet tels quels.
const (
	// CodeBadAddress : l'adresse saisie est mal formée ou refusée (http).
	CodeBadAddress = "relay_bad_address"
	// CodeNameNotFound : le nom du site n'existe pas.
	CodeNameNotFound = "relay_name_not_found"
	// CodeNoAnswer : pas de réseau, site injoignable, trop lent ou en panne.
	CodeNoAnswer = "relay_no_answer"
	// CodeCertificate : le certificat du site est refusé.
	CodeCertificate = "relay_certificate"
	// CodeNoDocument : le site répond, sans document de relais.
	CodeNoDocument = "relay_no_document"
	// CodeInvalidDocument : le document est illisible, trop gros ou ne
	// donne aucune adresse utilisable.
	CodeInvalidDocument = "relay_invalid_document"
)

// Error est un échec avec son code.
type Error struct {
	Code string
	Err  error
}

func (e *Error) Error() string     { return e.Err.Error() }
func (e *Error) Unwrap() error     { return e.Err }
func (e *Error) ErrorCode() string { return e.Code }

func errorf(code, format string, a ...any) error {
	return &Error{Code: code, Err: fmt.Errorf(format, a...)}
}

// CodeOf rend le code d'une erreur de ce paquet, ou "".
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Transient dit si l'échec peut venir du réseau du moment plutôt que de
// l'adresse ou du site.
func Transient(err error) bool {
	c := CodeOf(err)
	return c == CodeNoAnswer || c == CodeNameNotFound
}

// requestError classe l'échec d'une requête.
func requestError(host string, err error) error {
	var own *Error
	if errors.As(err, &own) {
		return own // refus d'une redirection
	}
	var (
		verify   *tls.CertificateVerificationError
		unknown  x509.UnknownAuthorityError
		name     x509.HostnameError
		invalid  x509.CertificateInvalidError
		roots    x509.SystemRootsError
		record   tls.RecordHeaderError
		alert    tls.AlertError
		dnsError *net.DNSError
	)
	switch {
	case errors.As(err, &verify), errors.As(err, &unknown), errors.As(err, &name), errors.As(err, &invalid), errors.As(err, &roots):
		return errorf(CodeCertificate, "certificat de %s refusé : %w", host, err)
	case errors.As(err, &record), errors.As(err, &alert), errors.Is(err, http.ErrSchemeMismatch):
		return errorf(CodeCertificate, "pas de connexion TLS valide avec %s : %w", host, err)
	case errors.As(err, &dnsError) && dnsError.IsNotFound:
		return errorf(CodeNameNotFound, "nom %s introuvable", dnsError.Name)
	case errors.Is(err, context.DeadlineExceeded):
		return errorf(CodeNoAnswer, "%s ne répond pas à temps", host)
	}
	return errorf(CodeNoAnswer, "%s injoignable : %w", host, err)
}
