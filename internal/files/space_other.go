//go:build !linux

package files

// freeSpace n'est pas mesuré hors de Linux : aucun refus préalable, l'écriture
// échouera d'elle-même si la place manque.
func freeSpace(string) (int64, error) { return -1, nil }
