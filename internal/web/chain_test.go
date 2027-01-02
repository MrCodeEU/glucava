package web

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/i18n"
	"github.com/MrCodeEU/glucava/internal/look"
)

func TestChain(t *testing.T) {
	t.Parallel()
	calls, state, fail := 0, gateway.StateSignIn, error(nil)
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	s := newEnv(t).srv
	s.Now = func() time.Time { return now }
	s.GatewayStatus = func(context.Context) (string, error) { calls++; return state, fail }
	get := func() []look.Part { return s.chain(context.Background(), i18n.English(), 0) }

	c := get()
	if c[0].State != look.Down || c[2].State != look.Working || c[3].State != look.Down || gatewayDown(c) {
		t.Errorf("expired session: %+v", c)
	}
	get()
	if calls != 1 {
		t.Errorf("asked %d times within the fresh period", calls)
	}
	now, state, fail = now.Add(time.Minute), "", errors.New("connection refused")
	if c = get(); !gatewayDown(c) || c[3].State != look.Waiting {
		t.Errorf("gateway down: %+v", c)
	}
}
