package transport

import (
	"fmt"
	"sync/atomic"
	"time"
)

type stopper interface{ Stop() bool }

func realAfter(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) }

// after crée le minuteur ; remplacé dans les tests.
var after = realAfter

// WriteWithin fait write, et appelle reset si elle n'a pas fini dans le
// délai d, ou si elle échoue. Le minuteur et l'écriture se départagent
// une seule fois : un minuteur qui tombe juste après une écriture réussie
// ne coupe pas un flux sain, et une écriture qui finit après la coupure
// rend une erreur.
func WriteWithin(d time.Duration, reset func(), write func() error) error {
	// 0 : en cours ; 1 : écriture finie ; 2 : délai dépassé.
	var state atomic.Int32
	t := after(d, func() {
		if state.CompareAndSwap(0, 2) {
			reset()
		}
	})
	err := write()
	finished := state.CompareAndSwap(0, 1)
	t.Stop()
	if !finished {
		if err == nil {
			err = fmt.Errorf("écriture au-delà de %s : %w", d, ErrStreamReset)
		}
		return err
	}
	if err != nil {
		reset()
	}
	return err
}
