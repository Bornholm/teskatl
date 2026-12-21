# Maquettes de l'application Android

Les maquettes sont dans un artefact Claude Design, privé :

- Lien : https://claude.ai/artifact/SmrMTcWQetCTDGD6tAswZh
- Slug : `d0b79b69-f3ce-4b58-b3f7-cb6ca90a4180`
- Titre : « Teskatl, maquettes Android »

Format : téléphone en portrait, 390 × 844, Material 3. Les maquettes sont statiques : aucun lien de prototype entre les écrans. Elles n'ont pas été contrôlées par un rendu visuel, seulement par relecture du code et calcul des hauteurs (voir « Limites »).

## Thème de référence

Le thème sombre est le thème de référence et le thème par défaut de l'application. Tous les écrans existent en sombre. Le thème clair est une déclinaison : ses jetons sont fournis, et les écrans déjà dessinés en clair avant ce choix ont été conservés sur une page à part. Dans les réglages, le choix du thème reste présent (Sombre, Clair, Système), avec Sombre sélectionné.

« Teskatl » signifie « miroir » en nahuatl. La piste se traduit ainsi : un fond noir verdâtre d'obsidienne polie, un accent jade, et une marque faite d'un disque sombre cerclé avec un reflet (écran sans machine et notifications). Aucun motif décoratif.

## Pages de l'artefact

| Page | Contenu |
|---|---|
| Thème sombre (référence) | 31 écrans |
| Thème clair (déclinaison) | 30 écrans, les mêmes sauf l'écran sans machine |
| Jetons de design | couleurs des deux thèmes, typographie, espacements, rayons, tailles |

## Écrans

| Rangée | Écrans | Spec |
|---|---|---|
| Machines et sessions | Machines (quatre machines : directe, par relais, reconnexion, injoignable avec dernière synchronisation), Sessions d'une machine (deux agents mélangés, section Terminées à part), Machines sans aucune machine | F-03, F-06, F-20 |
| Appairage | 1. Scan du QR code, 2. Saisie du code, 3. Progression, 4. Nom de la machine, 5. Échec et nouvelle tentative, 6. Code expiré | F-02 |
| Conversation | Tour en cours (génération progressive, outils repliés, choix Réorienter ou Envoyer ensuite, interruption), Appels d'outils (échoué déplié, refusé, bloc de code, retour au dernier événement), Différence et fichier envoyé par l'agent, Détail d'un appel d'outil | F-07, F-09, F-10, F-15 |
| Saisie | Pièces jointes avec état de transfert, Session sans réorientation, États d'un message sortant, Choix de la destination lors d'un partage | F-08, F-09, F-14 |
| Approbation | Bandeau épinglé, Détail de la demande, Notification Android (contenu complet, réduit, masqué, notification permanente), États résolus avec leur origine | F-11, F-16 |
| Fichiers, file d'envoi, réglages | Fichiers reçus d'une session, File d'envoi, Réglages (vue déroulée, 1 400 de haut), Réglages d'une machine avec confirmation d'oubli | F-13, F-15, F-17 |
| États dégradés | Hors ligne, Reconnexion en cours, Session indisponible, Session terminée, Historique incomplet, Accès refusé | 12.5 |

Les deux contraintes transverses :

- Indépendance vis-à-vis de l'agent. Aucun texte fixe ne nomme un agent. L'agent apparaît comme une puce de donnée dans la liste des sessions, l'en-tête de conversation, la file d'envoi et le choix de destination. La liste des sessions mélange Pi et OpenCode. L'écran « Session sans réorientation » montre une session qui ne déclare que la mise à la suite : le sélecteur de mode disparaît, il n'est pas grisé.
- Destination visible. La zone de saisie porte toujours une ligne « Vers machine > session ». La file d'envoi et les notifications nomment aussi la machine et la session.

## Jetons de design

### Couleurs

| Rôle | Sombre | Clair |
|---|---|---|
| Surface | `#0F1513` | `#F6FAF8` |
| Surface conteneur | `#1B2120` | `#EAEFEC` |
| Surface conteneur haute | `#2A302E` | `#DFE5E2` |
| Surface inverse | `#DEE4E1` | `#2B3230` |
| Sur surface | `#DEE4E1` | `#171D1B` |
| Sur surface, variante | `#BEC9C5` | `#3F4946` |
| Sur surface inverse | `#2B3230` | `#ECF2EF` |
| Contour | `#89938F` | `#6F7976` |
| Contour, variante | `#3F4946` | `#BEC9C5` |
| Primaire | `#6FD8C6` | `#00695C` |
| Sur primaire | `#003730` | `#FFFFFF` |
| Conteneur primaire | `#005046` | `#A8EFE0` |
| Sur conteneur primaire | `#A8EFE0` | `#00201B` |
| Attention | `#F5BE48` | `#7A5200` |
| Conteneur attention | `#5C4000` | `#FFDEA6` |
| Sur conteneur attention | `#FFDEA6` | `#261900` |
| Erreur | `#FFB4AB` | `#BA1A1A` |
| Sur erreur | `#690005` | `#FFFFFF` |
| Conteneur erreur | `#93000A` | `#FFDAD6` |
| Sur conteneur erreur | `#FFDAD6` | `#410002` |
| Ajout, fond | `#12381F` | `#D3F0DA` |
| Ajout, texte | `#B5E8BF` | `#0B3D1A` |
| Suppression, fond | `#5A1512` | `#FFDAD6` |
| Suppression, texte | `#FFDAD6` | `#410002` |

Les rôles suivent Material 3. Le rôle Attention est ajouté pour les approbations et les états à surveiller. Le contour n'est pas utilisé comme couleur de texte : tout texte secondaire prend « Sur surface, variante ». Les contrastes ont été choisis pour le niveau AA, sans mesure outillée.

### Typographie

| Style | Police | Taille / interligne |
|---|---|---|
| Titre d'écran | Roboto 400 | 22 / 28 |
| Titre de conversation | Roboto 500 | 18 / 24 |
| Titre de liste | Roboto 500 | 16 / 24 |
| Corps de message | Roboto 400 | 15 / 22 |
| Corps | Roboto 400 | 14 / 20 |
| Libellé de bouton | Roboto 500 | 14 / 20 |
| Libellé, métadonnée | Roboto 400 ou 500 | 12 / 16 |
| Code | JetBrains Mono 400 | 13 / 20 |
| Code, métadonnée | JetBrains Mono 400 | 12 / 16 |

Les tailles sont à exprimer en sp, pour suivre la taille de police du système, code compris.

### Espacements, rayons, tailles

- Espacements, en dp : 4 (icône et libellé), 8 (éléments liés), 12 (événements du fil), 16 (marge d'écran, intérieur des cartes), 24 (entre groupes), 32 (bloc isolé).
- Rayons, en dp : 4 (code en ligne), 8 (puce d'état), 12 (bloc de code, appel d'outil), 16 (carte, bandeau), 24 (champ, notification), 28 (dialogue), plein (bouton).
- Tailles, en dp : 48 (cible tactile minimale, boutons), 56 (ligne de liste, bouton flottant), 64 (barre d'application), 24 (puce d'état).

## Choix de conception

Là où la spec laissait une marge :

- État jamais porté par la couleur seule. Chaque état est une puce avec icône et libellé. Les lignes de différence portent un signe + ou − en plus du fond.
- Code et différences. Pas de retour à la ligne forcé. Une fine barre sous le bloc signale le défilement horizontal. La différence garde deux colonnes de numéros de ligne.
- Agent. Le nom de l'agent précède chaque message de l'agent et figure dans une puce de l'en-tête. Le nom de l'outil est affiché tel que l'agent le donne, en chasse fixe, suivi de son argument principal.
- Choix du mode pendant un tour. Le sélecteur « Réorienter / Envoyer ensuite » n'apparaît que lorsqu'un texte est saisi. Champ vide, seuls le champ et le bouton d'interruption restent. Le bouton d'envoi change d'icône et de libellé selon le mode, y compris « Mettre en file d'envoi » hors ligne.
- Message sortant. « Reçu par le démon » devient « Reçu par la machine » à l'écran. Un échec propose Modifier et Réessayer. Un résultat inconnu ne propose aucun renvoi.
- Approbation. Le bandeau montre l'outil, le répertoire, la commande et le délai restant. Un écran de détail liste tous les arguments. Pendant qu'une approbation est en attente, la saisie reste possible pour préparer un brouillon, mais le bouton d'envoi est absent : seule l'interruption est proposée.
- Notification à contenu réduit. Elle nomme la machine et la session, sans argument, et ne propose pas d'accepter ou de refuser à l'aveugle : une action ouvre la conversation.
- Décision tardive. Un message temporaire indique que la décision n'a pas été appliquée et rappelle la décision effective et son origine.
- Sessions. Deux sections seulement, Actives et Terminées. L'ordre dans Actives suit la spec. La session qui attend une approbation porte un contour en plus de sa puce.
- Session terminée. La zone de saisie est remplacée par une mention de lecture seule, plutôt qu'un champ désactivé.
- Session indisponible. L'ajout de pièce jointe est retiré, puisque la mise en file des pièces jointes n'est pas arbitrée (DO-03).
- File d'envoi. Accessible depuis les réglages, comme dans la spec, et aussi depuis le bandeau hors ligne d'une conversation.
- Oubli d'une machine. La confirmation propose, case cochée, de demander aussi la révocation.
- Réglages. L'écran est dessiné déroulé en entier, plus haut qu'un téléphone.
- Partage depuis une autre application. Un écran de choix de destination liste les machines et leurs sessions, ajouté pour F14-03.

## Limites

- Aucun rendu n'a été vérifié visuellement. Un retour à la ligne ou un débordement peut différer du calcul.
- Les champs de saisie sont dessinés comme des blocs de texte, pas comme de vrais champs.
- Le thème clair n'a pas reçu le même soin que le sombre.
- Non couverts : machine déjà appairée (CA-F02-04), choix de la source d'une pièce jointe, notifications de fin de tour, de fichier reçu et d'échec, réglage des notifications par session, avertissement avant un gros téléchargement sur relais, dialogue de purge, tablette et paysage.
