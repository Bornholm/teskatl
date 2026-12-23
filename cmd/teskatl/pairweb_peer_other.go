//go:build !linux

package main

import "net/netip"

// peerAllowed accepte toute connexion locale : le propriétaire d'un socket
// n'est pas connu ici. Restent l'adresse aléatoire et le cookie du premier
// navigateur.
func peerAllowed(client, server netip.AddrPort) bool { return true }
