package web

import (
	"context"
	"log/slog"
	"time"

	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/gatewayclient"
	"github.com/MrCodeEU/glucava/internal/i18n"
	"github.com/MrCodeEU/glucava/internal/look"
)

// The chain is what a reading passes through: sensor, Glucava, gateway, Strava.

const (
	gatewayTimeout = 2 * time.Second
	gatewayFresh   = 30 * time.Second
)

// gatewayStatus asks the gateway, at most twice a minute.
func (s *Server) gatewayStatus(ctx context.Context) (string, error) {
	s.mu.Lock()
	c := s.gw
	s.mu.Unlock()
	if !c.at.IsZero() && s.now().Sub(c.at) < gatewayFresh {
		return c.state, c.err
	}
	ctx, cancel := context.WithTimeout(ctx, gatewayTimeout)
	defer cancel()
	c.state, c.err = s.GatewayStatus(ctx)
	c.at = s.now()
	s.mu.Lock()
	s.gw = c
	s.mu.Unlock()
	return c.state, c.err
}

// chain is nil when there is no gateway to ask.
func (s *Server) chain(ctx context.Context, tr *i18n.Translator, errorsLately int) []look.Part {
	if s.GatewayStatus == nil {
		return nil
	}
	sensor := look.Part{Name: tr.T("chain.sensor"), Word: tr.T("chain.sensor.none"), State: look.Down}
	samples, err := s.Store.LoadSamplesFast(ctx, s.now().Add(-24*time.Hour), s.now())
	if err != nil {
		slog.Error("latest readings", "err", err)
	}
	if len(samples) > 0 {
		age := s.now().Sub(samples[len(samples)-1].Time)
		sensor.Word, sensor.State = tr.T("chain.sensor.ok"), look.Working
		if age > nowStaleAfter {
			sensor.Word, sensor.State = tr.T("chain.sensor.old", "ago", fmtAgoT(tr, age)), look.Waiting
		}
	}
	own := look.Part{Name: "Glucava", Word: tr.T("chain.working"), State: look.Working}
	if errorsLately > 0 {
		own.Word, own.State = tr.T("chain.errors"), look.Waiting
	}
	gw := look.Part{Name: tr.T("chain.gateway"), Word: tr.T("chain.working"), State: look.Working}
	strava := look.Part{Name: "Strava", Word: tr.T("chain.strava.ok"), State: look.Working}
	state, err := s.gatewayStatus(ctx)
	switch {
	case gatewayclient.Unauthorized(err):
		gw.Word, gw.State = tr.T("chain.gateway.token"), look.Down
	case err != nil:
		gw.Word, gw.State = tr.T("chain.gateway.down"), look.Down
	}
	switch {
	case err != nil || state == "":
		strava.Word, strava.State = tr.T("chain.unknown"), look.Waiting
	case state == gateway.StateSignIn:
		strava.Word, strava.State = tr.T("chain.strava.signin"), look.Down
	case state == gateway.StateLimited:
		strava.Word, strava.State = tr.T("chain.strava.limited"), look.Waiting
	case state == gateway.StateFailed:
		strava.Word, strava.State = tr.T("chain.strava.failed"), look.Waiting
	}
	return []look.Part{sensor, own, gw, strava}
}

// gatewayDown reports whether the chain's gateway link is broken.
func gatewayDown(parts []look.Part) bool {
	return len(parts) == 4 && parts[2].State == look.Down
}
