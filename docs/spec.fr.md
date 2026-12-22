# Teskatl — Spécifications fonctionnelles

Le présent document transforme le [plan d'implémentation](plan.fr.md) de **Teskatl** en spécifications fonctionnelles destinées à servir de référence pour le développement, la conception des interfaces, les tests et la validation du produit.

Il distingue les décisions déjà prises, les règles de gestion proposées et les arbitrages restant à effectuer. Les fonctionnalités sont identifiées par des références uniques afin de faciliter leur transformation en tickets de développement et leur traçabilité.

---

| Métadonnée | Valeur |
|---|---|
| **Projet** | Teskatl |
| **Version du document** | 1.0 |
| **Date** | 21 décembre 2026 |
| **Statut** | Spécifications proposées — à valider |
| **Plateforme cliente** | Android |
| **Plateforme hôte** | Machine de développement compatible avec les sockets Unix |
| **Premier agent pris en charge** | Pi, en mode interactif |
| **Autres agents** | Prévus après la phase 10. Les spécifications n'en dépendent pas, voir F-20 et l'annexe A |
| **Périmètre** | Phases 0 à 10 du plan d'implémentation |
| **Langue du document** | Français |

## Sommaire

- [1. Présentation générale](#1-présentation-générale)
- [2. Objectifs et proposition de valeur](#2-objectifs-et-proposition-de-valeur)
- [3. Périmètre fonctionnel](#3-périmètre-fonctionnel)
- [4. Acteurs et utilisateurs](#4-acteurs-et-utilisateurs)
- [5. Glossaire](#5-glossaire)
- [6. Principes fonctionnels structurants](#6-principes-fonctionnels-structurants)
- [7. Architecture fonctionnelle](#7-architecture-fonctionnelle)
- [8. Règles de gestion transverses](#8-règles-de-gestion-transverses)
- [9. Spécifications fonctionnelles détaillées](#9-spécifications-fonctionnelles-détaillées)
- [10. États et cycles de vie](#10-états-et-cycles-de-vie)
- [11. Parcours utilisateurs](#11-parcours-utilisateurs)
- [12. Spécifications UI/UX](#12-spécifications-uiux)
- [13. Modèle de données fonctionnel](#13-modèle-de-données-fonctionnel)
- [14. Contrats d'échange](#14-contrats-déchange)
- [15. Gestion des erreurs et des cas limites](#15-gestion-des-erreurs-et-des-cas-limites)
- [16. Exigences non fonctionnelles](#16-exigences-non-fonctionnelles)
- [17. Sécurité et confidentialité](#17-sécurité-et-confidentialité)
- [18. Dépendances et hypothèses](#18-dépendances-et-hypothèses)
- [19. Stratégie de recette](#19-stratégie-de-recette)
- [20. Découpage des livraisons](#20-découpage-des-livraisons)
- [21. Risques et mesures de mitigation](#21-risques-et-mesures-de-mitigation)
- [22. Décisions ouvertes](#22-décisions-ouvertes)
- [23. Hors périmètre et évolutions futures](#23-hors-périmètre-et-évolutions-futures)
- [24. Définition de terminé](#24-définition-de-terminé)
- [Annexe A. Correspondance avec Pi](#annexe-a-correspondance-avec-pi)

---

# 1. Présentation générale

## 1.1. Description du produit

**Teskatl** est une application permettant à un développeur de suivre et de piloter à distance, depuis un téléphone Android, une ou plusieurs sessions d'agents de développement exécutés sur une ou plusieurs machines de développement.

Le premier agent pris en charge est Pi, en mode interactif. Ce n'est pas le seul visé. Le démon, l'application et les contrats d'échange ne dépendent d'aucun agent en particulier. Chaque agent se raccorde par un adaptateur, et l'adaptateur de Pi est le premier. Dans ce document, « l'agent » désigne tout agent raccordé. Ce qui est propre à Pi figure dans l'annexe A.

Teskatl fournit une représentation mobile structurée des interactions avec l'agent, sans nécessiter la reproduction du terminal sur le téléphone.

L'utilisateur peut notamment :

- Consulter les conversations en cours.
- Lire les réponses de l'agent au fil de leur génération.
- Envoyer de nouvelles instructions.
- Réorienter un agent pendant son travail.
- Consulter les appels d'outils et leurs résultats.
- Approuver ou refuser des opérations.
- Interrompre une exécution.
- Envoyer et recevoir des fichiers.
- Recevoir des notifications.
- Retrouver ses conversations après une interruption réseau.
- Piloter plusieurs machines depuis un même téléphone.

L'utilisation de Teskatl ne doit pas empêcher le développeur de continuer à interagir avec l'agent depuis son terminal habituel.

## 1.2. Synthèse

| Propriété | Description |
|---|---|
| **Nom de la fonctionnalité principale** | Pilotage mobile d'agents de développement interactifs |
| **Valeur métier** | Permettre au développeur de poursuivre et superviser le travail de ses agents sans rester devant sa machine |
| **Priorité** | Critique |
| **Complexité estimée** | Élevée |
| **Justification** | Synchronisation distribuée, fonctionnement hors ligne, approbations concurrentes, transfert de fichiers, communication P2P et contraintes Android |
| **Utilisateur principal** | Développeur utilisant un agent de développement, Pi pour la première version |
| **Mode de communication** | Pair-à-pair, direct ou via relais |
| **Mode d'authentification** | Appairage explicite entre appareils |
| **Source de vérité des événements** | Démon Teskatl de la machine concernée |
| **Source de vérité de l'exécution** | Session de l'agent et adaptateur associé |

## 1.3. Vision produit

> Permettre à un développeur de quitter son poste de travail sans perdre la capacité de comprendre, orienter et contrôler le travail de ses agents de développement.

Teskatl doit être conçu comme une **interface distante native pour les agents**, et non comme un client de terminal distant.

---

# 2. Objectifs et proposition de valeur

## 2.1. Problématique

L'utilisation d'un agent de développement interactif implique plusieurs contraintes :

- Le développeur doit rester à proximité de sa machine.
- Une demande d'approbation peut bloquer une tâche pendant une durée indéterminée.
- Le suivi d'une génération depuis un téléphone est peu pratique avec un terminal classique.
- La saisie de longues instructions dans un terminal distant est inconfortable.
- Les interruptions réseau peuvent entraîner une perte de contexte.
- La supervision de plusieurs agents répartis sur plusieurs machines est difficile.
- Le transfert de captures d'écran, de documents et de fichiers nécessite des outils supplémentaires.

Teskatl vise à supprimer ces contraintes tout en préservant l'environnement de travail existant.

## 2.2. Objectifs fonctionnels

| ID | Objectif | Priorité |
|---|---|---|
| OBJ-01 | Permettre la consultation distante des sessions d'agent | Critique |
| OBJ-02 | Permettre l'envoi d'instructions depuis Android | Critique |
| OBJ-03 | Permettre une utilisation simultanée du terminal et du téléphone | Critique |
| OBJ-04 | Permettre le traitement distant des demandes d'approbation | Critique |
| OBJ-05 | Garantir la continuité de consultation après une interruption réseau, dans les limites de rétention | Critique |
| OBJ-06 | Permettre l'interruption distante d'une tâche | Haute |
| OBJ-07 | Permettre les échanges bidirectionnels de fichiers | Haute |
| OBJ-08 | Permettre l'utilisation de plusieurs machines et téléphones | Haute |
| OBJ-09 | Informer l'utilisateur des événements nécessitant son attention | Haute |
| OBJ-10 | Permettre la consultation et la saisie hors ligne | Haute |
| OBJ-11 | Préserver la confidentialité des données échangées | Critique |
| OBJ-12 | Fournir des outils de diagnostic en ligne de commande | Haute |

## 2.3. Indicateurs de succès

Les objectifs ci-dessous sont des **cibles de recette proposées**, et non des performances déjà constatées.

| Indicateur | Cible |
|---|---|
| Appairage d'une machine par QR code | Moins de 60 secondes dans des conditions réseau nominales |
| Affichage de l'historique local | Moins de 1 seconde pour les conversations courantes |
| Apparition d'un événement sur un téléphone connecté | Moins de 1 seconde au 95e percentile sur réseau local nominal |
| Perte d'événements après reconnexion | Aucune dans la fenêtre de rétention |
| Duplication de messages après reconnexion | Aucune |
| Double application d'une approbation | Aucune |
| Transfert d'un fichier corrompu présenté comme réussi | Aucun |
| Accès après révocation effective | Aucun |
| Notification d'approbation sur téléphone verrouillé | Moins de 30 secondes dans le scénario de recette de la phase 9 |
| Isolation des sessions | Aucune donnée envoyée à une mauvaise session |

---

# 3. Périmètre fonctionnel

## 3.1. Fonctionnalités incluses

| Domaine | Référence | Fonctionnalité | Priorité |
|---|---|---|---|
| Infrastructure | F-01 | Gestion du démon Teskatl | Critique |
| Appairage | F-02 | Association d'un téléphone et d'une machine | Critique |
| Machines | F-03 | Gestion des machines appairées | Critique |
| Appareils | F-04 | Gestion et révocation des appareils autorisés | Critique |
| Sessions | F-05 | Enregistrement et cycle de vie des sessions | Critique |
| Sessions | F-06 | Consultation et sélection des sessions | Critique |
| Conversation | F-07 | Consultation des conversations en temps réel | Critique |
| Conversation | F-08 | Saisie et envoi d'instructions | Critique |
| Exécution | F-09 | Pilotage d'un tour en cours | Critique |
| Outils | F-10 | Consultation des appels d'outils | Haute |
| Autorisations | F-11 | Gestion des demandes d'approbation | Critique |
| Synchronisation | F-12 | Journalisation, historique et reprise | Critique |
| Hors ligne | F-13 | Consultation locale et file d'envoi | Haute |
| Fichiers | F-14 | Envoi de fichiers vers l'agent | Haute |
| Fichiers | F-15 | Réception de fichiers depuis l'agent | Haute |
| Notifications | F-16 | Notifications et fonctionnement en arrière-plan | Haute |
| Configuration | F-17 | Gestion des réglages | Moyenne |
| CLI | F-18 | Client et commandes en ligne de commande | Haute |
| Connectivité | F-19 | Connexion réseau et reconnexion automatique | Critique |
| Agents | F-20 | Adaptateurs d'agents et capacités | Critique |

## 3.2. Composants concernés

Le produit comprend trois composants principaux et un ensemble d'outils complémentaires.

| Composant | Responsabilités fonctionnelles |
|---|---|
| Démon Teskatl | Identité, appareils autorisés, sessions, journalisation, communication distante et fichiers |
| Adaptateur d'agent | Observation de l'agent, injection des instructions, gestion des approbations et intégration des fichiers |
| Application Android | Consultation, interaction, stockage local, notifications et gestion des machines |
| Client CLI | Administration, diagnostic et validation des fonctionnalités |
| Relais | Acheminement des communications lorsque la connexion directe est impossible |
| Infrastructure de réveil | Signalement de la disponibilité d'événements lorsque l'application n'est plus connectée |

---

# 4. Acteurs et utilisateurs

## 4.1. Utilisateur principal : développeur nomade

**Profil**

Développeur utilisant régulièrement des agents de programmation pour réaliser des tâches de développement, de maintenance ou d'analyse.

**Besoins**

- Suivre une tâche pendant un déplacement.
- Être alerté lorsqu'une intervention est nécessaire.
- Fournir des instructions supplémentaires.
- Vérifier les actions entreprises par l'agent.
- Partager rapidement une capture d'écran ou un document.
- Interrompre une opération devenue inutile.

## 4.2. Utilisateur secondaire : développeur multi-machines

**Profil**

Développeur disposant de plusieurs environnements de travail, par exemple :

- Une station de travail.
- Un ordinateur portable.
- Une machine de développement distante.
- Un serveur personnel.

**Besoins**

- Identifier rapidement la machine concernée.
- Basculer entre plusieurs sessions indépendantes.
- Recevoir les événements de plusieurs agents.
- Éviter toute confusion lors de l'envoi d'une instruction.

## 4.3. Administrateur de la machine

Dans le périmètre initial, l'administrateur correspond généralement au propriétaire du compte utilisateur exécutant le démon.

Il peut :

- Démarrer et arrêter le démon.
- Autoriser un nouvel appareil.
- Consulter les appareils autorisés.
- Révoquer un appareil.
- Configurer le stockage et les limites.

## 4.4. Acteurs systèmes

| Acteur | Rôle |
|---|---|
| Agent | Exécute les instructions et les appels d'outils. Pi est le premier agent pris en charge |
| Adaptateur d'agent | Traduit les interactions entre un agent et Teskatl. Il en existe un par agent pris en charge |
| Démon Teskatl | Centralise les événements et les commandes d'une machine |
| Cœur mobile | Assure la communication distante et la persistance locale |
| Relais | Assure la connectivité indirecte |
| Service de push | Signale qu'une reconnexion est nécessaire |
| Système Android | Fournit les notifications, les sélecteurs de fichiers et les mécanismes d'arrière-plan |

---

# 5. Glossaire

| Terme | Définition |
|---|---|
| **Machine** | Environnement de développement exécutant un démon Teskatl |
| **Appareil** | Client autorisé à se connecter à une machine |
| **Pair** | Identité réseau d'un participant au système |
| **Appairage** | Procédure établissant une relation de confiance entre un appareil et une machine |
| **Session** | Instance logique d'une conversation avec un agent, suivie par Teskatl |
| **Tour** | Cycle de traitement d'une instruction par l'agent, jusqu'à stabilisation, interruption ou erreur |
| **Prompt** | Instruction envoyée à l'agent |
| **Delta** | Fragment incrémental d'un message en cours de génération |
| **Événement** | Modification observable de l'état ou du contenu d'une session |
| **Journal** | Suite ordonnée et persistante des événements d'une session |
| **Curseur** | Dernier numéro de séquence intégré de manière durable par un client |
| **Rejeu** | Réémission d'événements passés depuis un curseur |
| **Approbation** | Décision humaine autorisant ou refusant une opération demandée par un agent |
| **Agent** | Outil de développement assisté qui exécute les instructions et les appels d'outils. Pi est le premier agent pris en charge |
| **Adaptateur** | Composant qui raccorde un agent au démon et traduit ses interactions vers le modèle commun. L'extension Pi est le premier adaptateur |
| **Capacité** | Fonction qu'une session déclare prendre en charge, par exemple la réorientation ou les approbations |
| **Modèle commun** | Vocabulaire partagé par le démon et les clients : session, tour, message, appel d'outil, approbation, fichier, état |
| **Interface locale** | Interface dans laquelle l'agent s'utilise sur la machine, le plus souvent son terminal. Un agent peut ne pas en avoir |
| **Réorientation** | Instruction destinée à réorienter le traitement en cours |
| **Mise à la suite** | Instruction destinée à être traitée après le traitement en cours |
| **Inbox** | Répertoire local recevant les fichiers transmis à l'agent |
| **Relais** | Intermédiaire réseau utilisé lorsqu'une connexion directe ne peut pas être établie |
| **Fork** | Création d'une nouvelle branche de conversation à partir d'une session existante |
| **Façade mobile** | Interface entre le cœur Go et l'application Android |

---

# 6. Principes fonctionnels structurants

## PF-01 — Indépendance du terminal

La présence ou l'absence d'un client Teskatl ne doit pas empêcher l'utilisation normale de l'agent depuis son interface locale, lorsqu'il en a une.

Une panne du démon, du réseau ou du téléphone ne doit pas provoquer la fermeture de l'agent.

## PF-02 — Saisie locale

La saisie d'un message sur le téléphone doit être entièrement locale.

Aucun caractère ne doit être transmis à la machine avant une action explicite d'envoi.

Les corrections, sélections, collages et suppressions restent locaux jusqu'à l'envoi.

## PF-03 — Synchronisation par événements

L'état d'une conversation doit pouvoir être reconstruit à partir des événements persistés ou d'un état de référence accompagné des événements suivants.

Le téléphone ne doit pas dépendre d'un flux réseau continu pour conserver les informations déjà reçues.

## PF-04 — Identification explicite de la destination

Toute action distante doit être associée à une machine et à une session identifiées sans ambiguïté.

Un changement de session ne doit jamais réaffecter implicitement une commande déjà préparée pour une autre session.

## PF-05 — Continuité multi-interface

Le terminal et les différents appareils autorisés doivent pouvoir observer et piloter simultanément une même session.

Une action réalisée depuis une interface doit être reflétée sur les autres interfaces concernées.

## PF-06 — Pas de serveur central applicatif obligatoire

Le fonctionnement nominal de Teskatl repose sur une communication entre appareils.

Les relais éventuels ne doivent pas devenir la source de vérité des conversations ou des autorisations.

## PF-07 — Visibilité de l'état réel

L'application doit distinguer clairement :

- Une action préparée localement.
- Une action en attente de transmission.
- Une action transmise.
- Une action acceptée par la destination.
- Une action effectivement appliquée.
- Une action ayant échoué.
- Une action dont le résultat est inconnu.

## PF-08 — Sécurité par défaut

Une opération sensible ne doit pas être implicitement autorisée à la suite :

- D'une perte de connexion.
- D'une expiration.
- D'un redémarrage.
- D'une réponse invalide.
- D'une erreur de synchronisation.

## PF-09 — Indépendance vis-à-vis de l'agent

Le démon, les clients et les contrats d'échange ne connaissent que le modèle commun. Aucun nom d'événement, de commande ou de réglage propre à un agent n'apparaît hors de son adaptateur.

Une session déclare son agent et ses capacités. Un client masque ou désactive ce qu'une session ne sait pas faire, sans erreur.

L'ajout d'un agent se fait par un nouvel adaptateur. Il ne doit modifier ni le démon ni l'application, sauf pour introduire une capacité que le modèle commun ne décrit pas encore.

---

# 7. Architecture fonctionnelle

## 7.1. Vue générale

```mermaid
flowchart LR
    subgraph Android["Téléphone Android"]
        UI["Interface Kotlin / Compose"]
        CORE["Cœur mobile Go"]
        CACHE["Historique local et file d'envoi"]

        UI <--> CORE
        CORE <--> CACHE
    end

    subgraph Machine["Machine de développement"]
        DAEMON["Démon Teskatl"]
        STORE["Identité, appareils et journaux"]
        FILES["Stockage des fichiers"]
        EXT["Adaptateur d'agent"]
        PI["Agent, Pi en premier"]
        CLI["Client CLI"]

        DAEMON <--> STORE
        DAEMON <--> FILES
        DAEMON <--> EXT
        EXT <--> PI
        CLI <--> DAEMON
    end

    RELAY["Relais réseau"]
    PUSH["Service de réveil"]

    CORE <-->|Connexion directe| DAEMON
    CORE <-->|Connexion indirecte| RELAY
    RELAY <--> DAEMON

    DAEMON -.-> PUSH
    PUSH -.-> Android
```

## 7.2. Répartition des responsabilités

| Responsabilité | Démon | Adaptateur d'agent | Application Android |
|---|:---:|:---:|:---:|
| Gestion de l'identité de la machine | ✓ | | |
| Gestion de l'identité du téléphone | | | ✓ |
| Autorisation des appareils | ✓ | | |
| Enregistrement des sessions | ✓ | ✓ | |
| Observation des événements de l'agent | | ✓ | |
| Traduction vers le modèle commun | | ✓ | |
| Déclaration de l'agent et de ses capacités | | ✓ | |
| Persistance du journal distant | ✓ | | |
| Persistance du cache local | | | ✓ |
| Exécution des instructions | | ✓ | |
| Présentation des conversations | | | ✓ |
| Décision humaine d'approbation | | ✓ | ✓ |
| Coordination des décisions | ✓ | ✓ | |
| Réception des fichiers sur la machine | ✓ | | |
| Intégration des fichiers à la conversation | | ✓ | |
| Gestion des notifications | | | ✓ |
| Gestion de la file d'envoi hors ligne | | | ✓ |

## 7.3. Relations entre les entités

```mermaid
erDiagram
    MACHINE ||--o{ SESSION : heberge
    MACHINE ||--o{ APPAIRAGE : autorise
    APPAREIL ||--o{ APPAIRAGE : etablit
    SESSION ||--o{ EVENEMENT : contient
    SESSION ||--o{ TOUR : execute
    SESSION ||--o{ MESSAGE : contient
    TOUR ||--o{ APPEL_OUTIL : declenche
    APPEL_OUTIL ||--o| APPROBATION : necessite
    SESSION ||--o{ TRANSFERT : associe
    APPAREIL ||--o{ CURSEUR : conserve
    SESSION ||--o{ CURSEUR : reference
    APPAREIL ||--o{ COMMANDE_EN_ATTENTE : prepare
```

---

# 8. Règles de gestion transverses

Les règles signalées par **[Proposition]** complètent le plan d'implémentation initial et nécessitent une validation produit.

| ID | Règle de gestion |
|---|---|
| RG-001 | Un téléphone possède une identité réseau unique et persistante entre les redémarrages. |
| RG-002 | Une machine possède une identité réseau unique et persistante entre les redémarrages. |
| RG-003 | Un téléphone peut être appairé à plusieurs machines. |
| RG-004 | Une machine peut autoriser plusieurs appareils. |
| RG-005 | Un appareil non autorisé ne peut ni consulter une session ni transmettre de commande ou de fichier. |
| RG-006 | Seul le protocole d'appairage est accessible à un appareil non encore autorisé, pendant une procédure d'appairage active. |
| RG-007 | Une session appartient à une seule machine. |
| RG-008 | Le répertoire de travail ne constitue pas un identifiant de session. |
| RG-009 | Plusieurs sessions peuvent utiliser simultanément le même répertoire de travail. |
| RG-010 | Chaque événement possède un numéro de séquence unique et croissant dans sa session. |
| RG-011 | Une session terminée ne peut plus recevoir de nouvelle instruction. |
| RG-012 | Une interruption réseau ne clôture pas une session d'agent. |
| RG-013 | Une demande d'approbation ne peut produire qu'une seule décision effective. |
| RG-014 | Une décision d'approbation déjà appliquée ne peut pas être remplacée par une décision concurrente. |
| RG-015 | Une instruction ne doit jamais être envoyée progressivement caractère par caractère. |
| RG-016 | Un appareil révoqué ne peut plus utiliser ses connexions existantes ou en ouvrir de nouvelles pour accéder aux données. |
| RG-017 | Un fichier reçu ne doit être déclaré disponible qu'après vérification de son intégrité. |
| RG-018 | Un fichier envoyé par l'agent doit être lisible par l'utilisateur, et appartenir au périmètre de fichiers si la machine en fixe un. |
| RG-019 | La déconnexion d'un téléphone ne doit pas interrompre automatiquement l'agent. |
| RG-020 | **[Proposition]** Chaque commande distante possède un identifiant d'idempotence permettant d'éviter sa double application. |
| RG-021 | **[Proposition]** Les commandes en attente hors ligne restent attachées à leur session d'origine. |
| RG-022 | **[Proposition]** Les approbations et interruptions ne sont jamais rejouées automatiquement après une longue déconnexion. |
| RG-023 | **[Proposition]** Une approbation expirée est refusée par défaut. |
| RG-024 | **[Proposition]** Tous les appareils autorisés disposent initialement des mêmes droits sur les sessions de la machine. |
| RG-025 | **[Proposition]** Un événement d'historique rejoué ne déclenche pas de nouvelle notification s'il a déjà été traité. |
| RG-026 | **[Proposition]** Un fichier existant ne doit jamais être écrasé silencieusement lors d'une réception. |

---

# 9. Spécifications fonctionnelles détaillées

## F-01 — Gestion du démon Teskatl

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Moyenne |
| **Composants** | Démon, adaptateur d'agent, CLI |
| **Phases** | 1, 5 et 10 |

### User stories

**US-01.1**

> En tant que développeur, je veux que Teskatl démarre automatiquement lorsque je lance mon agent afin de ne pas avoir à gérer manuellement un service supplémentaire.

**US-01.2**

> En tant que développeur, je veux pouvoir démarrer, superviser et redémarrer le démon afin de diagnostiquer un éventuel dysfonctionnement.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F01-01 | Le démon doit pouvoir être démarré par la commande `teskatl daemon`. |
| F01-02 | L'adaptateur doit rechercher un démon disponible à l'ouverture d'une session d'agent. |
| F01-03 | Si aucun démon n'est disponible, l'adaptateur doit tenter de le démarrer. |
| F01-04 | Plusieurs adaptateurs démarrant simultanément ne doivent pas provoquer plusieurs instances concurrentes du démon pour le même environnement utilisateur. |
| F01-05 | Le démon doit accepter plusieurs connexions locales simultanées. |
| F01-06 | Le démon doit restaurer son identité et la liste de ses appareils autorisés au démarrage. |
| F01-07 | Le démon doit restaurer les journaux encore disponibles. |
| F01-08 | Le démon doit distinguer une session historique d'une session actuellement connectée à l'agent. |
| F01-09 | L'adaptateur doit tenter de se reconnecter après un redémarrage du démon. |
| F01-10 | Un échec de démarrage du démon ne doit pas empêcher l'utilisation locale de l'agent. |
| F01-11 | Le démon doit pouvoir être exécuté comme service utilisateur `systemd`. |

### Critères d'acceptation

#### CA-F01-01 — Démarrage automatique

```gherkin
Étant donné qu'aucun démon Teskatl n'est actif
Et que l'adaptateur Teskatl de l'agent est installé
Quand le développeur ouvre une session d'agent
Alors l'adaptateur tente de démarrer le démon
Et la session est enregistrée auprès du démon
Et elle apparaît dans la liste des sessions disponibles
```

#### CA-F01-02 — Redémarrage du démon

```gherkin
Étant donné une session d'agent en cours
Quand le démon Teskatl est redémarré
Alors la session d'agent continue son fonctionnement local
Et l'adaptateur tente de rétablir sa connexion
Et la session est de nouveau accessible après reconnexion
```

#### CA-F01-03 — Échec du démon

```gherkin
Étant donné que le démon ne peut pas être démarré
Quand le développeur lance l'agent
Alors l'agent reste utilisable
Et un diagnostic non bloquant indique l'indisponibilité de Teskatl
```

---

## F-02 — Appairage d'un téléphone avec une machine

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Élevée |
| **Composants** | Démon, CLI, cœur mobile, Android |
| **Phases** | 5, 7 et 8 |

### User stories

**US-02.1**

> En tant que développeur, je veux appairer mon téléphone avec ma machine en scannant un QR code afin de commencer à utiliser Teskatl rapidement.

**US-02.2**

> En tant que développeur, je veux pouvoir saisir manuellement un code d'appairage afin de connecter une machine lorsque je ne peux pas scanner son écran.

**US-02.3**

> En tant que développeur, je veux nommer chaque machine afin de les identifier facilement depuis mon téléphone.

### Préconditions

- Le démon est disponible sur la machine.
- Le téléphone dispose d'une identité Teskatl.
- Une connectivité directe ou indirecte est possible.
- L'utilisateur dispose d'un accès au terminal de la machine pour initier l'appairage.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F02-01 | La commande `teskatl pair` doit initier une procédure d'appairage. |
| F02-02 | La commande doit afficher un code court lisible et un QR code. |
| F02-03 | Le QR code doit contenir les informations nécessaires à l'identification et à la découverte de la machine. |
| F02-04 | L'application doit proposer le scan du QR code. |
| F02-05 | L'application doit proposer une saisie manuelle du code. |
| F02-06 | L'utilisateur doit pouvoir annuler l'appairage à tout moment avant sa confirmation effective. |
| F02-07 | L'application doit afficher la progression de l'appairage. |
| F02-08 | Le démon doit vérifier la validité de la procédure avant d'autoriser l'appareil. |
| F02-09 | Le démon doit enregistrer l'identité authentifiée de l'appareil après réussite. |
| F02-10 | Le téléphone doit enregistrer l'identité et les informations de connexion de la machine. |
| F02-11 | L'utilisateur doit pouvoir donner un nom local à la machine. |
| F02-12 | Une machine déjà appairée ne doit pas être ajoutée en doublon. |
| F02-13 | Un échec d'appairage ne doit pas créer d'autorisation exploitable. |
| F02-14 | Après un code incorrect, l'utilisateur doit pouvoir corriger sa saisie et réessayer avec le même code, tant que la procédure est ouverte. |
| F02-16 | L'application doit afficher le nombre de tentatives restantes. |
| F02-17 | Une fois les tentatives épuisées, la procédure est close et un nouveau code doit être généré depuis la machine. |
| F02-15 | Le refus d'accès à la caméra doit laisser disponible la saisie manuelle. |

### Règles de gestion proposées

- Le code d'appairage est temporaire.
- Le code est invalidé après une utilisation réussie.
- Une procédure expirée doit être relancée depuis la machine.
- Un code incorrect ne clôt pas la procédure. Le même code reste utilisable pour une nouvelle tentative.
- Le nombre de tentatives infructueuses par procédure est limité. La limite est basse, parce que chaque tentative est un essai sur le code.
- Les tentatives épuisées closent la procédure, comme une expiration.
- Une procédure interrompue ne doit pas laisser un appareil autorisé à l'insu de l'utilisateur.
- L'identité de la machine, et non son nom, détermine son unicité.

### Parcours nominal

1. L'utilisateur exécute `teskatl pair` sur sa machine.
2. Le terminal affiche le code et le QR code.
3. L'utilisateur ouvre l'écran Machines sur Android.
4. Il sélectionne **Ajouter une machine**.
5. Il scanne le QR code.
6. L'application recherche la machine et établit la communication.
7. Les deux parties finalisent l'appairage.
8. L'application affiche le nom proposé de la machine.
9. L'utilisateur confirme ou modifie ce nom.
10. La machine apparaît dans la liste.
11. L'utilisateur peut consulter ses sessions.

### Parcours alternatif — Code manuel

1. L'utilisateur sélectionne **Saisir un code**.
2. Il renseigne le code affiché dans le terminal.
3. L'application utilise les mécanismes de découverte disponibles.
4. Elle tente d'identifier et de joindre la machine correspondante.
5. Le parcours reprend à l'étape de finalisation de l'appairage.

> **Point à arbitrer :** la découverte d'une machine distante à partir du seul code court doit être spécifiée précisément, notamment lorsque les deux appareils ne sont pas sur le même réseau local. Voir DO-01.

### Critères d'acceptation

#### CA-F02-01 — Appairage par QR code

```gherkin
Étant donné une procédure d'appairage active sur une machine
Quand l'utilisateur scanne le QR code valide
Et que l'échange d'appairage aboutit
Alors la machine est enregistrée sur le téléphone
Et le téléphone est autorisé sur la machine
Et les sessions de la machine deviennent accessibles
```

#### CA-F02-02 — Code invalide

```gherkin
Étant donné une procédure d'appairage active
Quand l'utilisateur saisit un code incorrect
Alors la tentative échoue
Et aucun accès aux sessions n'est accordé
Et une nouvelle tentative avec le même code est proposée
Et le nombre de tentatives restantes est affiché
```

#### CA-F02-05 — Tentatives épuisées

```gherkin
Étant donné une procédure d'appairage active
Quand le nombre maximal de codes incorrects est atteint
Alors la procédure est close sur la machine
Et le code n'est plus utilisable
Et l'application invite à générer un nouveau code
```

#### CA-F02-03 — Code expiré

```gherkin
Étant donné un code d'appairage expiré
Quand l'utilisateur tente de l'utiliser
Alors l'application indique que le code n'est plus valide
Et invite l'utilisateur à générer un nouveau code
```

#### CA-F02-04 — Machine déjà connue

```gherkin
Étant donné une machine déjà appairée
Quand l'utilisateur tente de l'appairer à nouveau
Alors aucune seconde entrée identique n'est créée
Et l'utilisateur est informé que la machine est déjà enregistrée
```

---

## F-03 — Gestion des machines appairées

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Moyenne |
| **Composants** | Cœur mobile, Android |
| **Phases** | 7 et 8 |

### User stories

**US-03.1**

> En tant que développeur, je veux consulter toutes mes machines depuis un écran unique afin de savoir lesquelles sont disponibles.

**US-03.2**

> En tant que développeur, je veux renommer une machine afin de la distinguer facilement de mes autres environnements de développement.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F03-01 | L'application doit afficher toutes les machines enregistrées localement. |
| F03-02 | Chaque machine doit afficher son nom et son état de connexion. |
| F03-03 | Chaque machine connectée doit afficher le nombre de sessions actives. |
| F03-04 | Chaque machine doit signaler la présence de demandes d'approbation en attente connues. |
| F03-05 | L'utilisateur doit pouvoir sélectionner une machine pour accéder à ses sessions. |
| F03-06 | L'utilisateur doit pouvoir renommer une machine sans modifier son identité réseau. |
| F03-07 | L'utilisateur doit pouvoir demander une reconnexion manuelle. |
| F03-08 | Une machine injoignable doit rester visible dans la liste. |
| F03-09 | L'application doit distinguer une information actuelle d'une information issue du cache. |
| F03-10 | L'utilisateur doit pouvoir supprimer une machine de son téléphone. |
| F03-11 | L'indisponibilité d'une machine ne doit pas dégrader l'accès aux autres machines. |

### Informations présentées

| Champ | Obligatoire | Exemple |
|---|:---:|---|
| Nom local | Oui | Station de travail |
| État de connexion | Oui | Connectée |
| Nombre de sessions actives | Si connu | 3 sessions |
| Approbations en attente | Si présentes | 1 approbation |
| Dernière synchronisation | Si hors ligne | Il y a 8 minutes |
| Type de connexion | Facultatif | Directe / Relais |

### Critères d'acceptation

```gherkin
Étant donné que le téléphone est appairé avec deux machines
Et que la première est connectée
Et que la seconde est injoignable
Quand l'utilisateur ouvre l'écran Machines
Alors les deux machines sont affichées
Et leur état respectif est identifiable
Et les sessions de la première restent accessibles
```

```gherkin
Étant donné une machine appairée
Quand l'utilisateur modifie son nom
Alors le nouveau nom est affiché dans l'application
Et son identité réseau reste inchangée
Et aucune nouvelle procédure d'appairage n'est nécessaire
```

---

## F-04 — Gestion et révocation des appareils autorisés

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Moyenne |
| **Composants** | Démon, CLI, cœur mobile, Android |
| **Phases** | 5, 7 et 8 |

### User stories

**US-04.1**

> En tant que propriétaire d'une machine, je veux consulter les appareils autorisés afin d'identifier ceux qui peuvent accéder à mes agents.

**US-04.2**

> En tant que propriétaire d'une machine, je veux révoquer un téléphone perdu ou inutilisé afin de lui retirer immédiatement l'accès à mes sessions.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F04-01 | La commande `teskatl devices list` doit afficher les appareils autorisés. |
| F04-02 | Chaque appareil doit être identifiable de manière unique. |
| F04-03 | La commande `teskatl devices revoke` doit permettre de retirer une autorisation. |
| F04-04 | La révocation doit être persistée. |
| F04-05 | La révocation doit provoquer la fermeture des connexions actives de l'appareil concerné. |
| F04-06 | Les transferts en cours avec l'appareil révoqué doivent être interrompus. |
| F04-07 | Toute nouvelle demande d'accès de l'appareil révoqué doit être refusée. |
| F04-08 | L'application doit distinguer un refus d'autorisation d'une simple erreur réseau lorsque cela est possible. |
| F04-09 | Un appareil révoqué doit effectuer un nouvel appairage pour retrouver l'accès. |
| F04-10 | La révocation d'un appareil ne doit pas affecter les autres appareils autorisés. |

### Distinction entre oubli et révocation

Deux actions doivent être clairement différenciées.

| Action | Effet local | Effet sur la machine |
|---|---|---|
| **Oublier cette machine** | Suppression de l'association locale et des données associées selon la politique de conservation | Aucun changement garanti |
| **Révoquer cet appareil** | Arrêt de l'accès depuis le téléphone | Suppression de l'autorisation sur la machine |

La suppression locale d'une machine ne doit pas être présentée comme une révocation distante si cette dernière n'a pas été confirmée par le démon.

Une révocation ne permet pas d'effacer rétroactivement les informations déjà copiées sur un appareil distant.

### Critères d'acceptation

```gherkin
Étant donné un téléphone autorisé consultant une session en temps réel
Quand le propriétaire révoque cet appareil depuis la machine
Alors la connexion du téléphone est interrompue
Et aucun nouvel événement ne lui est transmis
Et toute nouvelle commande est refusée
Et les autres appareils autorisés restent connectés
```

---

## F-05 — Enregistrement et cycle de vie des sessions

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Élevée |
| **Composants** | Démon, adaptateur d'agent |
| **Phases** | 1 et 2 |

### User stories

**US-05.1**

> En tant que développeur, je veux que chaque session d'agent apparaisse automatiquement dans Teskatl afin de ne pas avoir à l'enregistrer manuellement.

**US-05.2**

> En tant que développeur, je veux retrouver le contexte d'une session reprise ou dérivée afin de conserver la continuité de mon travail.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F05-01 | L'adaptateur doit signaler au démon l'ouverture d'une session. |
| F05-02 | Le démon doit attribuer ou retrouver un identifiant stable de session selon les règles du cycle de vie. |
| F05-03 | La session doit être associée à son répertoire de travail. |
| F05-04 | La session doit exposer le modèle utilisé lorsque cette information est disponible. |
| F05-05 | La session doit exposer son état courant. |
| F05-06 | L'adaptateur doit signaler la fermeture ou le changement de session. |
| F05-07 | Le démon doit conserver le motif de fermeture. |
| F05-08 | Une nouvelle session créée depuis l'agent doit apparaître sans redémarrage de l'application Android. |
| F05-09 | Les changements de session doivent préserver les liens de succession ou de dérivation disponibles. |
| F05-10 | Une reconnexion de l'adaptateur ne doit pas créer artificiellement une nouvelle session. |
| F05-11 | La disparition inattendue d'un adaptateur doit rendre temporairement indisponible le pilotage de la session. |
| F05-12 | Les appareils abonnés doivent être informés des changements d'état de la session. |

### Gestion des événements de cycle de vie

| Événement du modèle commun | Comportement attendu |
|---|---|
| Ouverture | Enregistrement ou rattachement à une session |
| Fermeture | Fermeture de la session active |
| Nouvelle conversation | Fermeture de l'ancienne session et ouverture d'une nouvelle session |
| Reprise | Fermeture de la session courante et ouverture d'une session correspondant à la reprise |
| Dérivation | Création d'une session dérivée avec référence à la session source |
| Rechargement | Conservation de la continuité logique de la session si son identité n'a pas changé |
| Perte de connexion au démon | Maintien de l'agent et tentative de réinscription |

Chaque adaptateur traduit les événements de son agent vers ces six cas. Un agent qui n'en connaît qu'une partie n'émet que ceux-là. La correspondance pour Pi figure dans l'annexe A.

### Critères d'acceptation

```gherkin
Étant donné deux instances d'agent exécutées dans le même répertoire
Quand elles se connectent au démon
Alors deux sessions distinctes sont enregistrées
Et chacune dispose de son propre journal
Et une instruction envoyée à l'une n'est pas transmise à l'autre
```

```gherkin
Étant donné une session d'agent suivie depuis le téléphone
Quand le développeur crée une nouvelle session depuis le terminal
Alors l'ancienne session est signalée comme terminée
Et la nouvelle session devient visible
Et aucune commande en attente de l'ancienne session n'est réaffectée
```

```gherkin
Étant donné une session d'agent active
Quand l'adaptateur est rechargé sans changement de conversation
Alors la session existante est retrouvée
Et son historique n'est pas dupliqué
```

---

## F-06 — Consultation et sélection des sessions

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Moyenne |
| **Composants** | Démon, cœur mobile, Android |
| **Phases** | 1, 5, 7 et 8 |

### User story

**US-06.1**

> En tant que développeur, je veux voir les sessions de chaque machine et leur état afin de déterminer rapidement lesquelles nécessitent mon attention.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F06-01 | L'application doit afficher les sessions d'une machine sélectionnée. |
| F06-02 | La liste doit être mise à jour lors de l'ouverture ou de la fermeture d'une session. |
| F06-03 | Chaque session doit être identifiable par son répertoire de travail et un identifiant distinctif. |
| F06-04 | Chaque session doit afficher son état courant. |
| F06-05 | Une demande d'approbation en attente doit être immédiatement identifiable. |
| F06-06 | L'utilisateur doit pouvoir ouvrir une conversation depuis la liste. |
| F06-07 | Les sessions connues doivent rester consultables hors ligne lorsque leur historique est disponible. |
| F06-08 | Une session terminée doit être distinguée d'une session active. |
| F06-09 | Une session temporairement indisponible ne doit pas être présentée comme terminée sans confirmation. |
| F06-10 | L'utilisateur doit pouvoir revenir à la liste sans interrompre la session consultée. |

### Ordre d'affichage proposé

1. Sessions nécessitant une approbation.
2. Sessions en cours de traitement.
3. Sessions en attente d'instruction.
4. Sessions temporairement indisponibles.
5. Sessions terminées, dans une section distincte.

À priorité équivalente, l'ordre est déterminé par la dernière activité connue.

### Critères d'acceptation

```gherkin
Étant donné une machine exécutant trois sessions d'agent
Dont une en attente d'approbation
Et une en cours de génération
Et une en attente d'instruction
Quand l'utilisateur consulte les sessions
Alors les trois sessions sont affichées
Et leur état respectif est identifiable
Et la session nécessitant une approbation est mise en évidence
```

---

## F-07 — Consultation des conversations en temps réel

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Élevée |
| **Composants** | Adaptateur d'agent, démon, cœur mobile, Android |
| **Phases** | 1, 2, 5, 7 et 8 |

### User stories

**US-07.1**

> En tant que développeur, je veux lire les réponses de l'agent pendant leur génération afin de suivre son travail sans attendre la fin du tour.

**US-07.2**

> En tant que développeur, je veux consulter les messages envoyés depuis le terminal et les autres appareils afin de disposer du contexte complet de la conversation.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F07-01 | La conversation doit afficher les messages dans leur ordre logique. |
| F07-02 | Les messages utilisateur et les messages de l'agent doivent être visuellement distincts. |
| F07-03 | Les messages saisis depuis le terminal doivent apparaître sur le téléphone. |
| F07-04 | Les messages saisis depuis un autre appareil autorisé doivent apparaître sur le téléphone. |
| F07-05 | L'application doit afficher progressivement les fragments d'une réponse. |
| F07-06 | Les fragments appartenant au même message doivent être regroupés dans un seul élément visuel. |
| F07-07 | La fin d'un message doit mettre fin à son indicateur de génération. |
| F07-08 | L'application doit prendre en charge le rendu Markdown. |
| F07-09 | Les blocs de code doivent être présentés avec une police à chasse fixe. |
| F07-10 | L'utilisateur doit pouvoir copier un message ou un bloc de code. |
| F07-11 | Les différences de code doivent distinguer les ajouts, suppressions et lignes de contexte quand ces informations sont disponibles. |
| F07-12 | L'application doit conserver la position de lecture lorsque l'utilisateur consulte un ancien message. |
| F07-13 | Un bouton doit permettre de revenir au dernier événement. |
| F07-14 | Une interruption de génération doit être visible. |
| F07-15 | Les événements reçus plusieurs fois ne doivent pas produire de doublon visuel. |
| F07-16 | Un contenu Markdown incomplet ne doit pas provoquer d'erreur d'affichage pendant la génération. |

### Comportement du défilement

- Lorsque l'utilisateur est en bas de la conversation, les nouveaux événements peuvent provoquer un défilement automatique.
- Lorsqu'il consulte un message antérieur, sa position doit être conservée.
- Un indicateur doit signaler la présence de nouveaux événements hors écran.
- Le retour en bas doit être possible en une action.

### Critères d'acceptation

```gherkin
Étant donné une conversation ouverte sur Android
Quand l'agent commence à générer une réponse
Alors le début de la réponse apparaît avant la fin de la génération
Et les fragments suivants complètent le même message
Et un seul message final est affiché
```

```gherkin
Étant donné que l'utilisateur consulte un ancien message
Quand de nouveaux fragments sont reçus
Alors la position de lecture est conservée
Et un indicateur permet de rejoindre les nouveaux événements
```

```gherkin
Étant donné un message contenant un bloc de code
Quand l'utilisateur sélectionne l'action Copier
Alors le contenu du bloc est copié sans les éléments de présentation
```

---

## F-08 — Saisie et envoi d'instructions

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Moyenne |
| **Composants** | Android, cœur mobile, démon, adaptateur d'agent |
| **Phases** | 1, 5, 7 et 8 |

### User stories

**US-08.1**

> En tant que développeur, je veux rédiger une instruction localement sur mon téléphone afin d'utiliser les fonctionnalités habituelles de mon clavier Android.

**US-08.2**

> En tant que développeur, je veux envoyer mon instruction en un seul bloc afin d'éviter la transmission de texte incomplet à l'agent.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F08-01 | L'utilisateur doit disposer d'un champ de saisie multiligne. |
| F08-02 | La saisie doit être intégralement locale. |
| F08-03 | L'utilisateur doit pouvoir modifier librement le texte avant envoi. |
| F08-04 | L'application doit accepter les opérations de copier-coller. |
| F08-05 | L'application doit permettre la saisie de texte Unicode. |
| F08-06 | Le message doit être envoyé par une action explicite. |
| F08-07 | Le texte doit être transmis comme une instruction logique unique. |
| F08-08 | Une instruction vide ou uniquement composée d'espaces ne doit pas être envoyée en l'absence de pièce jointe. |
| F08-09 | Les retours à la ligne internes doivent être conservés. |
| F08-10 | Le message doit être associé à la session sélectionnée au moment de sa création. |
| F08-11 | L'envoi doit déclencher un retour visuel sur son état. |
| F08-12 | Un échec d'envoi ne doit pas entraîner la perte du texte. |
| F08-13 | L'application doit conserver un brouillon distinct pour chaque session. |
| F08-14 | Une double activation involontaire du bouton d'envoi ne doit pas produire deux instructions identiques. |
| F08-15 | L'adaptateur doit injecter l'instruction dans l'agent au moyen de l'interface prévue à cet effet. |
| F08-16 | Le message injecté doit être visible dans l'interface locale de l'agent lorsqu'elle existe. |

### États d'un message sortant

| État | Signification |
|---|---|
| Brouillon | Message non soumis |
| En attente | Message conservé localement en attente de transmission |
| Envoi en cours | Transmission en cours |
| Reçu par la machine | Commande enregistrée par le démon de la machine |
| Accepté par l'agent | Instruction acceptée par l'adaptateur ou confirmée par la conversation |
| Échec | Envoi impossible ou rejet explicite |
| Résultat inconnu | La transmission a été interrompue avant confirmation |

> **Complément contractuel nécessaire :** le plan initial ne prévoit pas explicitement d'accusé de réception des commandes. Il est recommandé de l'ajouter pour distinguer un envoi réseau réussi d'une instruction réellement acceptée par l'agent. Voir CE-05 et DO-12.

### Critères d'acceptation

```gherkin
Étant donné une session connectée
Quand l'utilisateur saisit et corrige une instruction pendant 30 secondes
Alors aucun fragment de cette instruction n'est transmis à la machine
```

```gherkin
Étant donné une instruction composée de plusieurs paragraphes
Quand l'utilisateur sélectionne Envoyer
Alors une seule instruction logique est transmise
Et les retours à la ligne sont conservés
Et le message apparaît dans l'interface locale de l'agent
Et la réponse de l'agent est visible sur le téléphone
```

```gherkin
Étant donné un brouillon dans une session A
Quand l'utilisateur consulte une session B
Puis revient dans la session A
Alors le brouillon de la session A est restauré
Et il n'a pas été transmis à la session B
```

---

## F-09 — Pilotage d'un tour en cours

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Élevée |
| **Composants** | Adaptateur d'agent, démon, Android |
| **Phases** | 1, 3, 5, 7 et 8 |

### User stories

**US-09.1**

> En tant que développeur, je veux réorienter un agent pendant son travail afin de corriger sa trajectoire sans attendre la fin du tour.

**US-09.2**

> En tant que développeur, je veux préparer une instruction suivante afin qu'elle soit traitée après la tâche en cours.

**US-09.3**

> En tant que développeur, je veux interrompre un agent afin d'arrêter une tâche inutile ou incorrecte.

### Modes de livraison

| Mode | Libellé proposé | Comportement |
|---|---|---|
| Standard | Envoyer | Transmission d'une instruction lorsque l'agent est disponible |
| Réorientation | Réorienter | Transmission d'une instruction destinée à influencer le traitement en cours. Proposé si la session déclare cette capacité |
| Mise à la suite | Envoyer ensuite | Mise en attente de l'instruction pour le traitement suivant. Proposé si la session déclare cette capacité |

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F09-01 | L'application doit permettre l'envoi d'une instruction pendant un tour actif. |
| F09-02 | L'utilisateur doit pouvoir choisir entre la réorientation et la mise à la suite, parmi les modes que la session déclare. |
| F09-03 | La différence entre les deux modes doit être compréhensible depuis l'interface. |
| F09-04 | Le mode sélectionné doit être transmis à l'adaptateur. |
| F09-05 | L'application ne doit pas présenter une réorientation comme immédiatement exécutée si l'agent ne l'a pas confirmée. |
| F09-06 | Une action d'interruption doit être disponible pendant un tour actif. |
| F09-07 | L'interruption doit cibler le tour concerné. |
| F09-08 | L'application doit afficher un état intermédiaire pendant le traitement de l'interruption. |
| F09-09 | Une interruption confirmée doit être reflétée dans la conversation. |
| F09-10 | L'interruption d'un tour ne doit pas fermer la session d'agent. |
| F09-11 | Une interruption reçue après la fin du tour ciblé ne doit pas interrompre un nouveau tour. |
| F09-12 | Les interruptions ne doivent pas être conservées pour exécution automatique hors ligne. |

### Cas de changement d'état

| État lors de la saisie | État lors de la réception | Comportement proposé |
|---|---|---|
| En attente | En attente | Envoi standard |
| En attente | En cours | Demander ou appliquer un mode explicitement défini par la politique produit |
| En cours | En cours | Respecter le mode choisi, réorientation ou mise à la suite |
| En cours | En attente | Envoyer comme instruction standard si la session est inchangée et que la sémantique le permet |
| En cours | Session terminée | Refuser l'envoi |
| En cours | Nouveau tour actif | Ne jamais réorienter silencieusement un autre tour |

### Critères d'acceptation

```gherkin
Étant donné un agent exécutant un tour
Quand l'utilisateur choisit Réorienter
Et envoie une instruction
Alors l'adaptateur transmet cette instruction à l'agent en mode réorientation
Et la conversation reflète l'acceptation de l'instruction
```

```gherkin
Étant donné un agent exécutant un tour
Quand l'utilisateur choisit Envoyer ensuite
Alors l'adaptateur transmet l'instruction en mode mise à la suite
Et l'instruction n'est pas présentée comme déjà exécutée
```

```gherkin
Étant donné un tour actif
Quand l'utilisateur demande son interruption
Alors une demande d'arrêt est transmise à l'agent
Et le résultat de l'interruption est affiché
Et la session reste disponible pour de prochaines instructions
```

---

## F-10 — Consultation des appels d'outils

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Haute |
| **Complexité** | Moyenne |
| **Composants** | Adaptateur d'agent, démon, Android |
| **Phases** | 1, 2 et 8 |

### User story

**US-10.1**

> En tant que développeur, je veux consulter les outils utilisés par l'agent et leurs résultats afin de comprendre les opérations réalisées sur ma machine.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F10-01 | Chaque appel d'outil doit apparaître dans la conversation. |
| F10-02 | L'appel doit être associé au tour concerné. |
| F10-03 | Le nom de l'outil doit être visible. |
| F10-04 | Les arguments doivent être consultables lorsqu'ils sont disponibles et autorisés. |
| F10-05 | Le résultat doit être associé au bon appel d'outil. |
| F10-06 | L'utilisateur doit pouvoir développer et replier les détails d'un appel. |
| F10-07 | Les états en cours, réussi, échoué et refusé doivent être distingués. |
| F10-08 | Les sorties longues doivent pouvoir être consultées progressivement. |
| F10-09 | Les contenus de type code doivent rester lisibles. |
| F10-10 | Les appels simultanés doivent être distingués par leur identifiant. |
| F10-11 | Les informations explicitement considérées comme sensibles doivent pouvoir être masquées selon la politique définie. |

### Présentation indicative

```text
┌──────────────────────────────────────┐
│ ✓ Lecture d'un fichier               │
│   internal/session/store.go          │
│   128 lignes                         │
│                          Détails  ▾  │
└──────────────────────────────────────┘

┌──────────────────────────────────────┐
│ ◌ Exécution d'une commande           │
│   go test ./...                      │
│   En cours…                          │
│                          Détails  ▾  │
└──────────────────────────────────────┘
```

### Critères d'acceptation

```gherkin
Étant donné un agent exécutant deux appels d'outils
Quand les résultats arrivent dans un ordre différent de celui des appels
Alors chaque résultat est associé au bon identifiant d'appel
Et aucun résultat n'est affiché sous le mauvais outil
```

---

## F-11 — Gestion des demandes d'approbation

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Élevée |
| **Composants** | Adaptateur d'agent, démon, CLI, Android |
| **Phases** | 3, 5, 7, 8 et 9 |

Cette fonctionnalité constitue l'un des principaux éléments de valeur de Teskatl.

### User stories

**US-11.1**

> En tant que développeur, je veux être informé lorsqu'un agent souhaite effectuer une opération nécessitant mon accord afin de ne pas laisser mon travail bloqué.

**US-11.2**

> En tant que développeur, je veux accepter ou refuser une opération depuis mon téléphone afin de contrôler les actions réalisées sur ma machine.

**US-11.3**

> En tant que développeur, je veux pouvoir répondre depuis le terminal ou depuis mon téléphone sans risque de double décision.

### Origine des demandes

Une demande d'approbation vient du mécanisme d'approbation de l'agent. L'adaptateur relaie la demande et rend la décision à l'agent.

Teskatl ne crée aucune demande et ne contrôle pas les exécutions. Son rôle est de transporter les entrées et les sorties et d'afficher les événements. Un adaptateur ne bloque ni ne retarde un appel d'outil de lui-même. Pour un agent sans mécanisme d'approbation, comme Pi, ce contrôle revient à une extension spécialisée de l'agent.

Une session qui ne déclare pas la capacité d'approbation n'émet aucune demande, et l'application ne propose rien à ce sujet.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F11-01 | L'adaptateur doit relayer les demandes d'approbation émises par l'agent, sans en ajouter. |
| F11-02 | Chaque demande doit disposer d'un identifiant unique. |
| F11-03 | Une demande doit être associée à sa machine, sa session et son appel d'outil. |
| F11-04 | La demande doit être présentée dans l'interface locale de l'agent lorsqu'elle existe. |
| F11-05 | La demande doit être transmise aux clients autorisés concernés. |
| F11-06 | Le téléphone doit présenter le nom de l'outil et ses arguments disponibles. |
| F11-07 | L'utilisateur doit pouvoir accepter ou refuser l'opération. |
| F11-08 | Aucune opération soumise à approbation ne doit être déclenchée avant une autorisation effective. |
| F11-09 | Une décision prise sur le téléphone doit entraîner la fermeture du dialogue local correspondant. |
| F11-10 | Une décision prise dans le terminal doit retirer la demande des appareils distants. |
| F11-11 | Une décision prise sur un téléphone doit être répercutée sur les autres téléphones. |
| F11-12 | Une seule décision doit pouvoir être appliquée par demande. |
| F11-13 | Une tentative de décision tardive doit être rejetée sans modifier la décision effective. |
| F11-14 | Le résultat de la décision doit être visible dans la conversation. |
| F11-15 | Une demande devenue sans objet doit être annulée. |
| F11-16 | L'échéance fixée par l'agent, s'il y en a une, doit être transmise aux clients. |
| F11-17 | Une demande expirée ne doit plus pouvoir être acceptée. |
| F11-18 | Une demande en attente doit être retrouvée après reconnexion si elle demeure valide. |
| F11-19 | Une notification associée doit être retirée ou actualisée dès la résolution de la demande. |
| F11-20 | Une fermeture technique du dialogue local ne doit pas être interprétée comme une nouvelle décision humaine. |

### Gestion de la concurrence

La résolution doit garantir qu'une seule décision devient effective, y compris dans les cas suivants :

- Une réponse simultanée depuis le terminal et le téléphone.
- Deux réponses contradictoires depuis deux téléphones.
- Une réponse depuis une notification et depuis la conversation.
- Une réponse reçue au moment de l'expiration.
- Une réponse reçue pendant l'interruption du tour.

**Arbitrage fonctionnel proposé :**

- Le démon coordonne les décisions provenant des clients distants.
- L'adaptateur assure l'application unique de la décision auprès de l'agent et l'arbitrage final avec une réponse locale concurrente.
- Une décision distante n'est considérée comme effective qu'après confirmation de son application.
- Une décision déjà appliquée est immuable.
- Les autres interfaces doivent afficher le résultat réellement appliqué.

Cette distinction est nécessaire pour préserver l'utilisation locale de l'agent lorsque le démon devient indisponible.

### Parcours nominal

```mermaid
sequenceDiagram
    participant Pi as Agent
    participant E as Adaptateur
    participant D as Démon
    participant A as Android

    Pi->>E: Demande d'approbation de l'agent
    E->>D: permission_request
    D->>A: Demande d'approbation
    A->>D: Décision utilisateur
    D->>E: permission_reply
    E->>E: Résolution unique et fermeture du dialogue
    E->>Pi: Autorisation ou refus
    E->>D: Confirmation du résultat effectif
    D->>A: Demande résolue
```

### Critères d'acceptation

#### CA-F11-01 — Approbation distante

```gherkin
Étant donné une demande d'approbation visible dans l'agent et sur Android
Quand l'utilisateur accepte l'opération sur Android
Alors la décision est transmise à l'adaptateur
Et le dialogue local est fermé
Et l'opération est autorisée une seule fois
Et la demande est marquée comme acceptée sur tous les clients
```

#### CA-F11-02 — Refus local

```gherkin
Étant donné une demande d'approbation visible sur le téléphone
Quand le développeur refuse l'opération depuis le terminal
Alors l'opération n'est pas exécutée
Et la demande distante cesse d'être interactive
Et la notification correspondante est retirée
Et le refus est visible dans la conversation
```

#### CA-F11-03 — Réponses concurrentes

```gherkin
Étant donné une demande d'approbation encore ouverte
Quand un appareil accepte l'opération
Et qu'un second appareil la refuse simultanément
Alors une seule décision devient effective
Et l'opération est exécutée au maximum une fois
Et les deux appareils affichent le même résultat final
```

#### CA-F11-04 — Expiration

```gherkin
Étant donné une demande d'approbation avec une expiration configurée
Quand le délai est dépassé sans réponse
Alors la demande est marquée comme expirée
Et l'opération n'est pas autorisée
Et toute réponse ultérieure est rejetée
```

#### CA-F11-05 — Perte de connexion

```gherkin
Étant donné une demande d'approbation active
Quand le téléphone perd sa connexion
Alors la demande reste traitable depuis le terminal
Et aucune acceptation implicite n'est générée
```

---

## F-12 — Journalisation, historique et reprise

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Élevée |
| **Composants** | Démon, adaptateur d'agent, CLI, cœur mobile |
| **Phases** | 2, 5 et 7 |

### User stories

**US-12.1**

> En tant que développeur, je veux retrouver les messages antérieurs à ma connexion afin de comprendre le contexte de la session.

**US-12.2**

> En tant que développeur, je veux reprendre automatiquement la consultation après une perte de réseau afin de ne manquer aucun événement disponible.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F12-01 | Chaque session doit disposer de son propre journal d'événements. |
| F12-02 | Le journal doit être persisté sur la machine. |
| F12-03 | Un numéro de séquence doit être attribué à chaque événement journalisé. |
| F12-04 | Le numéro de séquence ne doit pas être réinitialisé après redémarrage du démon pour une même session. |
| F12-05 | L'adaptateur doit fournir l'historique disponible à l'ouverture de la session. |
| F12-06 | L'import d'historique ne doit pas dupliquer les événements déjà enregistrés. |
| F12-07 | Chaque client doit conserver un curseur indépendant pour chaque session. |
| F12-08 | L'abonnement doit permettre de transmettre le dernier curseur connu. |
| F12-09 | Le démon doit rejouer les événements postérieurs à ce curseur. |
| F12-10 | Les événements reçus pendant le rejeu doivent être intégrés dans le bon ordre. |
| F12-11 | Le passage de l'historique au flux temps réel ne doit produire ni trou ni doublon. |
| F12-12 | Un client doit ignorer les événements déjà intégrés. |
| F12-13 | La conservation du journal doit être bornée en âge et en taille. |
| F12-14 | L'expiration d'une partie de l'historique doit être détectable. |
| F12-15 | Le client doit pouvoir récupérer un état cohérent lorsque son curseur est trop ancien. |
| F12-16 | Le curseur local doit être avancé uniquement après intégration durable des événements correspondants. |
| F12-17 | Si une interruption empêche la reconstruction complète de l'historique, l'utilisateur doit être informé de la lacune. |

### Exemple de reprise

```text
Journal du démon :
100 101 102 103 104 105 106 107 108 109 110

Dernier curseur du téléphone :
104

Événements rejoués :
105 106 107 108 109 110

Nouveau curseur :
110
```

### Gestion d'un curseur expiré

```text
Ancien curseur du téléphone : 104
Premier événement conservé  : 250
Dernier événement conservé  : 380
```

Le démon ne doit pas laisser croire que les événements 105 à 249 ont été récupérés.

Le système doit :

1. Signaler que le curseur est devenu trop ancien.
2. Fournir un état de référence ou une reconstruction cohérente de la partie disponible.
3. Préserver les données locales encore pertinentes.
4. Afficher un indicateur d'historique incomplet si nécessaire.
5. Reprendre le suivi des événements courants.

> **Point de conception important :** la suppression des anciens événements ne doit pas rendre illisibles les messages dont seuls les derniers fragments auraient été conservés. La stratégie de rétention doit donc tenir compte des frontières de messages ou d'états de référence reconstructibles.

### Critères d'acceptation

```gherkin
Étant donné un client ayant intégré les événements jusqu'au numéro 100
Quand il se déconnecte
Et que le démon enregistre les événements 101 à 150
Et que le client se reconnecte avec le curseur 100
Alors les événements 101 à 150 sont intégrés dans l'ordre
Et les événements antérieurs ne sont pas dupliqués
```

```gherkin
Étant donné un client dont le curseur est plus ancien que le journal disponible
Quand il demande une reprise
Alors le démon signale l'impossibilité d'un rejeu complet
Et le client reconstruit un état cohérent à partir des données disponibles
Et l'utilisateur est informé de l'historique manquant
```

---

## F-13 — Consultation hors ligne et file d'envoi

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Haute |
| **Complexité** | Élevée |
| **Composants** | Cœur mobile, Android |
| **Phases** | 7 et 8 |

### User stories

**US-13.1**

> En tant que développeur, je veux consulter mes conversations précédemment synchronisées sans réseau afin de pouvoir continuer à travailler pendant un déplacement.

**US-13.2**

> En tant que développeur, je veux préparer une instruction hors ligne afin qu'elle puisse être transmise lorsque ma machine sera de nouveau accessible.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F13-01 | L'historique précédemment synchronisé doit rester consultable sans connexion. |
| F13-02 | L'application doit afficher clairement son état hors ligne. |
| F13-03 | L'utilisateur doit pouvoir rédiger une instruction hors ligne. |
| F13-04 | Un message soumis hors ligne doit être placé dans une file d'envoi persistante. |
| F13-05 | Chaque entrée doit conserver sa machine et sa session de destination. |
| F13-06 | La file d'envoi doit survivre à un redémarrage de l'application. |
| F13-07 | L'utilisateur doit pouvoir supprimer une instruction encore non transmise. |
| F13-08 | L'utilisateur doit pouvoir consulter les instructions en attente. |
| F13-09 | Les instructions doivent conserver leur ordre de soumission au sein d'une même session. |
| F13-10 | La reconnexion doit entraîner une vérification de l'état de la session avant transmission. |
| F13-11 | Une instruction visant une session terminée doit être signalée comme non distribuable. |
| F13-12 | Une instruction ne doit jamais être automatiquement redirigée vers une autre session. |
| F13-13 | Une approbation ne doit pas être mise en file hors ligne pour exécution automatique. |
| F13-14 | Une interruption de tour ne doit pas être mise en file hors ligne. |
| F13-15 | Une commande dont l'application effective est incertaine ne doit pas être renvoyée aveuglément. |

### Politique de reprise proposée

| Type d'action | Mise en file | Reprise automatique |
|---|:---:|:---:|
| Prompt standard | Oui | Oui, si contexte compatible |
| Instruction mise à la suite | Oui | Sous réserve de compatibilité du contexte |
| Instruction de réorientation | Non par défaut | Non, si le tour ciblé a changé |
| Approbation | Non | Non |
| Refus d'approbation | Non | Non |
| Interruption | Non | Non |
| Pièce jointe | À arbitrer, voir DO-03 | À arbitrer, voir DO-03 |
| Renommage local | Sans objet | Application locale immédiate |

### Critères d'acceptation

```gherkin
Étant donné une machine inaccessible
Quand l'utilisateur envoie une instruction standard
Alors l'instruction est conservée localement
Et elle est identifiée comme en attente
Et elle n'est pas présentée comme reçue par l'agent
```

```gherkin
Étant donné une instruction en attente pour une session toujours active
Quand la connexion est rétablie
Alors l'application synchronise l'état de la session
Et transmet l'instruction selon la politique de reprise
Et une seule instruction est appliquée à l'agent
```

```gherkin
Étant donné une instruction en attente pour une session terminée
Quand la connexion est rétablie
Alors l'instruction n'est pas transmise
Et l'utilisateur est informé de la fermeture de la session
Et il peut récupérer le texte de son instruction
```

---

## F-14 — Envoi de fichiers vers l'agent

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Haute |
| **Complexité** | Élevée |
| **Composants** | Android, cœur mobile, démon, adaptateur d'agent |
| **Phases** | 4, 5, 7 et 8 |

### User stories

**US-14.1**

> En tant que développeur, je veux joindre une capture d'écran ou un document à une instruction afin de donner à l'agent le contexte dont il a besoin.

**US-14.2**

> En tant que développeur, je veux partager un fichier depuis une autre application Android vers une session afin d'éviter une manipulation intermédiaire.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F14-01 | L'utilisateur doit pouvoir joindre un ou plusieurs fichiers à une instruction. |
| F14-02 | Les fichiers doivent pouvoir provenir du sélecteur de fichiers, de l'appareil photo ou du partage depuis une autre application. |
| F14-03 | Le partage depuis une autre application doit demander la machine et la session de destination. |
| F14-04 | Chaque pièce jointe doit afficher son nom, sa taille et l'état de son transfert. |
| F14-05 | L'utilisateur doit pouvoir retirer une pièce jointe avant l'envoi. |
| F14-06 | Le transfert doit se faire par blocs et se terminer par une vérification d'empreinte. |
| F14-07 | Le démon doit déposer le fichier reçu dans le répertoire de réception de la session. |
| F14-08 | Le répertoire de réception doit se trouver dans le périmètre de fichiers accessible à l'agent. |
| F14-09 | L'adaptateur doit porter le fichier à la connaissance de l'agent avec l'instruction associée. |
| F14-10 | Une image doit être transmise dans l'instruction elle-même lorsque la session déclare cette capacité. Sinon elle suit le chemin des autres fichiers. |
| F14-11 | L'instruction ne doit être remise à l'agent qu'après réception complète et vérifiée de ses pièces jointes. |
| F14-12 | Un nom de fichier déjà présent ne doit pas provoquer d'écrasement. Le démon attribue un nom distinct. |
| F14-13 | Une taille maximale par fichier doit être configurable sur la machine. |
| F14-14 | Un fichier refusé doit indiquer le motif : taille, type, espace disque ou session terminée. |
| F14-15 | Un transfert interrompu doit pouvoir être repris ou relancé sans laisser de fichier partiel visible de l'agent. |
| F14-16 | Le nom de fichier fourni par le téléphone ne doit jamais permettre d'écrire hors du répertoire de réception. |

### Critères d'acceptation

```gherkin
Étant donné une session connectée
Quand l'utilisateur joint une image et un document à une instruction
Et sélectionne Envoyer
Alors les deux fichiers sont reçus et vérifiés par le démon
Et l'agent reçoit une seule instruction qui les référence
Et l'agent peut lire leur contenu
```

```gherkin
Étant donné un transfert de fichier en cours
Quand la connexion est perdue avant la fin
Alors aucun fichier partiel n'est présenté à l'agent
Et l'instruction associée n'est pas remise
Et l'utilisateur peut relancer l'envoi
```

```gherkin
Étant donné un fichier dont le nom contient des séquences de remontée de répertoire
Quand le démon le reçoit
Alors le fichier est écrit dans le répertoire de réception
Et aucun fichier n'est créé ailleurs
```

---

## F-15 — Réception de fichiers depuis l'agent

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Haute |
| **Complexité** | Élevée |
| **Composants** | Adaptateur d'agent, démon, cœur mobile, Android |
| **Phases** | 4, 5, 7 et 8 |

### User stories

**US-15.1**

> En tant que développeur, je veux que l'agent puisse m'envoyer un fichier qu'il a produit afin de le consulter sur mon téléphone.

**US-15.2**

> En tant que développeur, je veux ouvrir ou partager un fichier reçu afin de l'utiliser dans une autre application.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F15-01 | L'agent doit pouvoir déclencher l'envoi d'un fichier vers les appareils de l'utilisateur, par le moyen que son adaptateur lui fournit. |
| F15-02 | L'envoi doit pouvoir être accompagné d'une légende. |
| F15-03 | L'adaptateur accepte tout fichier ordinaire lisible par l'utilisateur. Une option de la machine limite l'envoi au répertoire de travail. |
| F15-04 | Le fichier doit apparaître dans la conversation, à l'endroit où l'agent l'a envoyé. |
| F15-05 | L'élément affiché doit indiquer le nom, la taille et le type du fichier. |
| F15-06 | Le téléchargement doit se faire par blocs et se terminer par une vérification d'empreinte. |
| F15-07 | Un fichier ne doit être proposé à l'ouverture qu'après vérification. |
| F15-08 | Au-delà d'une taille configurable, le téléchargement doit attendre une action de l'utilisateur. |
| F15-09 | Sur une connexion relayée, l'application doit prévenir avant un téléchargement volumineux. |
| F15-10 | L'utilisateur doit pouvoir ouvrir le fichier dans une application compatible. |
| F15-11 | L'utilisateur doit pouvoir partager ou enregistrer le fichier. |
| F15-12 | Un écran doit lister les fichiers reçus, par session. |
| F15-13 | L'utilisateur doit pouvoir supprimer un fichier reçu du téléphone. |
| F15-14 | Un fichier offert pendant que le téléphone est hors ligne doit rester disponible à la reconnexion, dans la limite de conservation. |
| F15-15 | L'agent doit savoir si son envoi a été accepté ou refusé, avec le motif du refus. |
| F15-16 | Une session qui ne déclare pas cette capacité n'affiche aucun élément lié aux fichiers de l'agent. |

### Critères d'acceptation

```gherkin
Étant donné une session suivie depuis le téléphone
Quand l'agent envoie un fichier situé dans son répertoire de travail
Alors le fichier apparaît dans la conversation avec son nom et sa taille
Et son empreinte est vérifiée après téléchargement
Et l'utilisateur peut l'ouvrir
```

```gherkin
Étant donné une machine réglée pour n'envoyer que les fichiers du répertoire de travail
Quand l'agent tente d'envoyer un fichier situé hors de son répertoire de travail
Alors l'envoi est refusé
Et l'agent reçoit le motif du refus
Et rien n'est transmis au téléphone
```

```gherkin
Étant donné un téléchargement dont l'empreinte ne correspond pas
Quand la vérification échoue
Alors le fichier n'est pas proposé à l'ouverture
Et l'utilisateur peut relancer le téléchargement
```

---

## F-16 — Notifications et fonctionnement en arrière-plan

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Haute |
| **Complexité** | Élevée |
| **Composants** | Démon, relais, service de réveil, cœur mobile, Android |
| **Phases** | 9 |

### User stories

**US-16.1**

> En tant que développeur, je veux être prévenu quand un agent a terminé ou attend ma décision afin de ne pas surveiller l'application.

**US-16.2**

> En tant que développeur, je veux répondre à une demande d'approbation depuis la notification afin de débloquer l'agent sans ouvrir l'application.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F16-01 | L'application doit notifier une demande d'approbation. |
| F16-02 | L'application doit notifier la fin d'un tour. |
| F16-03 | L'application doit notifier la réception d'un fichier et l'échec d'un tour. |
| F16-04 | Chaque notification doit nommer la machine et la session concernées. |
| F16-05 | Une notification d'approbation doit proposer les actions accepter et refuser, lorsqu'elle affiche l'outil et ses arguments. |
| F16-19 | Lorsque le contenu est réduit ou masqué, la notification ne propose pas de décision. Elle propose d'ouvrir l'application pour décider. |
| F16-06 | Une action sur la notification doit suivre les mêmes règles qu'une action dans la conversation, dont l'unicité de la décision. |
| F16-07 | Toucher une notification doit ouvrir la conversation concernée, à l'événement concerné. |
| F16-08 | Une notification devenue sans objet doit être retirée ou mise à jour. |
| F16-09 | Aucune notification ne doit être émise pour un événement que l'utilisateur voit déjà à l'écran. |
| F16-10 | Les types de notification doivent se régler séparément, par des canaux Android distincts. |
| F16-11 | L'utilisateur doit pouvoir couper les notifications d'une machine ou d'une session. |
| F16-12 | Tant qu'une session est suivie, l'application doit maintenir la connexion en arrière-plan, avec une notification permanente qui le signale. |
| F16-13 | Quand l'application n'est plus connectée, un signal de réveil doit lui indiquer qu'un événement l'attend. |
| F16-14 | Le signal de réveil ne doit contenir ni texte de conversation, ni nom de fichier, ni argument d'outil. |
| F16-15 | Après un réveil, l'application doit se reconnecter et lire l'événement auprès du démon avant de notifier. |
| F16-16 | Le contenu affiché sur l'écran verrouillé doit être réglable : complet, réduit ou masqué. |
| F16-17 | Un événement rejoué depuis l'historique ne doit pas être notifié une seconde fois. |
| F16-18 | L'absence du service de réveil ne doit empêcher ni la consultation ni le pilotage quand l'application est ouverte. |

### Critères d'acceptation

```gherkin
Étant donné un téléphone verrouillé depuis une heure
Et une session suivie sur une machine joignable
Quand l'agent émet une demande d'approbation
Alors une notification apparaît en moins de 30 secondes
Et elle propose d'accepter ou de refuser
```

```gherkin
Étant donné une notification d'approbation affichée
Quand la demande est résolue depuis l'interface locale de l'agent
Alors la notification est retirée
Et aucune action n'est plus possible depuis le téléphone
```

```gherkin
Étant donné le service de réveil indisponible
Quand l'utilisateur ouvre l'application
Alors les sessions se synchronisent
Et les demandes d'approbation en attente sont affichées
```

---

## F-17 — Gestion des réglages

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Moyenne |
| **Complexité** | Faible |
| **Composants** | Android, démon, adaptateur d'agent |
| **Phases** | 3, 8 et 10 |

### User story

**US-17.1**

> En tant que développeur, je veux régler le comportement de Teskatl sur mon téléphone et sur ma machine afin de l'adapter à mes usages.

### Réglages du téléphone

| ID | Réglage |
|---|---|
| F17-01 | Thème clair, sombre ou celui du système. |
| F17-02 | Notifications par type, par machine et par session. |
| F17-03 | Contenu des notifications sur l'écran verrouillé. |
| F17-04 | Seuil de téléchargement automatique des fichiers. |
| F17-05 | Nom, oubli et demande de révocation pour chaque machine. |
| F17-06 | Taille occupée par l'historique local et les fichiers, avec une action de purge. |
| F17-07 | Affichage de l'identité du téléphone et de la version de l'application. |

### Réglages de la machine

| ID | Réglage |
|---|---|
| F17-08 | Relais et points de rendez-vous utilisés. |
| F17-09 | Durée et taille de conservation des journaux. |
| F17-10 | Taille maximale des fichiers et périmètre de fichiers autorisé. |
| F17-12 | Nom de la machine proposé à l'appairage. |

### Exigences complémentaires

| ID | Exigence |
|---|---|
| F17-13 | Les réglages de la machine se font par fichier de configuration ou par la ligne de commande. Le téléphone ne les modifie pas dans le périmètre initial. |
| F17-14 | Un réglage propre à un agent appartient à son adaptateur. Il ne figure ni dans la configuration du démon ni dans l'application. |
| F17-15 | Une valeur invalide doit être refusée avec un message qui nomme le réglage. |
| F17-16 | Chaque réglage a une valeur par défaut qui permet un fonctionnement sans configuration. |

---

## F-18 — Client et commandes en ligne de commande

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Haute |
| **Complexité** | Moyenne |
| **Composants** | CLI, démon |
| **Phases** | 1 à 5 |

### User story

**US-18.1**

> En tant que développeur, je veux administrer et tester Teskatl depuis un terminal afin de diagnostiquer un problème sans téléphone.

### Commandes

| Commande | Rôle |
|---|---|
| `teskatl daemon` | Démarre le démon au premier plan |
| `teskatl status` | Affiche l'état du démon, de son identité réseau et de ses connexions |
| `teskatl pair` | Ouvre une procédure d'appairage |
| `teskatl devices list` | Liste les appareils autorisés |
| `teskatl devices revoke` | Révoque un appareil |
| `teskatl sessions` | Liste les sessions, avec leur agent et leur état |
| `teskatl attach <session>` | Suit une session et permet d'y écrire |
| `teskatl send <session> <fichier>` | Envoie un fichier à une session |

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F18-01 | `teskatl attach` doit afficher les événements de la session et envoyer les lignes saisies comme instructions. |
| F18-02 | `teskatl attach` doit permettre de répondre à une demande d'approbation et d'interrompre un tour. |
| F18-03 | `teskatl attach` doit reprendre à partir d'un curseur après une coupure. |
| F18-04 | `teskatl attach` doit fonctionner en local, par le socket du démon, et à distance, depuis une autre machine appairée. |
| F18-05 | Le client distant doit utiliser les mêmes contrats que l'application Android. |
| F18-06 | Les commandes de consultation doivent proposer une sortie lisible par un programme. |
| F18-07 | Les commandes doivent renvoyer un code de sortie non nul en cas d'échec. |
| F18-08 | Les commandes locales ne doivent être accessibles qu'au compte utilisateur qui exécute le démon. |
| F18-09 | Aucune commande ne doit dépendre de l'agent utilisé par une session. |

### Critère d'acceptation

```gherkin
Étant donné une session d'agent en cours
Quand le développeur exécute teskatl attach sur cette session
Et saisit une instruction
Alors l'instruction apparaît dans l'interface locale de l'agent
Et la réponse de l'agent s'affiche dans les deux terminaux
```

---

## F-19 — Connexion réseau et reconnexion automatique

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Élevée |
| **Composants** | Démon, relais, cœur mobile |
| **Phases** | 5 et 7 |

### User story

**US-19.1**

> En tant que développeur, je veux que mon téléphone retrouve seul ma machine, quel que soit le réseau, afin de ne pas gérer d'adresse ni de tunnel.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F19-01 | Le téléphone doit tenter une connexion directe avec la machine avant de recourir au relais. |
| F19-02 | Sur le même réseau local, la machine doit être trouvée sans relais ni accès à Internet. |
| F19-03 | Quand aucune connexion directe n'est possible, la communication doit passer par un relais. |
| F19-04 | Une connexion relayée doit basculer vers une connexion directe dès qu'elle devient possible, sans action de l'utilisateur. |
| F19-05 | Le relais ne doit pas pouvoir lire les échanges. |
| F19-06 | Chaque machine doit avoir sa propre connexion, indépendante des autres. |
| F19-07 | Une perte de connexion doit déclencher des tentatives de reconnexion, avec un délai croissant et borné. |
| F19-08 | Un changement de réseau du téléphone doit déclencher une tentative immédiate. |
| F19-09 | L'utilisateur doit voir l'état de la connexion : connectée, reconnexion en cours, injoignable. |
| F19-10 | Le type de connexion, directe ou relayée, doit être consultable. |
| F19-11 | Après reconnexion, l'application doit reprendre chaque session suivie depuis son curseur. |
| F19-12 | Une machine dont l'adresse a changé doit rester joignable sans nouvel appairage. |
| F19-13 | L'arrêt du relais ne doit pas couper une connexion directe déjà établie. |
| F19-14 | La liste des relais doit être configurable, et un relais hébergé par l'utilisateur doit suffire. |

### Critères d'acceptation

```gherkin
Étant donné un téléphone et une machine derrière deux réseaux distincts
Quand l'utilisateur ouvre une session
Alors la connexion s'établit, directement ou par le relais
Et les événements de la session s'affichent
```

```gherkin
Étant donné une session suivie en Wi-Fi
Quand le téléphone passe sur le réseau mobile
Alors la connexion se rétablit sans action de l'utilisateur
Et la conversation reprend sans trou ni doublon
```

```gherkin
Étant donné deux machines appairées
Quand la première devient injoignable
Alors la seconde reste connectée
Et ses sessions restent pilotables
```

---

## F-20 — Adaptateurs d'agents et capacités

### Présentation

| Propriété | Valeur |
|---|---|
| **Priorité** | Critique |
| **Complexité** | Moyenne |
| **Composants** | Adaptateur d'agent, démon, cœur mobile, Android, CLI |
| **Phases** | 1, puis chaque phase qui étend le modèle commun |

Cette fonctionnalité porte le principe PF-09. Pi est le premier agent pris en charge. Les exigences ci-dessous garantissent qu'un autre agent pourra être ajouté sans réécrire le démon ni l'application.

### User stories

**US-20.1**

> En tant que développeur, je veux suivre dans la même application des sessions de plusieurs agents afin de ne pas changer d'outil selon l'agent que j'utilise.

**US-20.2**

> En tant qu'auteur d'un adaptateur, je veux un contrat documenté et testable afin de raccorder un nouvel agent sans modifier Teskatl.

### Exigences fonctionnelles

| ID | Exigence |
|---|---|
| F20-01 | Un agent se raccorde au démon par un adaptateur qui parle le contrat local décrit en section 14. |
| F20-02 | Un adaptateur peut prendre toute forme adaptée à son agent : extension chargée par l'agent, processus séparé, ou module du démon qui pilote l'agent par son interface de programmation. |
| F20-03 | À l'enregistrement d'une session, l'adaptateur doit déclarer le nom de l'agent, sa version et les capacités de la session. |
| F20-04 | Le démon, le cœur mobile, l'application et le CLI ne doivent traiter que le modèle commun. |
| F20-05 | L'adaptateur doit traduire les événements de son agent vers le modèle commun. Le démon ne traduit rien. |
| F20-06 | Une machine doit pouvoir héberger en même temps des sessions de plusieurs agents. |
| F20-07 | Chaque session doit afficher son agent dans la liste des sessions et dans l'en-tête de la conversation. |
| F20-08 | Un client doit masquer ou désactiver toute action dont la session ne déclare pas la capacité. |
| F20-09 | Une commande qui vise une capacité non déclarée doit être refusée avec un motif explicite, sans effet sur la session. |
| F20-10 | Une donnée propre à un agent, sans équivalent dans le modèle commun, doit voyager dans un champ d'extension que les clients peuvent ignorer. |
| F20-11 | Un client doit ignorer sans erreur un type d'événement ou une capacité qu'il ne connaît pas. |
| F20-12 | L'adaptateur et le démon doivent négocier la version du contrat à la connexion. |
| F20-13 | Un adaptateur dont la version est incompatible doit être refusé avec un diagnostic, sans empêcher l'usage local de l'agent. |
| F20-14 | Une suite de conformance doit permettre de valider un adaptateur sans téléphone. |
| F20-15 | Un adaptateur de test, qui joue une session scénarisée sans agent réel, doit passer cette suite. |
| F20-16 | L'ajout d'un adaptateur ne doit exiger ni mise à jour de l'application ni changement du contrat distant, sauf pour introduire une capacité nouvelle. |
| F20-17 | Les libellés de l'interface doivent rester neutres. Aucun nom d'agent n'apparaît dans un texte fixe de l'application. |

### Capacités du modèle commun

| Capacité | Effet quand elle est absente |
|---|---|
| Génération progressive | La réponse s'affiche en une fois, à la fin du message |
| Instruction pendant un tour, réorientation | Le mode Réorienter n'est pas proposé |
| Instruction pendant un tour, mise à la suite | Le mode Envoyer ensuite n'est pas proposé |
| Interruption | Le bouton d'interruption n'est pas affiché |
| Approbations | Aucune demande n'est émise ni affichée |
| Questions | Aucune question de l'agent n'est affichée |
| Modèles | Le modèle de la session s'affiche, sans pouvoir être changé |
| Raisonnement | Le niveau de raisonnement ne peut pas être changé |
| Images dans l'instruction | Les images suivent le chemin des autres fichiers |
| Réception de fichiers | L'ajout de pièces jointes est désactivé |
| Envoi de fichiers par l'agent | Aucun fichier de l'agent n'apparaît |
| Historique à l'ouverture | La conversation commence au moment du raccordement, avec un indicateur d'historique antérieur non disponible |
| Détail des appels d'outils | Seuls le nom et l'état de l'appel sont affichés |
| Interface locale | Les exigences liées à l'interface locale ne s'appliquent pas à la session |
| Reprise et dérivation | Les liens entre sessions ne sont pas affichés |

Les capacités sont déclarées par session, et non par agent. Deux sessions du même agent peuvent différer selon leur version ou leur configuration.

### Critères d'acceptation

```gherkin
Étant donné une machine exécutant une session d'un agent A et une session d'un agent B
Quand l'utilisateur consulte les sessions de la machine
Alors les deux sessions sont affichées
Et l'agent de chacune est identifiable
Et chacune se pilote depuis le même écran de conversation
```

```gherkin
Étant donné une session qui ne déclare pas la capacité de réorientation
Quand l'utilisateur rédige une instruction pendant un tour
Alors le mode Réorienter n'est pas proposé
Et les autres actions déclarées restent disponibles
```

```gherkin
Étant donné l'adaptateur de test raccordé au démon
Quand la suite de conformance est exécutée
Alors tous les scénarios passent
Et ni le démon ni le client n'ont utilisé d'information propre à un agent
```

```gherkin
Étant donné un client qui reçoit un type d'événement inconnu
Quand il intègre le journal
Alors l'événement est ignoré
Et les événements suivants sont affichés normalement
```

---

# 10. États et cycles de vie

Les états ci-dessous appartiennent au modèle commun. Chaque adaptateur y ramène les états de son agent.

## 10.1. Session

```mermaid
stateDiagram-v2
    [*] --> EnAttente: ouverture
    EnAttente --> EnCours: instruction acceptée
    EnCours --> ApprobationRequise: demande d'approbation
    ApprobationRequise --> EnCours: décision appliquée
    EnCours --> EnAttente: fin du tour
    EnAttente --> Indisponible: adaptateur déconnecté
    EnCours --> Indisponible: adaptateur déconnecté
    ApprobationRequise --> Indisponible: adaptateur déconnecté
    Indisponible --> EnAttente: adaptateur reconnecté
    Indisponible --> EnCours: adaptateur reconnecté
    EnAttente --> Terminee: fermeture
    EnCours --> Terminee: fermeture
    Indisponible --> Terminee: délai dépassé ou fermeture confirmée
    Terminee --> [*]
```

| État | Signification | Actions possibles depuis un client |
|---|---|---|
| En attente | L'agent attend une instruction | Envoyer, joindre un fichier |
| En cours | Un tour est en cours | Réorienter, envoyer ensuite, interrompre, selon les capacités |
| Approbation requise | Un tour attend une décision | Accepter, refuser, interrompre |
| Indisponible | L'adaptateur n'est plus connecté au démon | Consulter, préparer une instruction |
| Terminée | La session est fermée | Consulter |

## 10.2. Tour

| État | Entrée | Sortie |
|---|---|---|
| Démarré | Une instruction est acceptée par l'agent | Vers en cours |
| En cours | L'agent génère ou exécute des outils | Vers terminé, interrompu ou en erreur |
| Terminé | L'agent n'a plus de travail automatique en attente | Fin |
| Interrompu | Une interruption a été appliquée | Fin |
| En erreur | L'agent a signalé un échec | Fin |

Un tour se termine quand l'agent est stable, et non à la fin d'un message. Un agent peut enchaîner plusieurs messages et appels d'outils dans le même tour.

## 10.3. Message sortant

Les états sont ceux du tableau de F-08. Les transitions autorisées sont les suivantes.

| De | Vers | Déclencheur |
|---|---|---|
| Brouillon | En attente | Envoi sans connexion |
| Brouillon | Envoi en cours | Envoi avec connexion |
| En attente | Envoi en cours | Reconnexion et contexte compatible |
| En attente | Échec | Session terminée ou suppression par l'utilisateur |
| Envoi en cours | Reçu par la machine | Accusé du démon |
| Envoi en cours | Résultat inconnu | Coupure avant l'accusé |
| Reçu par la machine | Accepté par l'agent | Accusé de l'adaptateur ou message vu dans la conversation |
| Reçu par la machine | Échec | Rejet par l'adaptateur |
| Résultat inconnu | Accepté par l'agent ou Échec | Synchronisation du journal à la reconnexion |

## 10.4. Demande d'approbation

| État | Signification | Terminal |
|---|---|:---:|
| En attente | Aucune décision n'est appliquée | Non |
| Acceptée | L'opération a été autorisée | Oui |
| Refusée | L'opération a été refusée | Oui |
| Expirée | Le délai est dépassé, l'opération est refusée | Oui |
| Annulée | La demande est devenue sans objet | Oui |

Un état terminal ne change plus. Chaque état terminal porte son origine : interface locale, appareil nommé, expiration ou annulation.

## 10.5. Transfert de fichier

| État | Signification |
|---|---|
| Proposé | Le fichier est annoncé, aucun bloc n'est transmis |
| En cours | Des blocs sont transmis |
| Suspendu | La connexion est perdue, la reprise est possible |
| Vérifié | L'empreinte correspond, le fichier est disponible |
| Échoué | Empreinte incorrecte, refus ou abandon |
| Expiré | Le fichier n'est plus conservé par l'émetteur |

## 10.6. Connexion à une machine

| État | Signification |
|---|---|
| Connectée, directe | Les échanges passent sans relais |
| Connectée, relayée | Les échanges passent par un relais |
| Reconnexion en cours | Une tentative est en cours ou programmée |
| Injoignable | Les tentatives échouent, l'application continue d'essayer avec un délai croissant |
| Accès refusé | La machine refuse l'appareil, un nouvel appairage est nécessaire |

## 10.7. Procédure d'appairage

| État | Signification |
|---|---|
| Ouverte | Le code est affiché sur la machine |
| En cours | Un appareil a présenté le code |
| Réussie | L'appareil est autorisé et la machine enregistrée |
| Tentative échouée | Code incorrect ou échange interrompu. La procédure reste ouverte tant qu'il reste des tentatives |
| Échouée | Tentatives épuisées |
| Expirée | Le délai est dépassé |
| Annulée | L'utilisateur a abandonné |

Un code sert jusqu'à sa première réussite. Une tentative échouée laisse le même code utilisable, dans la limite des tentatives et de la durée de validité. Un nouveau code n'est nécessaire qu'après une réussite, une expiration, une annulation ou l'épuisement des tentatives.

---

# 11. Parcours utilisateurs

## P-01 — Première utilisation

1. Le développeur installe le démon et l'adaptateur de son agent sur sa machine.
2. Il lance son agent. L'adaptateur démarre le démon.
3. Il installe l'application Android et exécute `teskatl pair`.
4. Il scanne le QR code et nomme la machine.
5. La session en cours apparaît. Il l'ouvre et lit l'historique.
6. Il envoie une première instruction, qui apparaît dans l'interface locale de l'agent.

## P-02 — Débloquer un agent en déplacement

1. Le développeur lance une tâche longue et quitte son poste.
2. L'agent demande une approbation. Le téléphone, verrouillé, affiche une notification.
3. Le développeur lit l'outil et ses arguments, puis accepte depuis la notification.
4. L'agent reprend. La notification disparaît.
5. À la fin du tour, une notification signale que l'agent a terminé.

## P-03 — Réorienter un tour en cours

1. Le développeur ouvre une conversation en cours de génération.
2. Il constate que l'agent part dans une mauvaise direction.
3. Il rédige une correction et choisit Réorienter.
4. L'instruction est marquée reçue, puis acceptée par l'agent.
5. La suite de la réponse tient compte de la correction.

## P-04 — Reprendre après une coupure

1. Le développeur suit une session dans un train. Le réseau disparaît.
2. L'application indique l'état hors ligne. L'historique reste lisible.
3. Il rédige une instruction, qui passe en file d'attente.
4. Le réseau revient. L'application rejoue les événements manqués.
5. L'instruction part, puisque la session est toujours active et en attente.

## P-05 — Travailler avec deux machines

1. Le développeur a appairé sa station de travail et un serveur.
2. L'écran Machines indique deux sessions sur la première et une approbation en attente sur la seconde.
3. Il ouvre le serveur, traite l'approbation, puis revient à la station de travail.
4. Le brouillon commencé sur la station de travail est intact.

## P-06 — Échanger des fichiers

1. Le développeur prend une capture d'écran d'un défaut d'affichage.
2. Il la partage vers Teskatl et choisit la session.
3. Il ajoute une instruction et envoie.
4. L'agent corrige, produit un rapport et l'envoie au téléphone.
5. Le développeur ouvre le rapport depuis la conversation.

## P-07 — Téléphone perdu

1. Le développeur exécute `teskatl devices list` sur chaque machine.
2. Il révoque le téléphone perdu.
3. Les connexions de ce téléphone se ferment et ses demandes sont refusées.
4. Il appaire un nouveau téléphone.

## P-08 — Sessions de plusieurs agents

Ce parcours ne s'applique qu'après l'ajout d'un second adaptateur. Il est décrit ici parce qu'il contraint la conception dès la première version.

1. Le développeur lance deux agents différents sur la même machine.
2. La liste des sessions affiche les deux, chacune avec son agent.
3. L'une propose la réorientation, l'autre non. L'écran de conversation est le même.

---

# 12. Spécifications UI/UX

## 12.1. Principes

- Une main suffit pour les actions courantes.
- La machine et la session de destination sont visibles avant tout envoi.
- L'état de la connexion est toujours visible, sans bloquer la lecture.
- Le code et les différences restent lisibles sur un petit écran, avec défilement horizontal plutôt que retour à la ligne forcé.
- Une action destructrice ou irréversible demande une confirmation.
- Les libellés restent neutres vis-à-vis de l'agent. L'agent d'une session s'affiche comme une donnée.
- Une action dont la session ne déclare pas la capacité n'est pas affichée. Elle n'apparaît pas grisée sans explication.

## 12.2. Écrans

| Écran | Contenu principal | Fonctionnalités |
|---|---|---|
| Machines | Machines appairées, état de connexion, sessions actives, approbations en attente, ajout | F-03 |
| Appairage | Scan du QR code, saisie du code, progression, nommage, échec et nouvelle tentative | F-02 |
| Sessions | Sessions d'une machine, agent, répertoire, état, dernière activité | F-06, F-20 |
| Conversation | Messages, texte en cours de génération, appels d'outils, fichiers, demandes d'approbation | F-07, F-10, F-11, F-15 |
| Saisie | Champ multiligne, pièces jointes, choix du mode pendant un tour, interruption | F-08, F-09, F-14 |
| Approbation | Outil, arguments, accepter, refuser | F-11 |
| Fichiers | Fichiers reçus par session, ouverture, partage, suppression | F-15 |
| File d'envoi | Instructions en attente, destination, suppression | F-13 |
| Réglages | Thème, notifications, machines, stockage | F-17 |

## 12.3. Navigation

```text
Machines ──► Sessions ──► Conversation ──► Détail d'un appel d'outil
   │             │              ├────────► Approbation
   │             │              └────────► Fichiers de la session
   ├──► Appairage
   └──► Réglages ──► File d'envoi

Bandeau hors ligne ou de reconnexion ──► File d'envoi
```

Une notification ouvre la conversation concernée. Le retour mène à la liste des sessions de sa machine.

## 12.4. Écran de conversation

| Zone | Contenu |
|---|---|
| En-tête | Nom de la machine, répertoire de travail, agent, état de la session, état de la connexion |
| Fil | Messages, appels d'outils repliés par défaut, fichiers, décisions d'approbation |
| Bandeau | Demande d'approbation en attente, épinglée au-dessus de la saisie |
| Saisie | Champ, pièces jointes, bouton d'envoi, et pendant un tour : choix du mode et interruption |

## 12.5. États dégradés

| Situation | Affichage |
|---|---|
| Hors ligne | Bandeau discret avec accès à la file d'envoi, historique lisible, envoi mis en file |
| Reconnexion en cours | Indicateur d'activité dans l'en-tête |
| Machine injoignable | Date de la dernière synchronisation, action de nouvelle tentative |
| Session indisponible | Mention que l'agent n'est plus raccordé, saisie possible mais mise en file |
| Session terminée | Conversation en lecture seule, saisie désactivée |
| Historique incomplet | Séparateur dans le fil à l'endroit de la lacune |
| Accès refusé | Explication et action d'appairage |
| Résultat d'envoi inconnu | Mention sur le message, sans renvoi automatique |

## 12.6. Accessibilité et confort

- Thèmes clair et sombre.
- Respect de la taille de police du système, y compris dans les blocs de code.
- Contraste conforme au niveau AA des WCAG.
- Tous les éléments interactifs sont utilisables avec TalkBack, avec un libellé.
- Aucun état n'est signalé par la couleur seule.
- Les libellés n'emploient pas les termes internes. L'interface dit « machine », jamais « démon ».
- Cibles tactiles d'au moins 48 dp.

## 12.7. Maquettes

Les maquettes sont produites pendant la phase 6 du plan. Leurs jetons, la liste des écrans et les choix de conception sont décrits dans [design/README.md](design/README.md) (en anglais). Elles couvrent chaque écran du tableau 12.2 dans les deux thèmes, le parcours d'appairage, et au moins un cas avec deux machines et un cas avec des sessions d'agents différents.

---

# 13. Modèle de données fonctionnel

Ce modèle décrit les informations manipulées, sans présumer du stockage.

## 13.1. Machine, vue du téléphone

| Attribut | Description |
|---|---|
| Identité réseau | Identifiant unique et stable de la machine |
| Nom local | Nom donné par l'utilisateur |
| Nom proposé | Nom fourni par la machine à l'appairage |
| Adresses connues | Relais, points de rendez-vous, dernières adresses |
| Date d'appairage | |
| État de connexion | Voir 10.6 |
| Dernière synchronisation | |

## 13.2. Appareil, vue de la machine

| Attribut | Description |
|---|---|
| Identité réseau | Identifiant unique et stable de l'appareil |
| Nom | Nom fourni par l'appareil à l'appairage |
| Date d'appairage | |
| Dernière connexion | |
| État | Autorisé ou révoqué |

## 13.3. Session

| Attribut | Description |
|---|---|
| Identifiant | Unique sur la machine, stable pendant la vie de la session |
| Agent | Nom et version de l'agent, déclarés par l'adaptateur |
| Capacités | Liste déclarée par l'adaptateur, voir F-20 |
| Répertoire de travail | |
| Modèle | Si l'agent l'expose |
| État | Voir 10.1 |
| Session d'origine | Référence en cas de reprise ou de dérivation |
| Motif de fermeture | Si terminée |
| Dernière activité | |
| Bornes du journal | Premier et dernier numéros de séquence conservés |
| Données d'extension | Informations propres à l'agent, ignorables |

## 13.4. Événement

| Attribut | Description |
|---|---|
| Session | |
| Numéro de séquence | Croissant, sans réutilisation |
| Type | Voir 14.4 |
| Horodatage | Heure de la machine |
| Origine | Agent, interface locale, appareil nommé, démon |
| Contenu | Selon le type |
| Données d'extension | Ignorables |

## 13.5. Message

| Attribut | Description |
|---|---|
| Identifiant | Stable entre les fragments et le message final |
| Rôle | Utilisateur ou agent |
| Contenu | Texte, images, références de fichiers |
| État | En cours de génération, complet, interrompu |
| Tour | Tour auquel il appartient |
| Origine | Pour un message utilisateur : interface locale ou appareil |

## 13.6. Appel d'outil

| Attribut | Description |
|---|---|
| Identifiant | Unique dans la session |
| Tour | |
| Nom de l'outil | Tel que l'agent le nomme |
| Arguments | Si disponibles |
| État | En attente d'approbation, en cours, réussi, échoué, refusé |
| Résultat | Sortie, éventuellement tronquée avec indication |

## 13.7. Demande d'approbation

| Attribut | Description |
|---|---|
| Identifiant | Unique sur la machine |
| Session et appel d'outil | |
| Origine | Mécanisme de l'agent |
| État | Voir 10.4 |
| Décideur | Interface locale, appareil nommé, expiration, annulation |
| Échéance | Si une expiration est configurée |

## 13.8. Commande

| Attribut | Description |
|---|---|
| Identifiant d'idempotence | Créé par le client, voir RG-020 |
| Type | Instruction, décision d'approbation, interruption |
| Machine et session | Fixées à la création, voir RG-021 |
| Mode de livraison | Standard, réorientation ou mise à la suite |
| Tour visé | Pour une réorientation ou une interruption |
| Pièces jointes | Références de transferts |
| État | Voir 10.3 |

## 13.9. Transfert

| Attribut | Description |
|---|---|
| Identifiant | |
| Sens | Vers l'agent ou vers l'appareil |
| Session | |
| Nom, taille, type | |
| Empreinte | Calculée par l'émetteur, vérifiée par le destinataire |
| Légende | Pour un fichier de l'agent |
| État | Voir 10.5 |

## 13.10. Données locales du téléphone

| Donnée | Description |
|---|---|
| Curseur | Un par session, dernier numéro de séquence intégré |
| Historique | Copie locale des événements intégrés |
| Brouillon | Un par session |
| File d'envoi | Commandes en attente |
| Fichiers reçus | Avec leur session d'origine |
| Préférences | Voir F-17 |

---

# 14. Contrats d'échange

Cette section fixe ce que les contrats doivent permettre. Les formats exacts appartiennent à la conception technique.

## 14.1. Règles communes

| ID | Règle |
|---|---|
| CE-01 | Les deux contrats n'emploient que le vocabulaire du modèle commun. |
| CE-02 | Chaque contrat porte un numéro de version, négocié à la connexion. |
| CE-03 | Un champ inconnu est ignoré. Un type de message inconnu est ignoré et signalé dans les diagnostics. |
| CE-04 | Chaque commande porte un identifiant d'idempotence. Une commande reçue deux fois n'est appliquée qu'une fois. |
| CE-05 | **[Proposition]** Chaque commande reçoit un accusé qui distingue : reçue par le démon, acceptée par l'agent, rejetée avec motif. |
| CE-06 | Un rejet porte un code stable et un message lisible. |
| CE-07 | Toute donnée propre à un agent voyage dans un champ d'extension nommé d'après l'agent. |

## 14.2. Contrat local, entre un adaptateur et le démon

Ce contrat est celui de tout adaptateur. L'extension Pi en est la première mise en œuvre.

| Sens | Message | Contenu fonctionnel |
|---|---|---|
| Adaptateur vers démon | Annonce de session | Version du contrat, agent, capacités, répertoire de travail, identifiant de session propre à l'agent, modèle |
| Adaptateur vers démon | Événement | Un événement du modèle commun |
| Adaptateur vers démon | Historique | Les messages antérieurs au raccordement |
| Adaptateur vers démon | Demande d'approbation | Identifiant, appel d'outil, arguments, échéance |
| Adaptateur vers démon | Résultat d'approbation | Décision appliquée et origine |
| Adaptateur vers démon | Offre de fichier | Chemin, légende |
| Adaptateur vers démon | Accusé de commande | Acceptation ou rejet d'une commande |
| Adaptateur vers démon | Fin de session | Motif : fermeture, nouvelle conversation, reprise, dérivation, rechargement |
| Démon vers adaptateur | Instruction | Texte, images, fichiers reçus, mode de livraison, tour visé |
| Démon vers adaptateur | Réponse d'approbation | Identifiant, décision, appareil d'origine |
| Démon vers adaptateur | Demande des modèles | Aucun ; l'adaptateur répond par la liste, qui n'est ni annoncée ni journalisée |
| Démon vers adaptateur | Changement de modèle ou de raisonnement | Valeur, appareil d'origine |
| Démon vers adaptateur | Réponse à une question | Questionnaire, réponses, appareil d'origine |
| Démon vers adaptateur | Interruption | Tour visé |
| Démon vers adaptateur | Fichier reçu | Chemin local d'un fichier vérifié |
| Démon vers adaptateur | Résultat d'offre | Acceptation ou refus d'un fichier de l'agent |

Le contrat local n'est accessible qu'au compte utilisateur qui exécute le démon.

## 14.3. Contrat distant, entre le démon et un client

| Échange | Rôle |
|---|---|
| Appairage | Établir la confiance à partir d'un code court |
| Sessions | Lister les sessions, s'abonner avec un curseur, recevoir les événements, envoyer les commandes |
| Fichiers | Transférer un fichier par blocs, avec empreinte |

| ID | Règle |
|---|---|
| CE-10 | Hors appairage, le démon refuse tout échange avec un pair non autorisé. |
| CE-11 | Un abonnement indique le dernier numéro de séquence intégré. Le démon rejoue la suite, puis enchaîne sur le direct. |
| CE-12 | Si le curseur est plus ancien que le journal, le démon le signale et fournit les bornes disponibles. |
| CE-13 | La liste des sessions donne, pour chacune, son agent, ses capacités et son état. |
| CE-14 | Un client distant en ligne de commande et l'application Android utilisent le même contrat. |

## 14.4. Événements du modèle commun

| Famille | Événements |
|---|---|
| Session | État changé, session terminée, session liée à une autre |
| Tour | Début, fin avec motif : terminé, interrompu, erreur |
| Message | Début, fragment, fin |
| Outil | Appel demandé, progression, résultat |
| Approbation | Demandée, résolue avec décision et origine |
| Question | Posée, close avec réponse et origine |
| Tâches | Liste de tâches de l'agent, en entier |
| Dialogue local | Ouvert ou fermé dans l'interface de l'agent, sans réponse possible à distance |
| Fichier | Fichier offert par l'agent, fichier reçu par l'agent |
| Journal | Lacune d'historique |

Un adaptateur n'émet que les événements que son agent permet d'observer. Un agent qui ne diffuse pas ses réponses par fragments émet le début et la fin du message, sans fragment.

---

# 15. Gestion des erreurs et des cas limites

| ID | Situation | Comportement attendu |
|---|---|---|
| ERR-01 | Le démon s'arrête pendant un tour | L'agent continue. L'adaptateur conserve les événements récents et les remet à la reconnexion. Au-delà de sa réserve, une lacune est signalée. |
| ERR-02 | L'adaptateur disparaît sans message de fin | La session passe à l'état indisponible, puis terminée après un délai. |
| ERR-03 | Le téléphone perd la connexion pendant un envoi | Le message passe en résultat inconnu. La synchronisation suivante tranche. |
| ERR-04 | Deux décisions arrivent pour la même approbation | La première appliquée l'emporte. L'autre client reçoit le résultat effectif. |
| ERR-05 | Une décision arrive après l'expiration | Elle est rejetée, avec l'état final de la demande. |
| ERR-06 | Une interruption arrive après la fin du tour visé | Elle est ignorée et le client en est informé. |
| ERR-07 | Une instruction vise une session terminée | Elle est rejetée. Le texte reste récupérable. |
| ERR-08 | Une commande vise une capacité non déclarée | Elle est rejetée avec le motif, sans effet. |
| ERR-09 | Le curseur du client est plus ancien que le journal | Lacune signalée et reconstruction de l'état disponible, voir F-12. |
| ERR-10 | Le journal local du téléphone est corrompu | L'application le reconstruit depuis la machine et prévient l'utilisateur. |
| ERR-11 | L'empreinte d'un fichier ne correspond pas | Le fichier est rejeté et supprimé. Une nouvelle tentative est proposée. |
| ERR-12 | L'espace disque manque, sur la machine ou le téléphone | Le transfert est refusé avant de commencer quand la taille est connue. |
| ERR-13 | Un message dépasse la taille affichable | Il est tronqué à l'affichage, avec une action pour voir la suite. |
| ERR-14 | Les horloges du téléphone et de la machine diffèrent | L'ordre vient des numéros de séquence. Les heures affichées sont celles de la machine, converties au fuseau du téléphone. |
| ERR-15 | Un appareil révoqué tente de se reconnecter | Accès refusé, distinct d'une erreur réseau. |
| ERR-16 | La même machine est appairée deux fois | Aucune entrée en double, voir F-02. |
| ERR-17 | Le relais est indisponible | Les connexions directes continuent. Les autres passent à injoignable. |
| ERR-18 | Le client reçoit un type d'événement inconnu | Il l'ignore et poursuit, voir F-20. |
| ERR-19 | La version du contrat d'un adaptateur est trop ancienne ou trop récente | Le démon refuse le raccordement avec un diagnostic. L'agent reste utilisable en local. |
| ERR-20 | La version du contrat distant diffère entre le téléphone et le démon | Les deux parties emploient la version commune la plus haute. Sans version commune, l'application demande une mise à jour et nomme le côté concerné. |
| ERR-21 | L'application est arrêtée par le système pendant un transfert | Le transfert reprend ou recommence à la réouverture. |
| ERR-22 | L'agent émet un événement que l'adaptateur ne sait pas traduire | L'adaptateur l'omet ou le place dans le champ d'extension. Le journal reste cohérent. |

---

# 16. Exigences non fonctionnelles

Les valeurs chiffrées sont des cibles proposées, à confirmer par la mesure.

## 16.1. Performance

| ID | Exigence |
|---|---|
| ENF-01 | Un événement atteint un téléphone connecté en moins d'une seconde au 95e centile, sur réseau local. |
| ENF-02 | Une conversation déjà synchronisée s'ouvre en moins d'une seconde. |
| ENF-03 | La saisie ne subit aucun délai lié au réseau. |
| ENF-04 | L'affichage reste fluide pendant la génération d'un message long. |
| ENF-05 | La reconnexion après un changement de réseau aboutit en moins de 20 secondes quand un chemin existe. |
| ENF-06 | L'adaptateur n'ajoute pas de délai perceptible à l'usage local de l'agent. |

## 16.2. Fiabilité

| ID | Exigence |
|---|---|
| ENF-10 | Aucun événement n'est perdu ni dupliqué dans la fenêtre de conservation. |
| ENF-11 | Un arrêt brutal du démon ne corrompt ni le journal ni la liste des appareils. |
| ENF-12 | Un arrêt brutal de l'application ne perd ni brouillon ni file d'envoi. |
| ENF-13 | Une panne de Teskatl ne ferme jamais l'agent et ne bloque jamais son interface locale. |

## 16.3. Ressources

| ID | Exigence |
|---|---|
| ENF-20 | La consommation de batterie sur une journée, avec une session suivie, est mesurée et publiée avant la diffusion. |
| ENF-21 | Le stockage local du téléphone est borné et l'utilisateur peut le purger. |
| ENF-22 | Le stockage des journaux sur la machine est borné en âge et en taille. |
| ENF-23 | Le démon au repos consomme une part négligeable du processeur. |

## 16.4. Compatibilité

| ID | Exigence |
|---|---|
| ENF-30 | L'application fonctionne à partir d'Android 8.0, niveau d'API 26. |
| ENF-31 | Le démon fonctionne sous Linux. macOS est visé sans engagement dans le périmètre initial. |
| ENF-32 | La version de chaque agent validée avec son adaptateur est documentée. |
| ENF-33 | Deux versions consécutives de l'application et du démon restent compatibles entre elles. |

## 16.5. Évolutivité

| ID | Exigence |
|---|---|
| ENF-40 | L'ajout d'un adaptateur ne modifie pas le code du démon ni de l'application, hors capacité nouvelle. |
| ENF-41 | Une capacité nouvelle s'ajoute sans casser les clients qui ne la connaissent pas. |
| ENF-42 | Le contrat local est documenté de façon qu'un tiers puisse écrire un adaptateur. |

## 16.6. Exploitation

| ID | Exigence |
|---|---|
| ENF-50 | Le démon et l'adaptateur tiennent un journal de diagnostic à niveau réglable. |
| ENF-51 | Les journaux de diagnostic ne contiennent ni texte de conversation ni contenu de fichier, sauf niveau de débogage activé par l'utilisateur. |
| ENF-52 | L'application propose l'export d'un diagnostic, que l'utilisateur relit avant de le partager. |
| ENF-53 | L'interface est rédigée en français et en anglais. |

---

# 17. Sécurité et confidentialité

## 17.1. Menaces prises en compte

| Menace | Réponse attendue |
|---|---|
| Relais curieux ou compromis | Chiffrement de bout en bout. Le relais ne voit que des identités réseau et des volumes. |
| Écoute du réseau | Tous les échanges distants sont chiffrés et authentifiés. |
| Appareil non autorisé | Refus de tout échange hors appairage. |
| Interception du code d'appairage | Code à usage unique, de courte durée, avec un nombre d'essais limité. |
| Téléphone volé | Révocation depuis la machine. Verrouillage de l'application en option. |
| Fichier piégé venu du téléphone | Écriture limitée au répertoire de réception, nom assaini, taille bornée. |
| Agent qui tente d'exfiltrer un fichier | Un fichier envoyé ne va qu'aux appareils appairés et aux clients locaux, voir F-15. Le choix des fichiers revient à une extension de contrôle. |
| Autre compte sur la machine | Contrat local réservé au compte qui exécute le démon. |
| Service de réveil | Signal sans contenu, voir F-16. |
| Rejeu d'une commande | Identifiant d'idempotence, voir RG-020. |

## 17.2. Exigences

| ID | Exigence |
|---|---|
| SEC-01 | Les identités réseau de la machine et du téléphone reposent sur des clés privées qui ne quittent pas l'appareil. |
| SEC-02 | La clé du téléphone est protégée par le magasin de clés du système quand il est disponible. |
| SEC-03 | Aucun échange distant ne se fait en clair. |
| SEC-04 | L'appairage authentifie les deux parties par le code, sans permettre d'essai hors ligne. |
| SEC-05 | La révocation prend effet sans redémarrage du démon. |
| SEC-06 | Les données locales du téléphone restent dans l'espace privé de l'application et sont exclues des sauvegardes dans le nuage par défaut. |
| SEC-07 | Les fichiers reçus ne sont visibles des autres applications qu'après une action de l'utilisateur. |
| SEC-08 | L'application propose un verrouillage par biométrie ou code du téléphone. |
| SEC-09 | Aucune donnée de conversation n'est envoyée à un service tiers. |
| SEC-10 | Aucune mesure d'audience n'est collectée sans accord explicite. |
| SEC-11 | Une décision d'approbation prise depuis l'écran verrouillé peut exiger le déverrouillage, selon un réglage. |
| SEC-12 | Un adaptateur n'obtient pas plus de droits que le compte utilisateur qui exécute l'agent. |

## 17.3. Limites assumées

- Tous les appareils autorisés ont les mêmes droits dans le périmètre initial, voir RG-024.
- Une révocation n'efface pas les données déjà copiées sur l'appareil révoqué.
- Teskatl ne protège pas contre un agent ou un adaptateur malveillant qui s'exécute sous le compte de l'utilisateur.
- Teskatl ne contrôle pas les commandes que l'agent exécute. Sans mécanisme de l'agent ou extension spécialisée, rien ne les arrête.

---

# 18. Dépendances et hypothèses

## 18.1. Dépendances

| Dépendance | Usage | Risque |
|---|---|---|
| Interface d'extension de l'agent | Observation et pilotage d'une session. Pour Pi : son interface d'extension, voir l'annexe A | Changement d'interface à une mise à jour de l'agent |
| Bibliothèque de transport pair-à-pair | Connexion directe, relais, découverte | Code repris d'un projet antérieur du même auteur, maintenu dans ce dépôt |
| Relais | Connexion quand le chemin direct échoue | Disponibilité |
| Service de réveil | Notification quand l'application est arrêtée | Choix ouvert, voir DO-04 |
| Android | Service en arrière-plan, notifications, sélecteurs | Restrictions variables selon la version et le constructeur |

## 18.2. Hypothèses

| ID | Hypothèse | Si elle est fausse |
|---|---|---|
| H-01 | L'agent permet à un adaptateur d'observer ses messages et ses appels d'outils. | L'agent ne peut pas être pris en charge. |
| H-02 | L'agent permet d'injecter une instruction dans une session en cours. | La session est en lecture seule, capacité non déclarée. |
| H-03 | L'adaptateur de Pi peut lire l'historique de la session à l'ouverture. Vérifié en phase 2, voir l'annexe A. | La conversation commence au raccordement. |
| H-04 | Le service en arrière-plan d'Android peut rester actif tant qu'une session est suivie. À vérifier, voir DO-11. | Le service de réveil devient le seul moyen de notifier. |
| H-05 | Un utilisateur possède un petit nombre de machines et d'appareils. | Les écrans de liste et les droits par appareil sont à revoir. |
| H-06 | La machine reste allumée et connectée pendant le travail de l'agent. | Aucun suivi n'est possible, l'application l'indique. |
| H-07 | Les états et événements du modèle commun suffisent à décrire les agents visés. | Le modèle s'étend par capacités et champs d'extension, voir F-20. |

---

# 19. Stratégie de recette

## 19.1. Niveaux de test

| Niveau | Objet | Moyen |
|---|---|---|
| Unitaire | Journal, curseurs, arbitrage des approbations, file d'envoi | Tests automatisés |
| Contrat | Messages des deux contrats | Fichiers de référence partagés entre le démon, les adaptateurs et le cœur mobile |
| Conformance des adaptateurs | Respect du contrat local et des capacités déclarées | Suite de conformance, voir F-20 |
| Intégration locale | Adaptateur, démon et client en ligne de commande | Adaptateur de test, puis agent réel |
| Réseau | Connexion directe, relais, changement d'adresse, coupure | Scénarios réseau automatisés : NAT, relais, coupure |
| Mobile | Façade et application | Tests instrumentés sur émulateur et sur téléphone |
| Bout en bout | Parcours de la section 11 | Recette manuelle guidée |
| Robustesse | Décodeurs des deux contrats | Tests à données aléatoires |

## 19.2. Règles

- Chaque critère d'acceptation de la section 9 donne au moins un test.
- Tout test du démon et des clients doit passer avec l'adaptateur de test, sans agent réel. C'est la vérification du principe PF-09.
- Les scénarios de concurrence sur les approbations sont joués de façon répétée, avec des ordonnancements variés.
- La recette réseau couvre au moins : même réseau local, deux réseaux avec chemin direct, deux réseaux avec relais seul, changement de réseau en cours de tour, relais arrêté.
- La recette des notifications se fait sur des téléphones de plusieurs constructeurs.

## 19.3. Jeux de recette

| Jeu | Contenu |
|---|---|
| Session scénarisée | Messages, fragments, appels d'outils parallèles, approbation, fichier, fin de tour |
| Session longue | Journal dépassant la fenêtre de conservation |
| Capacités réduites | Session sans réorientation, sans approbation et sans génération progressive |
| Deux machines | Sessions actives sur chacune |
| Deux appareils | Décisions concurrentes |

---

# 20. Découpage des livraisons

Le découpage suit les phases du plan d'implémentation.

| Phase | Livraison | Fonctionnalités | Vérifiable par |
|---|---|---|---|
| 0 | Dépôt et vérifications préalables | Aucune | Réponses écrites aux points DO-10 et DO-11 |
| 1 | Boucle locale | F-01, F-05, F-07, F-08, F-18, F-20 | Client en ligne de commande et adaptateur de test |
| 2 | Journal et reprise | F-12, F-05 | Coupure et reprise sans trou ni doublon |
| 3 | Approbations | F-11, F-09 | Décision depuis l'interface locale ou le client |
| 4 | Fichiers | F-14, F-15 | Échange dans les deux sens |
| 5 | Réseau et appairage | F-02, F-04, F-19 | Seconde machine appairée à travers deux réseaux |
| 6 | Maquettes | Section 12 | Écrans couverts, voir [design/README.md](design/README.md) |
| 7 | Cœur mobile | F-03, F-13, parties mobiles de F-12 et F-19 | Test instrumenté |
| 8 | Application Android | F-03, F-06, F-07 à F-11, F-13 à F-15, F-17 | Parcours P-01 à P-07 |
| 9 | Arrière-plan et notifications | F-16 | Approbation reçue sur téléphone verrouillé |
| 10 | Durcissement et diffusion | Sections 16 et 17 | Modèle de menace, paquets installables |

F-20 ne se livre pas en une fois. La phase 1 pose l'annonce de l'agent, les capacités et l'adaptateur de test. Chaque phase suivante étend le modèle commun et la suite de conformance.

---

# 21. Risques et mesures de mitigation

| ID | Risque | Probabilité | Effet | Mesure |
|---|---|:---:|:---:|---|
| R-01 | L'interface d'extension d'un agent change | Moyenne | Élevé | Adaptateur mince, version validée documentée, suite de conformance rejouée à chaque mise à jour |
| R-02 | Le modèle commun reprend sans le vouloir les particularités de Pi | Élevée | Élevé | Adaptateur de test obligatoire, relecture du modèle face à un second agent avant la phase 5 |
| R-03 | Android arrête l'application en arrière-plan | Élevée | Élevé | Service de réveil, expiration des approbations, recette sur plusieurs constructeurs |
| R-04 | La reconnexion est lente sur réseau mobile | Élevée | Moyen | Historique local, file d'envoi, état de connexion visible |
| R-05 | Les deux côtés sont derrière des réseaux qui interdisent le chemin direct | Moyenne | Moyen | Relais, avertissement avant un gros transfert |
| R-06 | Une décision d'approbation est appliquée deux fois | Faible | Critique | Arbitrage unique dans l'adaptateur, tests de concurrence répétés |
| R-07 | Une instruction part vers la mauvaise session | Faible | Critique | Destination fixée à la création, jamais réaffectée, visible avant l'envoi |
| R-08 | La purge du journal rend un message illisible | Moyenne | Moyen | Conservation alignée sur les frontières de messages |
| R-09 | Le service de réveil impose une dépendance à un tiers | Moyenne | Moyen | Signal sans contenu, fonctionnement dégradé sans lui |
| R-10 | La consommation de batterie est trop forte | Moyenne | Moyen | Mesure en phase 9, connexion maintenue seulement pour les sessions suivies |
| R-11 | Un agent futur n'a pas d'interface locale ou pas de notion de tour | Moyenne | Moyen | Capacités déclarées par session, exigences d'interface locale conditionnelles |

---

# 22. Décisions ouvertes

| ID | Sujet | Options | Recommandation |
|---|---|---|---|
| DO-01 | Découverte d'une machine distante à partir du seul code court | Point de rendez-vous par défaut dans l'application, ou code court réservé au réseau local | Rendez-vous par défaut, configurable |
| DO-02 | Mode appliqué quand l'agent commence un tour entre la saisie et la réception | Demander à l'utilisateur, ou mettre à la suite | Mettre à la suite, qui ne perturbe pas le tour |
| DO-03 | Pièces jointes dans la file d'envoi hors ligne | Les accepter avec une limite de taille, ou les refuser | Les accepter sous une limite |
| DO-04 | Service de réveil | FCM, UnifiedPush, ou les deux | À décider en phase 9, après mesure |
| DO-05 | Définition d'un outil destructeur | Liste par agent dans l'adaptateur, ou indication fournie par l'agent | Sans objet : Teskatl n'ajoute pas de demande d'approbation |
| DO-06 | Droits par appareil | Droits identiques, ou appareil en lecture seule | Droits identiques pour la première version |
| DO-07 | Durée et taille de conservation des journaux | Valeurs par défaut à fixer | Proposé en phase 2 : 30 jours et 32 Mio par session, sessions terminées effacées après 14 jours, réglables au démarrage du démon |
| DO-08 | Délai d'expiration par défaut d'une approbation | Aucun délai, ou délai long | Sans objet : l'échéance est celle de l'agent |
| DO-09 | Taille maximale d'un fichier | Valeur par défaut à fixer | À fixer après mesure sur relais |
| DO-10 | Lecture de l'historique par l'adaptateur de Pi | À vérifier dans la documentation de Pi et par un essai | Levée : `getBranch()`, vérifié par un essai en phase 2 |
| DO-11 | Durée autorisée du service en arrière-plan sur les versions récentes d'Android | À vérifier dans la documentation d'Android | Vérification en phase 0 |
| DO-12 | Accusé de réception des commandes | L'ajouter au contrat, ou s'appuyer sur le journal seul | L'ajouter, voir CE-05 |
| DO-13 | Révocation demandée depuis le téléphone | L'autoriser pour soi-même seulement, ou pour tout appareil | Pour soi-même seulement |
| DO-14 | Données locales après l'oubli d'une machine | Les supprimer, ou demander | Demander, suppression par défaut |
| DO-15 | Identité d'une session pour un agent sans identifiant stable | Identifiant attribué par le démon à partir de l'annonce de l'adaptateur | Le démon attribue, l'adaptateur fournit ce qu'il a |
| DO-16 | Second agent retenu pour éprouver le modèle commun | OpenCode, ou un autre | OpenCode |

---

# 23. Hors périmètre et évolutions futures

## 23.1. Hors périmètre de la première version

- Démarrer une session depuis le téléphone.
- Reproduire le terminal sur le téléphone.
- Modifier depuis le téléphone les réglages de la machine ou de l'agent.
- Droits différenciés par appareil.
- Parcourir librement les fichiers de la machine.
- Client iOS, client web.
- Partage d'une session entre plusieurs utilisateurs.
- Démon sous Windows.

## 23.2. Évolutions prévues

| Évolution | Ce qu'elle demande | Ce qu'elle ne doit pas demander |
|---|---|---|
| Prise en charge d'un second agent, OpenCode en premier | Un adaptateur. Pour un agent qui parle un protocole standard de pilotage d'agents, un adaptateur générique dans le démon | Aucune modification de l'application ni du contrat distant |
| Sessions démarrées depuis le téléphone | Un adaptateur capable de lancer l'agent sans interface locale, et une capacité nouvelle | Aucun changement des sessions existantes |
| Client iOS | Une interface sur le même cœur mobile | Aucun changement du démon |
| Droits par appareil | Extension du modèle d'autorisation | Aucun nouvel appairage |

## 23.3. Critère d'ouverture à un nouvel agent

Un agent peut être pris en charge s'il permet au minimum d'observer les messages d'une session et d'y injecter une instruction. Tout le reste relève des capacités de F-20 et peut manquer.

---

# 24. Définition de terminé

## 24.1. Pour une fonctionnalité

- Ses exigences sont mises en œuvre ou explicitement reportées, avec une décision écrite.
- Chacun de ses critères d'acceptation a un test qui passe.
- Ses tests passent avec l'adaptateur de test, sans agent réel.
- Aucun nom ni mécanisme propre à un agent n'apparaît hors de l'adaptateur concerné.
- Les erreurs de la section 15 qui la concernent sont traitées.
- Ses états dégradés sont visibles dans l'interface.
- Sa documentation utilisateur est à jour.

## 24.2. Pour une phase

- Le critère de fin de la phase dans le plan d'implémentation est démontré.
- Les fichiers de référence des contrats sont à jour.
- La suite de conformance des adaptateurs passe.
- Les décisions ouvertes que la phase devait trancher le sont, dans la section 22.

## 24.3. Pour la première version

- Les parcours P-01 à P-07 sont validés sur un téléphone, avec deux machines.
- Les indicateurs de la section 2.3 sont mesurés et publiés.
- Le modèle de menace de la section 17 est relu.
- Le modèle commun a été confronté sur le papier à un second agent, et les écarts sont consignés.
- Le démon, l'adaptateur de Pi et l'application s'installent en suivant la documentation.

---

# Annexe A. Correspondance avec Pi

Cette annexe regroupe ce qui est propre à Pi. Le reste du document n'en dépend pas. Un nouvel agent donnera lieu à une annexe du même format, sans modification des sections 1 à 24.

## A.1. Forme de l'adaptateur

L'adaptateur de Pi est une extension TypeScript chargée par Pi en mode interactif. Elle s'exécute dans le processus de Pi et parle au démon par le contrat local.

## A.2. Correspondance avec le modèle commun

| Modèle commun | Mécanisme de Pi |
|---|---|
| Ouverture de session | Événement `session_start`, avec son motif |
| Fin de session | Événement `session_shutdown`, motifs `quit`, `new`, `resume`, `fork`, `reload` |
| Message, début, fragment, fin | Événements `message_start`, `message_update`, `message_end` |
| Fin de tour | Événement `agent_settled` |
| Instruction | `pi.sendUserMessage` |
| Réorientation | `pi.sendUserMessage` avec `deliverAs: "steer"` |
| Mise à la suite | `pi.sendUserMessage` avec `deliverAs: "followUp"` |
| Demande d'approbation | Aucune : Pi n'a pas de mécanisme d'approbation |
| Appel bloqué par une autre extension | Événement `tool_execution_end` en erreur, avec la raison |
| Dialogue ouvert dans le terminal | Événements `ui_prompt_start` et `ui_prompt_end` |
| Interruption d'un tour | `ctx.abort()`, si le tour visé est le tour en cours |
| Envoi d'un fichier par l'agent | Outil `send_to_phone` déclaré par `pi.registerTool` |
| Image dans l'instruction | Contenu d'image en base64 dans le message |
| Autre fichier reçu | Dépôt dans `.teskatl/inbox/` du répertoire de travail, chemin cité dans l'instruction |
| Historique à l'ouverture | Lecture de la branche courante par `ctx.sessionManager.getBranch()` à l'ouverture ; messages de l'utilisateur et de l'agent, appels d'outils et leurs résultats |
| Clé stable d'une entrée | Rôle et heure de création du message (`timestamp`), identifiant de l'appel pour un outil ; la même en direct et dans l'historique |
| Interface locale | Interface en terminal de Pi |

## A.3. Capacités déclarées

L'adaptateur de Pi déclare les capacités du tableau de F-20 que la phase en cours met en œuvre, dont l'historique à l'ouverture depuis la phase 2.

## A.4. Particularités

### Approbations

- L'adaptateur ne demande aucune approbation, n'écoute pas `tool_call` et ne bloque aucun appel. Ce contrôle revient à une extension spécialisée de Pi.
- Un appel qu'une autre extension bloque finit en échec, avec la raison qu'elle donne.
- Un dialogue ouvert par une autre extension est signalé aux clients (`local_prompt`). Il ne se tranche que dans le terminal.
- Si une variable d'environnement de l'ancienne politique est encore posée, Pi affiche un avertissement au démarrage.

### Autres extensions

- Les questions de `rpiv-ask-user-question` passent par son contrat public sur `pi.events`. La première réponse l'emporte, au terminal ou depuis un client.
- La liste de tâches de `rpiv-todo` est lue dans le résultat de son outil et dans la conversation.
- Un message qu'une extension affiche dans la conversation est transmis avec l'origine `extension` et son nom.

### Modèle

- Le modèle et le niveau de raisonnement se changent par `pi.setModel` et `pi.setThinkingLevel`, pour la session seule.
- Pendant un tour, la réponse en cours finit avec l'ancien modèle. La requête suivante du même tour prend le nouveau.
- La capacité `images` suit le modèle courant.

### Interruption

- Une demande d'interruption vise un tour. L'adaptateur appelle `ctx.abort()` seulement si ce tour est toujours en cours. Sinon il répond `turn_ended`.
- L'interruption ne ferme pas forcément un dialogue ouvert par une autre extension. Le tour ne finit alors qu'à la fermeture de ce dialogue.

### Fichiers

- Un fichier joint par un client est déposé, après vérification de sa taille et de son empreinte, dans `.teskatl/inbox/` du répertoire de travail. Ce répertoire reçoit un `.gitignore` qui l'exclut du dépôt. L'instruction cite le fichier par son chemin relatif. Une image est en plus passée en ligne si le modèle lit les images.
- C'est l'adaptateur qui dépose le fichier, pas le démon : il connaît le répertoire de travail de Pi et reste dans le processus de l'utilisateur. Si l'instruction est refusée, les fichiers déjà déposés pour elle sont retirés.
- L'outil `send_to_phone` prend un chemin et une note. L'adaptateur contrôle le chemin résolu, le type de fichier et la taille (`TESKATL_SEND_MAX_SIZE`, 64 Mio par défaut), puis le démon copie le fichier, le vérifie et l'annonce aux clients.
- Tout fichier lisible par l'utilisateur convient. `TESKATL_SEND_CWD_ONLY=1` limite l'envoi au répertoire de travail. Un chemin qui en sort par un lien est refusé en citant le fichier réel.
- Une offre en cours quand le démon redémarre est renvoyée à la reconnexion. Le démon rejoue alors le résultat qu'il a déjà donné, sans copier le fichier une seconde fois.

### Session et démon

- Pi n'a pas de mécanisme d'approbation intégré. L'adaptateur ne déclare donc pas cette capacité, voir F-11.
- Pi exige un mode de livraison pour toute instruction envoyée pendant un tour.
- L'événement `agent_end` de Pi ne marque pas la fin d'un tour, car une relance ou une instruction en file peut suivre. L'adaptateur se fonde sur `agent_settled`.
- Le rechargement de l'extension invalide son contexte. L'adaptateur se réenregistre auprès du démon sans créer de session nouvelle.
- Chaque instance de l'extension renvoie l'historique à son ouverture, rechargement compris. Le démon l'ignore pour les entrées déjà journalisées, reconnues par leur clé.
- Pi émet un fragment par morceau de texte reçu du modèle. L'adaptateur regroupe les fragments consécutifs d'un même message sur 50 ms.
- L'adaptateur démarre le démon s'il ne répond pas : `teskatl daemon` sur le socket par défaut, détaché, au plus une fois par 30 s. Si le service systemd utilisateur est activé, il ne démarre rien et attend : ce service appartient à systemd. Avec `TESKATL_SPAWN=systemd`, il démarre plutôt le service systemd utilisateur. `TESKATL_NO_SPAWN=1` désactive ce démarrage. Un seul démon tourne par socket et par fichier d'état : un second s'arrête avec le code 4.
