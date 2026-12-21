// Package proto décrit le contrat local de Teskatl : les messages échangés
// sur le socket Unix du démon, entre un adaptateur d'agent et le démon d'une
// part, entre un client local (le CLI) et le démon d'autre part.
//
// Le contrat n'emploie que le vocabulaire du modèle commun : session, tour,
// message, appel d'outil, état. Aucun nom propre à un agent n'y figure ; ce
// qui n'a pas d'équivalent voyage dans le champ Extra, sous une clé au nom
// de l'agent, et tout lecteur peut l'ignorer.
//
// # Format
//
// Une ligne par message, encodée en JSON (JSONL). Chaque objet porte un champ
// "type". Un champ inconnu est ignoré ; un type inconnu est décodé en
// Unknown, que le lecteur ignore et signale dans ses journaux.
//
// # Ouverture
//
// Le premier message d'une connexion fixe son rôle :
//
//   - "hello" : un adaptateur annonce une session (versions du contrat qu'il
//     parle, agent, capacités, répertoire de travail, identifiant de session
//     propre à l'agent, modèle). Le démon répond "welcome", avec la version
//     retenue et l'identifiant Teskatl de la session, ou "refused" avec un
//     code stable et un motif.
//   - "client_hello" : un client local se présente. Le démon répond "welcome"
//     ou "refused".
//
// # Adaptateur
//
// L'adaptateur envoie ensuite des "event" (un événement du modèle commun),
// des "history" (événements antérieurs au raccordement), des "command_ack"
// (acceptation ou rejet d'une commande) et termine par "bye" avec un motif.
// Le démon lui envoie des "prompt", chacun avec un identifiant d'idempotence.
//
// # Client
//
// Un client envoie des requêtes portant un identifiant "id", que la réponse
// reprend : "get_status", "list_sessions", "subscribe", "unsubscribe". Il
// envoie aussi des "prompt" visant une session, que le démon accuse par
// "command_ack" : reçue, puis acceptée par l'agent ou rejetée.
// Un abonnement reçoit des "record" : un événement de session avec son numéro
// de séquence, croissant et sans réutilisation dans la session.
package proto
