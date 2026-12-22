package session_test

import (
	"testing"

	"github.com/bornholm/teskatl/internal/session"
	"github.com/bornholm/teskatl/internal/session/storetest"
)

func TestMemoryStore(t *testing.T) {
	storetest.Run(t, storetest.Factory{New: func(*testing.T) session.Store { return session.NewMemoryStore() }})
}
