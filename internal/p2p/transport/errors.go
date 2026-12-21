// Copié de github.com/bornholm/tianguis/transport/errors.go (v0.6.2,
// 96cb22f). Adapté : erreurs simples, sans les codes de sdk/errs.

package transport

import "errors"

// Erreurs communes aux implémentations. Les dépassements d'échéance fixée
// par SetDeadline renvoient os.ErrDeadlineExceeded, comme le paquet net.
var (
	// ErrClosed : le transport ou le flux local est fermé.
	ErrClosed = errors.New("transport fermé")
	// ErrStreamReset : le flux a été abandonné par l'un des deux côtés ou
	// par le réseau.
	ErrStreamReset = errors.New("flux réinitialisé")
	// ErrProtocolNotSupported : le pair ne sert pas ce protocole.
	ErrProtocolNotSupported = errors.New("protocole non pris en charge par le pair")
	// ErrHandlerExists : un handler est déjà enregistré pour ce protocole.
	ErrHandlerExists = errors.New("handler déjà enregistré")
	// ErrInvalidArgument : identifiant de pair ou adresse illisible.
	ErrInvalidArgument = errors.New("argument invalide")
)
