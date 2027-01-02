package gateway

import (
	"errors"
	"net/http"

	"github.com/MrCodeEU/glucava/internal/strava"
)

// States of the way to Strava, as /api/v3/status reports them.
const (
	StateOK      = "ok"      // the last sync worked, or none has run
	StateSignIn  = "signin"  // the Strava session is gone
	StateLimited = "limited" // Strava is limiting requests
	StateFailed  = "failed"  // the last sync failed otherwise
)

// status says how the last sync went. It is cheap: it asks nothing of Strava,
// and it names a category only, never the error itself.
func (a *api) status(*http.Request) (int, any, error) {
	err := a.Syncer.Status().Err
	state := StateOK
	switch {
	case errors.Is(err, strava.ErrSessionExpired):
		state = StateSignIn
	case errors.Is(err, strava.ErrRateLimited):
		state = StateLimited
	case err != nil:
		state = StateFailed
	}
	return http.StatusOK, map[string]string{"strava": state}, nil
}
