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
// # Reprise d'un adaptateur
//
// Un adaptateur peut numéroter ses "event" et "history" (champ seq, à partir
// de 1) dans un flux qu'il nomme dans "hello" (champ stream). Le démon
// journalise le numéro avec l'événement, ignore un numéro déjà vu et rend
// dans "welcome" (champ received) le dernier numéro journalisé du flux.
// L'adaptateur garde les derniers messages envoyés, renvoie ceux qui
// suivent received et signale par un "history_gap" ceux qu'il n'a plus.
// Un message écrit au moment où le démon s'arrête n'est donc jamais perdu
// sans signal (ERR-01).
//
// L'historique antérieur au raccordement voyage dans "history". Chaque
// événement y porte une clé stable (champ key) : le démon n'importe pas un
// événement dont le couple (type, clé) est déjà dans le journal (F12-06), et
// refuse un événement d'historique sans clé, qui serait dupliqué à chaque
// raccordement.
//
// # Client
//
// Un client envoie des requêtes portant un identifiant "id", que la réponse
// reprend : "get_status", "list_sessions", "subscribe", "unsubscribe". Il
// envoie aussi des "prompt" visant une session, que le démon accuse par
// "command_ack" : reçue, puis acceptée par l'agent ou rejetée.
// Un abonnement reçoit des "record" : un événement de session avec son numéro
// de séquence, croissant et sans réutilisation dans la session, y compris
// d'un redémarrage du démon à l'autre. Un abonnement part d'un curseur (le
// dernier numéro intégré) : le démon rejoue la suite puis enchaîne sur le
// direct, sans trou ni doublon. Si le curseur est plus ancien que le journal
// conservé, "subscribed" porte gap et les bornes du journal ; si la purge
// rattrape un rejeu en cours, l'abonnement se termine par une "error" de code
// cursor_expired et le client se réabonne.
package proto
