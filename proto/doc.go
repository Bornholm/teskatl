// Package proto décrit le contrat local de Teskatl : les messages échangés
// sur le socket Unix du démon, entre un adaptateur d'agent et le démon d'une
// part, entre un client local (le CLI) et le démon d'autre part.
//
// Le contrat n'emploie que le vocabulaire du modèle commun : session, tour,
// message, appel d'outil, demande d'approbation, état. Aucun nom propre à un agent n'y figure ; ce
// qui n'a pas d'équivalent voyage dans le champ Extra, sous une clé au nom
// de l'agent, et tout lecteur peut l'ignorer.
//
// # Format
//
// Une ligne par message, encodée en JSON (JSONL). Chaque objet porte un champ
// "type". Un champ inconnu est ignoré ; un type inconnu est décodé en
// Unknown, que le lecteur ignore et signale dans ses journaux.
//
// # Identifiants
//
// Un identifiant de tour, de message, d'appel d'outil, de demande
// d'approbation ou de questionnaire est unique dans la session, et non dans
// une connexion : une autre instance de l'adaptateur peut reprendre la même
// session, et un client prendrait un identifiant réutilisé pour l'entrée
// d'origine, dont il remplacerait le texte. Un adaptateur qui numérote ses
// entrées y met donc un préfixe propre à son instance.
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
// Le démon lui envoie des "prompt", des "approval_reply" et des "cancel",
// chacun avec un identifiant d'idempotence.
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
// raccordement. Ce refus n'annule pas le reste du message : les événements
// à clé qui l'accompagnent sont journalisés, et l'erreur bad_request ne
// porte que sur ceux qui ont été écartés.
//
// # Approbations
//
// Un adaptateur dont la session déclare la capacité "approvals" envoie un
// "approval_request" (numéroté dans son flux) quand un appel d'outil attend
// une décision du mécanisme d'approbation de l'agent (champ source).
// Teskatl relaie ces demandes et n'en crée pas : un agent sans mécanisme
// d'approbation ne déclare pas la capacité. Le démon la journalise
// (événement approval_requested, de clé l'identifiant de la demande), la
// range parmi les demandes en attente de la session (SessionInfo.Approvals)
// et met la session dans l'état "awaiting_approval".
//
// Un client répond par un "approval_reply" (accept ou deny). Le démon
// transmet à l'adaptateur la première décision reçue pour une demande ; les
// suivantes attendent l'issue. L'adaptateur arbitre seul entre cette
// décision, son interface locale, l'échéance et l'interruption du tour : il
// applique une seule décision et la rend par un "approval_result", avec son
// origine. C'est alors seulement que la décision est effective : le démon
// journalise approval_resolved, accepte la commande du client dont la
// décision a été appliquée et rejette les autres (code approval_resolved,
// avec l'issue effective). Une décision qui arrive après l'issue est
// rejetée de même (ERR-04, ERR-05). Une décision que l'adaptateur
// n'applique pas reçoit un "command_ack" rejeté. Rien n'est jamais accepté
// sans décision explicite : ni une coupure, ni une échéance, ni un
// redémarrage ne produisent d'acceptation (PF-08).
//
// Les demandes en attente survivent à une coupure ou à un redémarrage du
// démon tant que l'adaptateur revient sur le même flux : il les maintient,
// et son flux renvoie ce que le démon n'a pas journalisé. Un adaptateur qui
// revient sur un autre flux (nouvelle instance) ne les maintient plus : le
// démon les clôt comme annulées, de même à la fin de la session.
//
// # État tenu par le journal
//
// Le dialogue local, les questionnaires ouverts et la liste de tâches d'une
// session (SessionInfo) sont toujours ceux que donne la lecture de son
// journal. "hello" les redit : le démon journalise l'écart (origine
// "daemon"), sauf sur le même flux, où il attend le renvoi de l'adaptateur.
// La fin de la session ferme ce qui est ouvert avant session_ended. Le démon
// nettoie et borne ces données, qui viennent souvent d'extensions tierces.
//
// # Dialogue local
//
// L'agent, ou une de ses extensions, peut attendre une réponse dans un
// dialogue de l'interface locale que Teskatl ne sait pas trancher.
// L'adaptateur le signale par local_prompt_opened et local_prompt_closed,
// et le démon le garde dans SessionInfo.LocalPrompt. L'état de la session
// reste celui du tour : un lecteur plus ancien ignore ces champs. Aucun
// message n'y répond à distance.
//
// # Questions
//
// Une session qui déclare la capacité "questions" peut poser des questions :
// question_asked ouvre un questionnaire (une ou plusieurs questions, choix
// simple ou multiple, réponse libre), que le démon garde dans
// SessionInfo.Questions jusqu'à question_closed. Un questionnaire ouvert est
// immuable : le reposer sous le même identifiant est ignoré, il faut le clore
// et en ouvrir un autre. Un client répond par
// "question_reply" ; le démon vérifie que la réponse convient
// (bad_request) et que le questionnaire est ouvert (question_closed,
// unknown_question), puis la transmet. L'adaptateur arbitre seul avec
// l'interface locale : il publie question_closed, avec la réponse et son
// origine, puis accuse la commande. Comme une décision, une réponse n'est
// jamais rejouée après une coupure.
//
// Un questionnaire en attente survit à une coupure ou à un redémarrage du
// démon : "hello" redit ceux qui sont ouverts. Ceux qu'une autre instance de
// l'adaptateur ne redit pas sont clos par le démon ("closed"), de même à la
// fin de la session. Le dialogue local qui montre un questionnaire n'est pas
// signalé en plus par local_prompt_opened.
//
// # Modèle
//
// Une session qui déclare la capacité "models" donne ses modèles à la demande
// ("list_models", réponse "models", ou "error"), jamais dans "hello" ni dans
// le journal : la liste peut être longue. Un client change le modèle par
// "set_model", et le niveau de raisonnement par "set_reasoning" si la session
// déclare "reasoning" et porte SessionInfo.Reasoning. Ces commandes ne sont
// jamais rejouées après une coupure. Elles ne valent que pour la session, sauf
// si elle déclare "model_default" : l'agent en fait alors aussi son réglage par
// défaut, et un client doit le dire.
//
// Un choix peut être un alias ("grand", "rapide"), dont l'agent décide le
// modèle : la session porte alors le modèle désigné, et la liste qui suit le
// donne comme courant.
//
// Tout changement, venu d'un client ou de l'interface locale, est publié par
// session_updated avec son origine. Une capacité qui dépend du modèle, comme
// "images", y change aussi : l'événement porte alors toutes les capacités.
//
// # Titre
//
// Une session peut porter un titre, donné par la personne ou par l'agent :
// "hello" l'annonce, et session_updated dit ses changements. Un client le
// change par "set_title" si la session déclare la capacité "title". Le titre
// est gardé par l'agent, pas par le démon. Il se change, mais ne s'efface pas :
// une session à qui l'agent retire son titre garde le dernier connu.
//
// # Version de l'adaptateur
//
// Un agent garde l'adaptateur chargé au lancement de la session, même après
// une mise à jour. "hello" en donne la version (adapter_version), et le démon
// marque la session SessionInfo.Outdated si elle est plus ancienne que la
// sienne. Un adaptateur qui ne la donne pas date d'avant ce champ, donc l'est
// aussi. Une version de développement ("0.0.0-dev") n'est jamais comparée : un
// adaptateur qui ne suit pas les versions de Teskatl donne celle-là.
//
// # Tâches
//
// Un agent qui tient une liste de tâches la publie en entier par
// tasks_updated à chaque changement, et la redit dans "hello". Le démon garde
// la dernière dans SessionInfo.Tasks.
//
// # Interruption
//
// Un client envoie un "cancel" qui nomme le tour à interrompre. Le démon le
// rejette (code turn_ended) si ce tour n'est plus celui en cours, sinon le
// transmet à l'adaptateur, qui vérifie à son tour, interrompt et accuse. Le
// tour se termine ensuite avec le motif "cancelled" ; la session reste
// ouverte. Une commande d'approbation ou d'interruption qui vise une
// session sans la capacité correspondante ("approvals", "cancel") est
// rejetée (capability_missing).
//
// # Fichiers
//
// Un fichier circule par morceaux, avec sa taille et son empreinte SHA-256
// (FileInfo). Ses états sont "announced", "in_progress", "verified",
// "refused", "failed" et "expired" ; seul un fichier "verified" est remis ou
// proposé (RG-017). Les capacités "file_upload" (la session reçoit des
// fichiers), "file_offer" (l'agent en envoie) et "images" (une image peut
// voyager dans l'instruction) sont déclarées par session.
//
// Du client vers l'agent. Le client annonce le fichier (file_announce : nom,
// taille, type, empreinte), puis l'écrit par file_write, chaque morceau à la
// suite des octets reçus. Le démon assainit le nom (nom de base seul, sans
// "..", séparateur ni caractère nul), refuse un fichier trop grand, hors
// quota ou sans place (file_too_large, quota_exceeded, no_space), et une
// session sans "file_upload" (capability_missing). Le dernier morceau fait
// vérifier taille et empreinte : un écart supprime le contenu (failed,
// checksum_mismatch). Un envoi coupé reprend par un file_announce qui nomme
// le fichier : la réponse donne Received, l'octet où reprendre. Le client
// joint ensuite le fichier à une instruction par un bloc de contenu "file"
// qui ne porte que son identifiant ; une instruction peut ne contenir que
// des fichiers. Le démon complète le bloc pour l'adaptateur (nom, taille,
// type, empreinte, chemin local du fichier vérifié). L'adaptateur dépose le
// fichier à portée de l'agent, vérifie la copie, puis transmet l'instruction
// avec la référence du fichier, ou l'image elle-même si l'agent la lit
// (F14-10). Il émet un événement file_received par fichier déposé, avec son
// chemin relatif au répertoire de travail.
//
// De l'agent vers les clients. L'adaptateur fournit à l'agent un moyen
// d'envoyer un fichier, contrôle le fichier (chemin réel, fichier ordinaire,
// taille bornée, et le périmètre s'il en fixe un) et envoie un
// "file_offer" avec le chemin, la taille et l'empreinte. Le démon copie le
// fichier dans son stockage, vérifie taille et empreinte, journalise
// file_offered (clé : identifiant du fichier) et répond par
// "file_offer_result", accepté ou refusé avec son motif (F15-15). Un client
// local peut aussi offrir un fichier de la machine aux clients : il
// l'annonce avec le sens "to_client" et l'écrit comme ci-dessus. Les
// clients lisent un fichier vérifié par file_read, morceau par morceau, et
// vérifient l'empreinte ; list_files donne les fichiers d'une session.
// file_write et file_read nomment la session du fichier comme
// file_announce et list_files : un fichier d'une autre session est inconnu
// (unknown_file), et une écriture vérifie de nouveau que la session reçoit
// des fichiers. Connaître l'identifiant d'un fichier (publié par
// list_files et file_offered) ne suffit donc pas à le lire ni à l'écrire
// depuis une autre session.
//
// Les fichiers vivent dans le répertoire d'état du démon, sous un nom tiré
// au hasard, jusqu'à leur expiration ou la fin de la session.
//
// # Client
//
// Un client envoie des requêtes portant un identifiant "id", que la réponse
// reprend : "get_status", "list_sessions", "subscribe", "unsubscribe", et
// pour les fichiers "file_announce", "file_write", "file_read", "list_files". Il
// envoie aussi des commandes visant une session ("prompt", "approval_reply",
// "cancel", "question_reply", "set_model",
// "set_reasoning", "set_title"), que le démon accuse par "command_ack" : reçue, puis acceptée
// par l'agent ou rejetée.
// Un abonnement reçoit des "record" : un événement de session avec son numéro
// de séquence, croissant et sans réutilisation dans la session, y compris
// d'un redémarrage du démon à l'autre. Un abonnement part d'un curseur (le
// dernier numéro intégré) : le démon rejoue la suite puis enchaîne sur le
// direct, sans perte ni doublon. Les numéros peuvent sauter : le démon retire
// du journal les événements que leur suite remplace (fragments d'un message
// dont la fin porte le contenu, mises à jour d'un appel d'outil suivies d'une
// plus récente). Un client qui en a reçu une partie arrive au même état, et
// seul gap signale un historique perdu. Si le curseur est plus ancien que le journal
// conservé, "subscribed" porte gap et les bornes du journal ; si la purge
// rattrape un rejeu en cours, l'abonnement se termine par une "error" de code
// cursor_expired et le client se réabonne.
//
// # Administration locale
//
// Sur le socket local seulement, un client ouvre une procédure
// d'appairage ("pair_start", réponse "pair_offer" avec le code, le contenu
// du QR code et l'échéance, puis des "pair_update" jusqu'à un état final),
// liste les appareils ("list_devices", réponse "devices"), en révoque ou en
// renomme un ("revoke_device", "rename_device", réponse "device"). Une
// seule procédure est ouverte à la fois (pairing_busy) ; fermer la
// connexion qui l'a ouverte l'annule. "status" porte "remote" : identité,
// adresses, état des relais et appareils connectés.
//
// # Accès distant
//
// Une machine s'appaire avec un appareil sur ProtocolPair (CPace sur le
// code court, qui lie les deux identités libp2p). Un appareil appairé ouvre
// des flux ProtocolSession : mêmes messages qu'un client du socket, en
// trames CBOR préfixées par leur longueur (FrameWriter, FrameReader),
// MaxFrame au plus. Le premier message est "client_hello". Un pair non
// appairé ou révoqué reçoit "refused" (code unauthorized) avant toute
// lecture ; la révocation coupe ses flux ouverts. Les messages
// d'administration n'y sont pas servis, sauf "revoke_self" : l'appareil
// retire son propre appairage (réponse "device", puis la machine coupe
// tous ses flux). Les instructions et décisions d'un
// appareil portent son nom dans "origin" ou "decider".
//
// Les fichiers d'un appareil passent par des flux ProtocolFile, à part :
// même accueil ("client_hello", refus d'un appareil non autorisé), puis
// seulement "file_announce", "file_write", "file_read" et "list_files",
// avec les mêmes réponses, le même stockage et les mêmes limites (taille,
// quota, empreinte, reprise) que sur le socket. Les morceaux y voyagent en
// chaînes d'octets CBOR, sans base64. Sur ProtocolSession, une requête de
// fichier est refusée (bad_request) : un gros transfert ne doit pas
// retarder les événements ni les accusés, et des flux libp2p distincts ont
// chacun leur contrôle de flux. Le flux de fichiers n'est pas ouvert sur un
// circuit de relais limité (il y serait coupé en route) ; un relais sans
// limite convient. La révocation d'un appareil coupe aussi ses flux de
// fichiers et efface ses envois inachevés.
package proto
