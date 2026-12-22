// Package mobile est la façade gomobile de Teskatl : le cœur que
// l'application Android appelle, par l'archive que produit make aar
// (paquet Java org.teskatl.core.mobile).
//
// gomobile ne lie qu'un petit ensemble de types. L'API n'emploie donc que
// des chaînes, des entiers 64 bits, des booléens, des erreurs et des
// interfaces : Core, rendu par Open, Listener et TransferListener, que
// Kotlin implémente.
// Les données structurées traversent le pont en JSON, selon le schéma
// décrit dans SCHEMA.md et figé par les fichiers de testdata/.
//
// Une erreur rendue par la façade a pour texte « [code] message » : le
// code, en tête, est stable (Code* de ce paquet, ou code du contrat du
// démon) ; le message ne sert qu'au diagnostic. Un refus fonctionnel
// (code d'appairage faux, décision tardive, machine injoignable pour une
// approbation…) n'est pas une erreur : il est décrit dans le résultat
// JSON.
//
// Le cœur tient un lien par machine appairée (client.Link : reconnexion
// avec un délai croissant et borné, reprise des suivis au curseur), garde
// les événements des sessions suivies dans un historique local (bbolt),
// relève la liste des sessions des machines connectées et vide une file
// d'envoi persistante des instructions. Une réponse d'approbation et une
// interruption ne sont jamais mises en file ni rejouées. Il garde aussi
// les transferts de fichiers, dans les deux sens, qui reprennent après une
// coupure ou une fermeture ; leurs octets passent par le flux de fichiers
// de la machine, à part du flux de session.
//
// Le répertoire d'état passé à Open contient :
//
//	client/identity.key   identité du téléphone (0600)
//	client/machines.json  machines appairées
//	history.db            historique local, sessions connues, commandes,
//	                      transferts
//	transfers/<id>.part   récupérations en cours, avant vérification
//
// Rien ici n'est propre à un agent : l'agent d'une session et ses
// capacités sont des données (PF-09).
package mobile
