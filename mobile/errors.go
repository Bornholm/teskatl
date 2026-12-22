package mobile

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bornholm/teskatl/internal/clientapi"
	"github.com/bornholm/teskatl/internal/relayurl"
	"github.com/bornholm/teskatl/internal/remote/client"
	"github.com/bornholm/teskatl/proto"
)

// Codes d'échec constatés par le téléphone lui-même. Les codes du contrat
// du démon (proto, Code*) passent tels quels, à côté de ceux-ci ; un code
// est une valeur stable, jamais une phrase à afficher.
const (
	// CodeMachineUnreachable : la machine ne répond pas, ou le téléphone
	// est hors ligne. Une nouvelle tentative peut réussir.
	CodeMachineUnreachable = "machine_unreachable"
	// CodeUnauthorized : la machine refuse ce téléphone (révoqué, ou
	// jamais appairé) ; un nouvel appairage est nécessaire. Même valeur
	// que le code du contrat.
	CodeUnauthorized = proto.CodeUnauthorized
	// CodeUnknownMachine : aucune machine appairée ne porte cet identifiant.
	CodeUnknownMachine = "unknown_machine"
	// CodeResultUnknown : la connexion est tombée après l'envoi d'une
	// commande et avant son accusé final. Rien n'est renvoyé seul.
	CodeResultUnknown = "result_unknown"
	// CodeNotSupported : fonction prévue par l'API mais pas encore prise
	// en charge par ce cœur (fichiers, révocation demandée par le
	// téléphone).
	CodeNotSupported = "not_supported"
	// CodeClosed : le cœur est fermé.
	CodeClosed = "closed"
	// CodeBadRequest : argument invalide (texte vide, mode inconnu…).
	// Même valeur que le code du contrat.
	CodeBadRequest = proto.CodeBadRequest
	// CodeUnknownCommand : aucune commande de ce téléphone ne porte cet
	// identifiant.
	CodeUnknownCommand = "unknown_command"
	// CodeCommandInFlight : la commande est en cours de transmission ; ni
	// suppression ni nouvel essai avant son issue.
	CodeCommandInFlight = "command_in_flight"
	// CodeStorage : l'historique local est illisible ou impossible à
	// écrire.
	CodeStorage = "storage"
	// CodeInternal : panne imprévue. Même valeur que le code du contrat.
	CodeInternal = proto.CodeInternal

	// Codes de l'appairage.

	// CodeBadCode : code ou contenu de QR code mal formé, refusé avant tout
	// échange.
	CodeBadCode = "bad_code"
	// CodeMachineNotFound : aucune machine ne s'annonce sous ce code (ni
	// sur le réseau local, ni aux rendez-vous), ou celle du QR code ne
	// répond pas. Aucun essai n'est compté. Un échange coupé après l'envoi
	// du code rend pairing_failed : la machine a pu compter l'essai.
	CodeMachineNotFound = "machine_not_found"
	// CodePairingBusy : la machine a déjà une procédure en cours avec un
	// autre appareil. Même valeur que le code du contrat.
	CodePairingBusy = proto.CodePairingBusy
	// CodePairingRefused : la machine a refusé l'appairage.
	CodePairingRefused = "pairing_refused"
	// CodePairingFailed : l'échange a échoué pour une autre raison
	// (connexion perdue en route, réponse invalide).
	CodePairingFailed = "pairing_failed"

	// Codes de la résolution d'une adresse de relais (ResolveRelay,
	// Relays).

	// CodeRelayBadAddress : adresse mal formée, ou http:// hors de la
	// boucle locale.
	CodeRelayBadAddress = relayurl.CodeBadAddress
	// CodeRelayNameNotFound : le nom du site n'existe pas.
	CodeRelayNameNotFound = relayurl.CodeNameNotFound
	// CodeRelayNoAnswer : pas de réseau, ou site injoignable ou en panne.
	CodeRelayNoAnswer = relayurl.CodeNoAnswer
	// CodeRelayCertificate : le certificat du site est refusé.
	CodeRelayCertificate = relayurl.CodeCertificate
	// CodeRelayNoDocument : le site répond, sans document de relais.
	CodeRelayNoDocument = relayurl.CodeNoDocument
	// CodeRelayInvalidDocument : le document du site est inutilisable.
	CodeRelayInvalidDocument = relayurl.CodeInvalidDocument

	// Codes des fichiers. Les refus de la machine (file_too_large,
	// quota_exceeded, checksum_mismatch, unknown_file…) passent tels quels.

	// CodeUnknownTransfer : aucun transfert de ce téléphone ne porte cet
	// identifiant.
	CodeUnknownTransfer = "unknown_transfer"
	// CodeSourceUnavailable : le fichier local à envoyer est illisible ou
	// a changé depuis sa prise en charge.
	CodeSourceUnavailable = "source_unavailable"
	// CodeDestinationRefused : la destination d'une récupération est
	// impossible (fichier existant, répertoire absent ou en lecture seule).
	CodeDestinationRefused = "destination_refused"
	// CodeTransferInUse : le transfert est joint à une instruction pas
	// encore partie ; il ne peut être ni retiré ni joint à une autre.
	CodeTransferInUse = "transfer_in_use"
	// CodeAttachmentFailed : une pièce jointe de l'instruction a échoué ou
	// a été annulée ; l'instruction ne part pas.
	CodeAttachmentFailed = "attachment_failed"
	// CodeAttachmentPending : une réorientation (steer) ne part qu'avec des
	// pièces jointes déjà vérifiées.
	CodeAttachmentPending = "attachment_pending"
)

// codedError porte un code stable. Son texte est « [code] message » : le
// code Kotlin lit le code entre crochets en tête du message de
// l'exception.
type codedError struct {
	code string
	err  error
}

func (e *codedError) Error() string { return "[" + e.code + "] " + e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }

func errorf(code, format string, args ...any) error {
	return &codedError{code: code, err: fmt.Errorf(format, args...)}
}

// coded rend err avec son code, déduit de sa cause.
func coded(err error) error {
	if err == nil {
		return nil
	}
	var ce *codedError
	if errors.As(err, &ce) {
		return err
	}
	return &codedError{code: codeOf(err), err: err}
}

// codeOf rend le code stable d'une erreur.
func codeOf(err error) string {
	var ce *codedError
	var re *clientapi.RemoteError
	switch {
	case errors.As(err, &ce):
		return ce.code
	case errors.As(err, &re):
		return re.Code
	case errors.Is(err, client.ErrUnauthorized):
		return CodeUnauthorized
	case errors.Is(err, client.ErrUnknownMachine):
		return CodeUnknownMachine
	case errors.Is(err, client.ErrUnreachable), errors.Is(err, context.DeadlineExceeded):
		return CodeMachineUnreachable
	}
	// Erreurs qui portent un code du contrat (fichiers, sessions).
	var withCode interface{ ErrorCode() string }
	if errors.As(err, &withCode) {
		return withCode.ErrorCode()
	}
	return CodeInternal
}

// failureOf rend le motif d'échec d'une erreur, pour un résultat JSON.
func failureOf(err error) *failure {
	f := &failure{Code: codeOf(err)}
	var ce *codedError
	var re *clientapi.RemoteError
	switch {
	case errors.As(err, &ce):
		f.Message = ce.err.Error()
	case errors.As(err, &re):
		f.Message = re.Message
	default:
		f.Message = err.Error()
	}
	return f
}

// CodeOf extrait le code d'un message d'erreur rendu par ce paquet
// (« [code] message »), ou rend une chaîne vide.
func CodeOf(message string) string {
	if !strings.HasPrefix(message, "[") {
		return ""
	}
	end := strings.IndexByte(message, ']')
	if end < 0 {
		return ""
	}
	return message[1:end]
}
