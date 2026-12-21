// Copié de github.com/bornholm/tianguis/cmd/tianguis/qr.go (v0.6.2,
// 96cb22f). Adapté : le contenu est déjà compact (pas de JSON à tasser).

package main

import (
	"fmt"
	"io"
	"strings"

	"rsc.io/qr"
)

// printQR affiche un contenu en QR code dans le terminal : deux lignes de
// modules par ligne de texte (demi-blocs), noir sur blanc imposé par des
// codes ANSI pour rester lisible sur un terminal sombre.
func printQR(w io.Writer, content string) error {
	code, err := qr.Encode(content, qr.L)
	if err != nil {
		return err
	}
	const quiet = 2
	dark := func(x, y int) bool {
		x, y = x-quiet, y-quiet
		return x >= 0 && y >= 0 && x < code.Size && y < code.Size && code.Black(x, y)
	}
	size := code.Size + 2*quiet
	var b strings.Builder
	for y := 0; y < size; y += 2 {
		b.WriteString("\x1b[30;47m")
		for x := range size {
			switch top, bottom := dark(x, y), dark(x, y+1); {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	_, err = fmt.Fprint(w, b.String())
	return err
}
